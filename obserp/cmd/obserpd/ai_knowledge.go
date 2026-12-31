package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/hospitalrag"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// The plain "AI knowledge" page: one status line, one drop area, one search box and the list of
// documents the AI learned. Underneath it stores verified documents into knowledge_notes +
// knowledge_chunks (with knowledge_document_acls for role restriction) so search and /kb/ask share
// the exact same RAG index.

const (
	knowledgeListLimit             = 200
	knowledgeMaxUploadFiles        = 500
	knowledgeSearchArticles        = 8
	knowledgeSearchOthers          = 8
	knowledgeExcerptRunes          = 240
	knowledgeNoteTitleRunes        = 180
	knowledgeNoteBodyRunes         = 42000
	knowledgeScanMaxEdge           = 2200
	knowledgeScanMaxBytes          = 2_500_000
	knowledgeScanOCRPrompt         = "อ่านข้อความภาษาไทยและอังกฤษ รวมถึงตัวเลข ตาราง รหัส และยอดเงินในภาพเอกสารนี้ทั้งหมดตามตัวอักษรจริง ห้ามแต่งหรือเดาข้อความที่อ่านไม่ออก"
	knowledgeWaitingMemoryStatusTH = "รอหน่วยความจำว่าง"
	knowledgeWaitingMemoryReasonTH = "หน่วยความจำไม่พอชั่วคราว ระบบจะลองใหม่อัตโนมัติเมื่อมีหน่วยความจำว่าง"
	defaultKnowledgeRetryDelay     = 15 * time.Second
)

type knowledgeStatus struct {
	State     string                    `json:"state"`             // ready | learning | problem
	Problem   string                    `json:"problem,omitempty"` // failed | stopped
	Articles  int                       `json:"articles,omitempty"`
	Documents int                       `json:"documents"`
	Flagged   int                       `json:"flagged,omitempty"`
	Failed    int                       `json:"failed,omitempty"`
	UpdatedAt string                    `json:"updated_at,omitempty"`
	Done      int                       `json:"done"`
	Total     int                       `json:"total"`
	Files     []datafactory.LearnedFile `json:"files"`
}

type knowledgeHit struct {
	Kind      string `json:"kind"` // article | document | record
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt"`
	Source    string `json:"source,omitempty"`
	ArticleID string `json:"article_id,omitempty"`
	Href      string `json:"href,omitempty"`
	Text      string `json:"text,omitempty"` // document: the matched passage, for the reader
}

type knowledgeActorCred struct {
	accessToken string
	sessionID   string
	orgID       string
	userID      string
}

type knowledgeLearnReq struct {
	orgID        string
	callerUserID string
	retryFailed  bool
}

func knowledgeActorKey(orgID, userID string) string {
	return strings.ToLower(strings.TrimSpace(orgID)) + ":" + strings.TrimSpace(userID)
}

func extractRequestBearerAndSession(r *http.Request) (token, sessID string) {
	if r == nil {
		return "", ""
	}
	if sess, ok := kernel.SessionFromContext(r.Context()); ok && sess.AccessToken != "" {
		return sess.AccessToken, sess.SessionID
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		token = strings.TrimSpace(authz[7:])
		parts := strings.Split(token, ".")
		if len(parts) == 3 {
			if raw, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
				var claims struct {
					SessionID string `json:"session_id"`
				}
				if json.Unmarshal(raw, &claims) == nil {
					sessID = claims.SessionID
				}
			}
		}
	}
	return token, sessID
}

func (rt *daemonRuntime) recordKnowledgeActorCred(r *http.Request, actor erpwire.Actor) string {
	token, sessID := extractRequestBearerAndSession(r)
	orgKey := strings.ToLower(strings.TrimSpace(actor.OrgID()))
	userKey := strings.TrimSpace(actor.UserID())
	if orgKey != "" && userKey != "" && token != "" {
		rt.dfJobMu.Lock()
		if rt.dfActorCreds == nil {
			rt.dfActorCreds = make(map[string]knowledgeActorCred)
		}
		rt.dfActorCreds[knowledgeActorKey(orgKey, userKey)] = knowledgeActorCred{
			accessToken: token,
			sessionID:   sessID,
			orgID:       orgKey,
			userID:      userKey,
		}
		rt.dfJobMu.Unlock()
	}
	return sessID
}

// resolveLiveKnowledgeAdmin re-validates the actor's live session and Data Factory admin role
// from the latest captured bearer token so session revocation or demotion halts background writes.
func (rt *daemonRuntime) resolveLiveKnowledgeAdmin(ctx context.Context, orgID, userID string) (context.Context, erpwire.Actor, string, bool) {
	orgKey := strings.ToLower(strings.TrimSpace(orgID))
	userKey := strings.TrimSpace(userID)
	if orgKey == "" || userKey == "" || rt.actorResolver == nil {
		return nil, erpwire.Actor{}, "", false
	}
	key := knowledgeActorKey(orgKey, userKey)
	rt.dfJobMu.Lock()
	cred, ok := rt.dfActorCreds[key]
	if ok && cred.accessToken == "" {
		delete(rt.dfActorCreds, key)
	}
	rt.dfJobMu.Unlock()
	if !ok || cred.accessToken == "" {
		return nil, erpwire.Actor{}, "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/api/v2/ai/knowledge", nil)
	if err != nil {
		rt.dfJobMu.Lock()
		if cur, exists := rt.dfActorCreds[key]; exists && cur.accessToken == cred.accessToken {
			delete(rt.dfActorCreds, key)
		}
		rt.dfJobMu.Unlock()
		return nil, erpwire.Actor{}, "", false
	}
	req.Header.Set("Authorization", "Bearer "+cred.accessToken)
	req.AddCookie(&http.Cookie{Name: "active_org", Value: orgKey})
	liveCtx, liveActor, err := rt.actorResolver(req)
	if err != nil || !strings.EqualFold(liveActor.OrgID(), orgKey) || liveActor.UserID() != userKey || !rt.canAccessDataFactory(liveCtx, liveActor) {
		rt.dfJobMu.Lock()
		if cur, exists := rt.dfActorCreds[key]; exists && cur.accessToken == cred.accessToken {
			delete(rt.dfActorCreds, key)
		}
		rt.dfJobMu.Unlock()
		return nil, erpwire.Actor{}, "", false
	}
	return liveCtx, liveActor, cred.sessionID, true
}

// If an operator resets df_workspace while keeping the manifest, legacy entries go to whichever org binds next.
func (rt *daemonRuntime) canAdoptLegacyKnowledgeEntries(ctx context.Context, orgID string, manifest []datafactory.LearnedFile) bool {
	orgKey := strings.ToLower(strings.TrimSpace(orgID))
	if orgKey == "" || rt.dataFactory == nil {
		return false
	}
	bound, err := rt.dataFactory.BoundToWorkspace(context.WithoutCancel(ctx), orgKey)
	if err != nil {
		log.Printf("ai knowledge: check workspace binding (%s): %v", orgKey, err)
		return false
	}
	if !bound {
		return false
	}
	if rt.memERP != nil {
		rt.memERP.mu.RLock()
		multiOrg := len(rt.memERP.tables["organizations"]) > 1
		rt.memERP.mu.RUnlock()
		if multiOrg {
			return false
		}
	}
	for _, e := range manifest {
		if e.OrgID != "" && !strings.EqualFold(e.OrgID, orgKey) {
			return false
		}
	}
	return true
}

func entryMatchesKnowledgeOrg(e datafactory.LearnedFile, orgID string, allowLegacy bool) bool {
	if e.OrgID != "" {
		return strings.EqualFold(e.OrgID, orgID)
	}
	return allowLegacy && strings.TrimSpace(orgID) != ""
}

func (rt *daemonRuntime) isOrgLearningLocked(orgID string) bool {
	if strings.EqualFold(rt.dfActiveOrg, orgID) || (rt.dfPipelineRun && rt.dfActiveOrg == "") {
		return true
	}
	for _, q := range rt.dfLearnQueue {
		if strings.EqualFold(q.orgID, orgID) {
			return true
		}
	}
	return false
}

func (rt *daemonRuntime) isOrgLearning(orgID string) bool {
	rt.dfJobMu.Lock()
	defer rt.dfJobMu.Unlock()
	return rt.isOrgLearningLocked(orgID)
}

// maybeRecoverFailedKnowledge runs at most once per organisation per daemon start when an
// authenticated admin loads the knowledge page or searches, retrying failed items without upload.
func (rt *daemonRuntime) maybeRecoverFailedKnowledge(r *http.Request, ctx context.Context, actor erpwire.Actor) {
	orgKey := strings.ToLower(strings.TrimSpace(actor.OrgID()))
	if orgKey == "" {
		return
	}
	rt.dfJobMu.Lock()
	done := rt.dfStartupRetried != nil && rt.dfStartupRetried[orgKey]
	rt.dfJobMu.Unlock()
	if done {
		return
	}
	if _, bErr := rt.dataFactory.BoundToWorkspace(context.WithoutCancel(ctx), orgKey); bErr != nil {
		log.Printf("ai knowledge: check workspace binding during recovery: %v", bErr)
		return
	}
	entries, err := rt.dataFactory.LoadKnowledgeManifest()
	if err != nil {
		return
	}
	allowLegacy := rt.canAdoptLegacyKnowledgeEntries(ctx, orgKey, entries)
	needsRecovery := false
	for _, e := range entries {
		if entryMatchesKnowledgeOrg(e, orgKey, allowLegacy) && (e.State == "learning" || e.State == "failed") {
			needsRecovery = true
			break
		}
	}
	rt.dfJobMu.Lock()
	if rt.dfStartupRetried == nil {
		rt.dfStartupRetried = make(map[string]bool)
	}
	if rt.dfStartupRetried[orgKey] {
		rt.dfJobMu.Unlock()
		return
	}
	rt.dfStartupRetried[orgKey] = true
	rt.dfJobMu.Unlock()
	if needsRecovery {
		rt.recordKnowledgeActorCred(r, actor)
		rt.enqueueKnowledgeLearn(orgKey, actor.UserID(), true)
	}
}

func (rt *daemonRuntime) enqueueKnowledgeLearn(orgID, callerUserID string, retryFailed bool) {
	orgKey := strings.ToLower(strings.TrimSpace(orgID))
	userKey := strings.TrimSpace(callerUserID)
	if orgKey == "" || userKey == "" {
		return
	}
	rt.dfJobMu.Lock()
	if rt.dfClosed {
		rt.dfJobMu.Unlock()
		return
	}
	merged := false
	for i := range rt.dfLearnQueue {
		if rt.dfLearnQueue[i].orgID == orgKey && rt.dfLearnQueue[i].callerUserID == userKey {
			rt.dfLearnQueue[i].retryFailed = rt.dfLearnQueue[i].retryFailed || retryFailed
			merged = true
			break
		}
	}
	if !merged {
		rt.dfLearnQueue = append(rt.dfLearnQueue, knowledgeLearnReq{
			orgID:        orgKey,
			callerUserID: userKey,
			retryFailed:  retryFailed,
		})
	}
	rt.dfJobMu.Unlock()
	rt.startNextKnowledgeLearn()
}

func (rt *daemonRuntime) pruneDrainedOrgCredsLocked(orgID string) {
	if orgID == "" || len(rt.dfActorCreds) == 0 {
		return
	}
	if strings.EqualFold(rt.dfActiveOrg, orgID) || strings.EqualFold(rt.dfMemoryRetryOrg, orgID) {
		return
	}
	for _, q := range rt.dfLearnQueue {
		if strings.EqualFold(q.orgID, orgID) {
			return
		}
	}
	for k, c := range rt.dfActorCreds {
		if strings.EqualFold(c.orgID, orgID) {
			delete(rt.dfActorCreds, k)
		}
	}
}

func (rt *daemonRuntime) startNextKnowledgeLearn() {
	rt.dfJobMu.Lock()
	if rt.dfClosed || rt.dfPipelineRun || len(rt.dfLearnQueue) == 0 {
		rt.dfJobMu.Unlock()
		return
	}
	req := rt.dfLearnQueue[0]
	rt.dfLearnQueue = rt.dfLearnQueue[1:]
	dir := rt.dataFactory.KnowledgeDir()
	if err := phiguard.MkdirAll(dir, "", 0o700); err != nil {
		rt.pruneDrainedOrgCredsLocked(req.orgID)
		rt.dfJobMu.Unlock()
		log.Printf("ai knowledge: create the knowledge folder: %v", err)
		return
	}
	// Named causes: a failed page logs context.Cause, so it says who stopped the run.
	stopCtx, stop := context.WithCancelCause(phiguard.Gate(context.Background())) // learn sends are screened whole (D3i)
	runCtx, cancel := context.WithTimeoutCause(stopCtx, 10*time.Minute, errors.New("knowledge learn run hit its 10-minute limit"))
	rt.dfPipelineRun = true
	rt.dfActiveOrg = req.orgID
	rt.dfPipelineStop = func() { stop(errors.New("knowledge learn cancelled by cancelDataFactoryJobs")) }
	rt.dfJobWG.Add(1)
	rt.dfJobMu.Unlock()

	go func() {
		defer rt.dfJobWG.Done()
		rt.processKnowledgeManifest(runCtx, req)
		cancel()
		stop(nil)
		rt.dfJobMu.Lock()
		rt.dfPipelineRun = false
		rt.dfActiveOrg = ""
		rt.dfPipelineStop = nil
		rt.pruneDrainedOrgCredsLocked(req.orgID)
		rt.dfJobMu.Unlock()
		rt.startNextKnowledgeLearn()
	}()
}

func (rt *daemonRuntime) scheduleKnowledgeMemoryRetry(req knowledgeLearnReq) {
	rt.dfJobMu.Lock()
	if rt.dfClosed {
		rt.dfJobMu.Unlock()
		return
	}
	delay := rt.knowledgeRetryDelay
	if delay <= 0 {
		delay = defaultKnowledgeRetryDelay
	}
	if rt.dfMemoryRetryTimer != nil {
		rt.dfMemoryRetryTimer.Stop()
	}
	rt.dfMemoryRetryOrg = req.orgID
	rt.dfMemoryRetryTimer = time.AfterFunc(delay, func() {
		rt.dfJobMu.Lock()
		if strings.EqualFold(rt.dfMemoryRetryOrg, req.orgID) {
			rt.dfMemoryRetryOrg = ""
			rt.dfMemoryRetryTimer = nil
		}
		rt.dfJobMu.Unlock()
		rt.enqueueKnowledgeLearn(req.orgID, req.callerUserID, req.retryFailed)
	})
	rt.dfJobMu.Unlock()
}

func isImageKnowledgeFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".tif", ".tiff", ".bmp":
		return true
	default:
		return false
	}
}

func sanitizeKnowledgeReasonTH(raw, fallbackTH string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallbackTH
	}
	lower := strings.ToLower(trimmed)
	for _, tok := range []string{
		"sqlstate", "error:", "permission denied", "knowledge_", "public.", "private.", "auth.",
		"pq:", "pgconn", "pgx", "postgres", "select ", "insert ", "update ", "delete ",
		"syntax error", "violates ", "duplicate key", "constraint", "relation ", "column ",
		"table ", "row-level security", "unauthenticated",
	} {
		if strings.Contains(lower, tok) {
			return fallbackTH
		}
	}
	hasThai := false
	for _, r := range trimmed {
		if unicode.In(r, unicode.Thai) {
			hasThai = true
			break
		}
	}
	if !hasThai {
		return fallbackTH
	}
	return clipSnippet(trimmed, 180)
}

func (rt *daemonRuntime) noteHasKnowledgeChunks(ctx context.Context, sessID string, actor erpwire.Actor, noteID string) bool {
	if noteID == "" {
		return false
	}
	if rt.appPool == nil {
		return true
	}
	if _, err := uuid.Parse(noteID); err != nil {
		return false
	}
	var exists bool
	err := rt.withKnowledgeAuthTx(ctx, sessID, actor, true, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			select exists (
				select 1 from public.knowledge_chunks
				where org_id = $1::uuid and source_kind = 'note' and source_id = $2::uuid
			)`, actor.OrgID(), noteID).Scan(&exists)
	})
	if err != nil {
		log.Printf("ai knowledge: check note chunks (%s): %v", noteID, err)
		return false
	}
	return exists
}

func (rt *daemonRuntime) processKnowledgeManifest(ctx context.Context, req knowledgeLearnReq) {
	entries, err := rt.dataFactory.LoadKnowledgeManifest()
	if err != nil {
		log.Printf("ai knowledge: load manifest: %v", err)
		return
	}
	allowLegacy := rt.canAdoptLegacyKnowledgeEntries(ctx, req.orgID, entries)
	// Process non-image documents first, then oldest uploads first within each group.
	slices.SortStableFunc(entries, func(a, b datafactory.LearnedFile) int {
		ia, ib := isImageKnowledgeFile(a.Name), isImageKnowledgeFile(b.Name)
		if ia != ib {
			if !ia {
				return -1
			}
			return 1
		}
		if a.UpdatedAt != b.UpdatedAt {
			return strings.Compare(a.UpdatedAt, b.UpdatedAt)
		}
		return strings.Compare(a.Name, b.Name)
	})
	deferredForMemory := false
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if !entryMatchesKnowledgeOrg(entry, req.orgID, allowLegacy) {
			continue
		}
		if entry.State != "learning" && !(req.retryFailed && entry.State == "failed") {
			continue
		}
		callerCtx, callerActor, callerSessID, ok := rt.resolveLiveKnowledgeAdmin(ctx, req.orgID, req.callerUserID)
		if !ok {
			log.Printf("ai knowledge: stopping run for org %s: caller session or admin role no longer valid", req.orgID)
			return
		}
		writeCtx, writeActor, writeSessID := callerCtx, callerActor, callerSessID
		if entry.UploaderID != "" && entry.UploaderID != req.callerUserID {
			if uCtx, uActor, uSessID, uOK := rt.resolveLiveKnowledgeAdmin(ctx, req.orgID, entry.UploaderID); uOK {
				writeCtx, writeActor, writeSessID = uCtx, uActor, uSessID
			} else if !req.retryFailed {
				continue
			}
		}
		snapshot := entry
		if entry.OrgID == "" {
			entry.OrgID = strings.ToLower(writeActor.OrgID())
		}
		if entry.UploaderID == "" || (req.retryFailed && writeActor.UserID() != entry.UploaderID) {
			entry.UploaderID = writeActor.UserID()
		}

		ocrFn := rt.localPageReader(writeActor, learnPageOCR(rt.ocrKnowledgePage(writeCtx, writeActor)))
		extracted, exErr := datafactory.ExtractKnowledgeEntry(datafactory.WithLocalPageReview(writeCtx, ocrFn), entry)
		entry.FailedPages = extracted.FailedPages
		if entry.Role == "" && extracted.SuggestedRole != "" {
			entry.Role = extracted.SuggestedRole
			entry.RoleTH = datafactory.KnowledgeRoleLabelTH(entry.Role)
		}

		// Re-verify live session & admin role again immediately before writing to DB or manifest.
		prevWriteUserID := writeActor.UserID()
		if prevWriteUserID != req.callerUserID {
			if _, _, _, callerOK := rt.resolveLiveKnowledgeAdmin(ctx, req.orgID, req.callerUserID); !callerOK {
				log.Printf("ai knowledge: stopping run for org %s: caller session or admin role revoked during extraction", req.orgID)
				return
			}
		}
		writeCtx, writeActor, writeSessID, ok = rt.resolveLiveKnowledgeAdmin(ctx, req.orgID, prevWriteUserID)
		if !ok {
			log.Printf("ai knowledge: stopping write for %s: session or admin role revoked during extraction", entry.Name)
			if prevWriteUserID == req.callerUserID {
				return
			}
			continue
		}

		// Do not take dfJobMu under the store lock. DELETE acquires them in the opposite order.
		rt.dfJobMu.Lock()
		injectedErr := rt.knowledgeUpsertErr
		rt.dfJobMu.Unlock()
		waiting := false
		err := rt.dataFactory.WithKnowledgeEntry(snapshot, func(current *datafactory.LearnedFile) error {
			entry.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			if extracted.KindLabelTH != "" {
				entry.KindLabel = extracted.KindLabelTH
			}
			var lowMem *datafactory.LowMemoryError
			switch {
			case errors.As(exErr, &lowMem):
				log.Printf("ai knowledge: defer %s for memory: %v", entry.Name, lowMem)
				entry.State = "learning"
				entry.StatusTH = knowledgeWaitingMemoryStatusTH
				entry.ReasonTH = knowledgeWaitingMemoryReasonTH
				waiting = true
			case exErr != nil || extracted.Flagged:
				if entry.NoteID != "" {
					if err := rt.deleteKnowledgeDocNote(writeCtx, writeSessID, writeActor, entry.NoteID, entry.SHA256); err != nil {
						return err
					}
					entry.NoteID = ""
				}
				if exErr != nil {
					log.Printf("ai knowledge: extract %s: %v", entry.Name, exErr)
					entry.State = "failed"
					entry.StatusTH = "อ่านไม่สำเร็จ"
					entry.ReasonTH = sanitizeKnowledgeReasonTH(exErr.Error(), "อ่านเนื้อหาจากไฟล์นี้ไม่สำเร็จ กรุณาตรวจสอบไฟล์แล้วลองใหม่")
				} else {
					entry.State = "flagged"
					entry.StatusTH = "ต้องตรวจสอบ"
					entry.ReasonTH = sanitizeKnowledgeReasonTH(extracted.ReasonTH, "เอกสารไม่ชัดเจนหรือต้องตรวจสอบความถูกต้องก่อนใช้งาน")
				}
			default:
				noteID, upErr := phiguard.Call([]string{entry.Name, extracted.Title, extracted.Body}, func() (string, error) {
					if injectedErr != nil {
						return "", injectedErr
					}
					return rt.upsertKnowledgeDocNote(writeCtx, writeSessID, writeActor, entry, extracted)
				})
				if upErr != nil {
					log.Printf("ai knowledge: upsert note %s: %v", entry.Name, upErr)
					entry.State = "failed"
					entry.StatusTH = "อ่านไม่สำเร็จ"
					entry.ReasonTH = "บันทึกเอกสารเข้าคลังความรู้ไม่สำเร็จ กรุณาลองใหม่อีกครั้ง"
				} else {
					// Publish the note ID before releasing the lock so a replacing upload can remove it.
					entry.NoteID = noteID
					entry.RoleTH = datafactory.KnowledgeRoleLabelTH(entry.Role)
					entry.State = "learning"
				}
			}
			*current = entry
			return nil
		})
		if err != nil {
			log.Printf("ai knowledge: commit reviewed entry %s: %v", entry.Name, err)
			continue
		}
		if waiting {
			deferredForMemory = true
			continue
		}
		if entry.State != "learning" {
			rt.callKnowledgeEntryDoneHook(entry.Name)
			continue
		}
		refusedChunks, idxErr := rt.indexLearnedNotes(writeCtx, writeActor, entry)
		indexed := idxErr == nil && rt.noteHasKnowledgeChunks(writeCtx, writeSessID, writeActor, entry.NoteID)
		err = rt.dataFactory.WithKnowledgeEntry(entry, func(current *datafactory.LearnedFile) error {
			current.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			if !indexed {
				log.Printf("ai knowledge: index chunks %s (%s): %v", entry.Name, entry.NoteID, idxErr)
				current.State = "failed"
				current.StatusTH = "อ่านไม่สำเร็จ"
				current.ReasonTH = "จัดทำดัชนีค้นหาไม่สำเร็จ กรุณาลองใหม่อีกครั้ง"
				return nil
			}
			current.State = "ready"
			current.StatusTH = "พร้อมใช้"
			current.ReasonTH = ""
			if len(current.FailedPages) > 0 {
				current.StatusTH = "พร้อมใช้บางหน้า"
				current.ReasonTH = sanitizeKnowledgeReasonTH(extracted.ReasonTH, "อ่านบางหน้าไม่สำเร็จ กรุณาลองใหม่อีกครั้ง")
			}
			if refusedChunks > 0 {
				current.ReasonTH = strings.TrimSpace(current.ReasonTH + " ไม่ได้ส่งบันทึก " + strconv.Itoa(refusedChunks) + " ส่วนเข้าดัชนีค้นหา เพราะมีข้อมูลระบุตัวผู้ป่วย")
			}
			return nil
		})
		if err != nil {
			log.Printf("ai knowledge: update indexed entry %s: %v", entry.Name, err)
			continue
		}
		rt.callKnowledgeEntryDoneHook(entry.Name)
	}
	if deferredForMemory && ctx.Err() == nil {
		rt.scheduleKnowledgeMemoryRetry(req)
	}
}

// indexLearnedNotes is the data factory's note indexer. Each chunk is screened before the embedder and the
// FTS mirror: a refused chunk keeps its offsets row (the note stays stored) but no vector and no mirrored
// text, and is counted. KB and RAG keep indexKnowledgeSources.
func (rt *daemonRuntime) indexLearnedNotes(ctx context.Context, actor erpwire.Actor, entry datafactory.LearnedFile) (int, error) {
	candidates, err := rt.knowledgeIndexCandidates(ctx, actor, 50, []string{"note"})
	if err != nil {
		return 0, err
	}
	backend, embedCall, embedModel := rt.embeddingRoute(ctx)
	refused := 0
	for _, cand := range candidates {
		if strings.TrimSpace(cand.Body) == "" || cand.SourceID == "" || cand.SourceKind != "note" {
			continue
		}
		spans := chunkByHeadings(cand.Body)
		if len(spans) == 0 {
			continue
		}
		texts := knowledgeChunkTexts(cand, spans)
		var cleanSpans []ragChunkSpan
		var cleanTexts []string
		var cleanAt []int
		for i, t := range texts {
			if phiguard.Check(phiguard.Field{Name: "sent", Text: t}) != nil {
				refused++
				continue
			}
			cleanSpans, cleanTexts, cleanAt = append(cleanSpans, spans[i]), append(cleanTexts, t), append(cleanAt, i)
		}
		// Count privacy refusals across the visible pending batch. Only this
		// entry is revision-locked here; never mirror or embed a sibling's stale text.
		if cand.SourceID != entry.NoteID {
			continue
		}
		vectors := make([][]float32, len(spans))
		hasVectors := false
		if embedModel != "" && len(cleanTexts) > 0 {
			var vecs [][]float32
			// Chunks that pass alone can still join into an identifier; then none of them is sent.
			if phiguard.Do(cleanTexts, func() error { vecs, hasVectors = rt.embedTextsBackend(ctx, backend, embedCall, cleanTexts); return nil }) != nil {
				refused += len(cleanTexts)
				cleanSpans, cleanTexts = nil, nil
			}
			for j, i := range cleanAt {
				if hasVectors && j < len(vecs) {
					vectors[i] = vecs[j]
				}
			}
		}
		rows := knowledgeRows(actor.OrgID(), cand, spans, vectors, embedModel)
		if err := phiguard.Do(cleanTexts, func() error {
			return rt.dataFactory.WithKnowledgeEntry(entry, func(*datafactory.LearnedFile) error {
				return rt.storeKnowledgeChunks(ctx, actor, cand, cleanSpans, rows, hasVectors)
			})
		}); err != nil {
			return refused, err
		}
	}
	return refused, nil
}

func (rt *daemonRuntime) callKnowledgeEntryDoneHook(name string) {
	rt.dfJobMu.Lock()
	hook := rt.onKnowledgeEntryDone
	rt.dfJobMu.Unlock()
	if hook != nil {
		hook(name)
	}
}

// learnPageOCR retries a page once when its OCR call was cancelled while the run was still live,
// and logs every failed page with its real error and the run context's cause.
func learnPageOCR(ocr datafactory.PageOCRFunc) datafactory.PageOCRFunc {
	return func(ctx context.Context, name string, page int, img []byte) (datafactory.PageOCRResult, error) {
		// The page image holds no text to screen here; its OCR text is screened where it is kept.
		res, err := phiguard.Call([]string{name}, func() (datafactory.PageOCRResult, error) { return ocr(ctx, name, page, img) })
		if errors.Is(err, context.Canceled) && ctx.Err() == nil {
			log.Printf("ai knowledge: OCR %s page %d was cancelled, retrying once: %v", filepath.Base(name), page, err)
			res, err = phiguard.Call([]string{name}, func() (datafactory.PageOCRResult, error) { return ocr(ctx, name, page, img) })
		}
		if err != nil {
			log.Printf("ai knowledge: OCR %s page %d failed: %v (run context cause: %v)", filepath.Base(name), page, err, context.Cause(ctx))
		}
		return res, err
	}
}

func (rt *daemonRuntime) ocrKnowledgePage(ctx context.Context, actor erpwire.Actor) datafactory.PageOCRFunc {
	if rt.knowledgeOCR != nil {
		return rt.knowledgeOCR
	}
	return func(pageCtx context.Context, name string, _ int, imgBytes []byte) (datafactory.PageOCRResult, error) {
		prepared, err := downscaleKnowledgeScan(imgBytes)
		if err != nil {
			return datafactory.PageOCRResult{}, errors.New("ไฟล์รูปภาพเสียหายหรืออ่านไม่ได้ กรุณาสแกนใหม่")
		}
		b64 := base64.StdEncoding.EncodeToString(prepared)
		backend, vision, _, hasTesseract := rt.discoverOCREngines(pageCtx, "vision")
		var text, indep string
		var ocrErr error
		switch {
		case backend.Provider == "mlx" && len(vision) > 0:
			text, ocrErr = rt.runMLXVision(pageCtx, actor, vision[0].Name, nil, knowledgeScanOCRPrompt, b64, nil, mlxVisionSampling)
			if ocrErr == nil && hasTesseract {
				indep, _ = runTesseractBinary(pageCtx, prepared)
			}
		case len(vision) > 0 && backend.Origin != "":
			msgs := []map[string]any{{"role": "user", "content": knowledgeScanOCRPrompt, "images": []string{b64}}}
			// The file name rides along with the pixels; the learn path already screened it, this keeps any other caller honest.
			text, ocrErr = phiguard.Call([]string{name}, func() (string, error) {
				out, _, err := rt.runLocalSingleChat(pageCtx, backend, vision[0].Name, msgs, nil, 2*time.Minute, nil)
				return out, err
			})
			if ocrErr == nil && hasTesseract {
				indep, _ = runTesseractBinary(pageCtx, prepared)
			}
		case hasTesseract:
			text, ocrErr = runTesseractBinary(pageCtx, prepared)
		default:
			return datafactory.PageOCRResult{}, &datafactory.PageRefusedError{ReasonTH: "ยังไม่ได้เปิดโมเดลอ่านภาพภาษาไทย (MLX Vision หรือ Tesseract ภาษาไทย)"}
		}
		if ocrErr != nil {
			return datafactory.PageOCRResult{}, ocrErr // logged by learnPageOCR; the row shows only the page number
		}
		if !agent.InspectPromptSafety(text).Safe {
			return datafactory.PageOCRResult{}, &datafactory.PageRefusedError{ReasonTH: "พบข้อความเสี่ยงด้านความปลอดภัยในเอกสารสแกน"}
		}
		fields, _ := localai.ParseFallbackFields(text, nil)
		return datafactory.PageOCRResult{Text: text, Independent: indep, Fields: &fields}, nil
	}
}

func downscaleKnowledgeScan(imgBytes []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, err
	}
	webSafe := format == "jpeg" || format == "png" || format == "webp"
	if webSafe && cfg.Width <= knowledgeScanMaxEdge && cfg.Height <= knowledgeScanMaxEdge && len(imgBytes) <= knowledgeScanMaxBytes {
		return imgBytes, nil
	}
	src, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dstW, dstH := w, h
	if w > knowledgeScanMaxEdge || h > knowledgeScanMaxEdge {
		if w >= h {
			dstW = knowledgeScanMaxEdge
			dstH = max(1, h*knowledgeScanMaxEdge/w)
		} else {
			dstH = knowledgeScanMaxEdge
			dstW = max(1, w*knowledgeScanMaxEdge/h)
		}
	}
	var outImg image.Image = src
	if dstW != w || dstH != h {
		dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		xdraw.BiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
		outImg = dst
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, outImg, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func knowledgeAllowedModules(role string) []string {
	switch datafactory.NormalizeKnowledgeRole(role) {
	case "accountant":
		return []string{"hospital_finance"}
	case "hr":
		return []string{"payroll"}
	case "pharmacy":
		return []string{"pharmacy_stock"}
	case "admin":
		return []string{"audit"}
	default:
		return nil
	}
}

func knowledgeNoteSlug(shaHex, fallbackID string) string {
	key := strings.ToLower(strings.TrimSpace(shaHex))
	if len(key) > 24 {
		key = key[:24]
	}
	if key == "" {
		key = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(fallbackID), "doc:"))
	}
	key = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, key)
	if len(key) > 40 {
		key = key[:40]
	}
	return "df-doc-" + strings.Trim(key, "-")
}

func clipRunesExact(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	out := make([]rune, 0, maxRunes)
	for _, r := range s {
		if len(out) >= maxRunes {
			break
		}
		out = append(out, r)
	}
	return string(out)
}

func (rt *daemonRuntime) withKnowledgeAuthTx(ctx context.Context, sessID string, actor erpwire.Actor, readOnly bool, fn func(pgx.Tx) error) error {
	if rt.appPool == nil {
		return errors.New("postgres unavailable")
	}
	mode := pgx.ReadWrite
	if readOnly {
		mode = pgx.ReadOnly
	}
	tx, err := rt.appPool.BeginTx(ctx, pgx.TxOptions{AccessMode: mode})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := setInboxAuthClaimsTx(ctx, tx, sessID, actor); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (rt *daemonRuntime) upsertKnowledgeDocNote(ctx context.Context, sessID string, actor erpwire.Actor, entry datafactory.LearnedFile, extracted datafactory.ExtractedDoc) (string, error) {
	if actor.OrgID() == "" {
		return "", erpwire.ErrUnauthenticated
	}
	slug := knowledgeNoteSlug(entry.SHA256, entry.ID)
	title := strings.TrimSpace(extracted.Title)
	if title == "" {
		title = strings.TrimSpace(strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name)))
	}
	if title == "" {
		title = strings.TrimSpace(entry.Name)
	}
	title = strings.TrimSpace(clipRunesExact(title, knowledgeNoteTitleRunes))
	if title == "" {
		title = "เอกสารคลังความรู้"
	}
	body := clipRunesExact(knowledgeNoteBodyPrefix+strings.TrimSpace(extracted.Body), knowledgeNoteBodyRunes)
	mods := knowledgeAllowedModules(entry.Role)

	if rt.appPool != nil {
		var noteID string
		err := rt.withKnowledgeAuthTx(ctx, sessID, actor, false, func(tx pgx.Tx) error {
			if err := phiguard.QueryRowPG(ctx, tx, `
				insert into public.knowledge_notes (org_id, slug, title, body, kind, visibility, author_id, updated_by)
				values ($1::uuid, $2, $3, $4, 'note', 'workspace', $5::uuid, $5::uuid)
				on conflict (org_id, slug) do update
					set title = excluded.title,
						body = excluded.body,
						visibility = 'workspace',
						updated_by = excluded.updated_by,
						updated_at = now()
				returning id::text`, actor.OrgID(), slug, title, body, actor.UserID()).Scan(&noteID); err != nil {
				return err
			}
			// Stale knowledge_chunks are dropped by knowledge_chunks_stale trigger on knowledge_notes.
			if len(mods) > 0 {
				_, err := phiguard.ExecPG(ctx, tx, `
					insert into public.knowledge_document_acls (org_id, source_kind, source_id, visibility, allowed_modules, site_codes, department_codes, owner_user_id)
					values ($1::uuid, 'note', $2::uuid, 'module_scoped', $3::text[], '{}', '{}', null)
					on conflict (org_id, source_kind, source_id) do update
						set visibility = 'module_scoped',
							allowed_modules = excluded.allowed_modules,
							site_codes = '{}',
							department_codes = '{}',
							owner_user_id = null`, actor.OrgID(), noteID, mods)
				return err
			}
			_, err := phiguard.ExecPG(ctx, tx, `
				update public.knowledge_document_acls
				   set visibility = 'org_public',
				       allowed_modules = '{}',
				       site_codes = '{}',
				       department_codes = '{}',
				       owner_user_id = null
				 where org_id = $1::uuid and source_kind = 'note' and source_id = $2::uuid`, actor.OrgID(), noteID)
			return err
		})
		return noteID, err
	}

	if rt.erpStore == nil {
		return "", nil
	}
	var noteID string
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	err := phiguard.Do(append([]string{slug, title, body}, mods...), func() error {
		return rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			var existing erpwire.Selection
			var err error
			if entry.NoteID != "" {
				existing, err = tx.Select(ctx, erpwire.Select{
					Table:   "notes",
					Columns: []string{"id"},
					Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "id", Op: erpwire.Equal, Value: entry.NoteID}},
					Limit:   1,
				})
			} else {
				existing, err = tx.Select(ctx, erpwire.Select{
					Table:   "notes",
					Columns: []string{"id"},
					Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "slug", Op: erpwire.Equal, Value: slug}},
					Limit:   1,
				})
			}
			if err != nil {
				return err
			}
			if len(existing.Rows) > 0 {
				noteID = stringValue(existing.Rows[0]["id"])
				if _, err := tx.Update(ctx, "notes", erpwire.Row{
					"title": title, "tags": body, "slug": slug, "visibility": "workspace", "updated_at": nowISO,
				}, []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "id", Op: erpwire.Equal, Value: noteID}}, []string{"id"}); err != nil {
					return err
				}
			} else {
				noteID = uuid.NewString()
				if _, err := tx.Insert(ctx, erpwire.Insert{Table: "notes", Rows: []erpwire.Row{{
					"id": noteID, "org_id": actor.OrgID(), "slug": slug, "title": title, "tags": body,
					"kind": "note", "visibility": "workspace", "author_id": actor.UserID(), "updated_at": nowISO,
				}}}); err != nil {
					return err
				}
			}
			if _, err := tx.Delete(ctx, "knowledge_chunks", []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "source_kind", Op: erpwire.Equal, Value: "note"},
				{Column: "source_id", Op: erpwire.Equal, Value: noteID},
			}, []string{"id"}); err != nil {
				return err
			}
			if _, err := tx.Delete(ctx, "knowledge_document_acls", []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "source_kind", Op: erpwire.Equal, Value: "note"},
				{Column: "source_id", Op: erpwire.Equal, Value: noteID},
			}, []string{"source_id"}); err != nil {
				return err
			}
			if len(mods) > 0 {
				_, err = tx.Insert(ctx, erpwire.Insert{Table: "knowledge_document_acls", Rows: []erpwire.Row{{
					"org_id": actor.OrgID(), "source_kind": "note", "source_id": noteID,
					"visibility": "module_scoped", "allowed_modules": mods,
				}}})
				return err
			}
			return nil
		})
	})
	return noteID, err
}

func (rt *daemonRuntime) syncKnowledgeDocACL(ctx context.Context, sessID string, actor erpwire.Actor, entry datafactory.LearnedFile) error {
	if entry.NoteID == "" || actor.OrgID() == "" {
		return nil
	}
	mods := knowledgeAllowedModules(entry.Role)
	if rt.appPool != nil {
		return rt.withKnowledgeAuthTx(ctx, sessID, actor, false, func(tx pgx.Tx) error {
			if len(mods) > 0 {
				_, err := phiguard.ExecPG(ctx, tx, `
					insert into public.knowledge_document_acls (org_id, source_kind, source_id, visibility, allowed_modules, site_codes, department_codes, owner_user_id)
					values ($1::uuid, 'note', $2::uuid, 'module_scoped', $3::text[], '{}', '{}', null)
					on conflict (org_id, source_kind, source_id) do update
						set visibility = 'module_scoped',
							allowed_modules = excluded.allowed_modules,
							site_codes = '{}',
							department_codes = '{}',
							owner_user_id = null`, actor.OrgID(), entry.NoteID, mods)
				return err
			}
			_, err := phiguard.ExecPG(ctx, tx, `
				update public.knowledge_document_acls
				   set visibility = 'org_public',
				       allowed_modules = '{}',
				       site_codes = '{}',
				       department_codes = '{}',
				       owner_user_id = null
				 where org_id = $1::uuid and source_kind = 'note' and source_id = $2::uuid`, actor.OrgID(), entry.NoteID)
			return err
		})
	}
	if rt.erpStore == nil {
		return nil
	}
	return phiguard.Do(mods, func() error {
		return rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			if _, err := tx.Delete(ctx, "knowledge_document_acls", []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "source_kind", Op: erpwire.Equal, Value: "note"},
				{Column: "source_id", Op: erpwire.Equal, Value: entry.NoteID},
			}, []string{"source_id"}); err != nil {
				return err
			}
			if len(mods) > 0 {
				_, err := tx.Insert(ctx, erpwire.Insert{Table: "knowledge_document_acls", Rows: []erpwire.Row{{
					"org_id": actor.OrgID(), "source_kind": "note", "source_id": entry.NoteID,
					"visibility": "module_scoped", "allowed_modules": mods,
				}}})
				return err
			}
			return nil
		})
	})
}

func (rt *daemonRuntime) deleteKnowledgeDocNote(ctx context.Context, sessID string, actor erpwire.Actor, noteID, shaHex string) error {
	if actor.OrgID() == "" || (noteID == "" && shaHex == "") {
		return nil
	}
	slug := knowledgeNoteSlug(shaHex, "")
	if rt.appPool != nil {
		return rt.withKnowledgeAuthTx(ctx, sessID, actor, false, func(tx pgx.Tx) error {
			// knowledge_chunks_removed trigger drops knowledge_chunks when the parent note is deleted.
			if noteID != "" {
				_, err := tx.Exec(ctx, `delete from public.knowledge_notes where org_id = $1::uuid and id = $2::uuid`, actor.OrgID(), noteID)
				return err
			}
			_, err := tx.Exec(ctx, `delete from public.knowledge_notes where org_id = $1::uuid and slug = $2`, actor.OrgID(), slug)
			return err
		})
	}
	if rt.erpStore == nil {
		return nil
	}
	// A delete stores nothing; the guard sees the values it names.
	return phiguard.Do([]string{noteID, slug}, func() error {
		return rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			var preds []erpwire.Predicate
			if noteID != "" {
				preds = []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "id", Op: erpwire.Equal, Value: noteID}}
			} else {
				preds = []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}, {Column: "slug", Op: erpwire.Equal, Value: slug}}
			}
			_, err := tx.Delete(ctx, "notes", preds, []string{"id"})
			return err
		})
	})
}

// knowledgeSource is the folder a learned document came from; documents added on this page
// directly have none.
func (rt *daemonRuntime) knowledgeSource(path, bucket string) string {
	if path != "" {
		if dir, err := filepath.EvalSymlinks(rt.dataFactory.KnowledgeDir()); err == nil && filepath.Dir(path) == dir {
			return ""
		}
	}
	return bucket
}

func (rt *daemonRuntime) knowledgeStatus(ctx context.Context, sessID string, actor erpwire.Actor) (knowledgeStatus, error) {
	// Check for a run before reading the manifest: a run that is over by now has
	// saved its entries, so a stale "failed" entry cannot pass for a settled one.
	running := rt.isOrgLearning(actor.OrgID())
	manifest, err := rt.dataFactory.LoadKnowledgeManifest()
	if err != nil {
		return knowledgeStatus{}, err
	}
	allowLegacy := rt.canAdoptLegacyKnowledgeEntries(ctx, actor.OrgID(), manifest)
	orgManifest := make([]datafactory.LearnedFile, 0, len(manifest))
	for _, f := range manifest {
		if entryMatchesKnowledgeOrg(f, actor.OrgID(), allowLegacy) {
			orgManifest = append(orgManifest, f)
		}
	}
	runs, err := rt.dataFactory.ListPipelineRuns(dataFactoryViewer(ctx, actor), 1)
	if err != nil {
		return knowledgeStatus{}, err
	}

	indexedSet := map[string]bool{}
	indexedCheckOK := false
	articlesCount := 0
	if rt.appPool != nil && actor.OrgID() != "" {
		checkIDs := make([]string, 0, len(orgManifest))
		for _, f := range orgManifest {
			if (f.State == "" || f.State == "ready") && f.NoteID != "" {
				if _, uErr := uuid.Parse(f.NoteID); uErr == nil {
					checkIDs = append(checkIDs, f.NoteID)
				}
			}
		}
		if qErr := rt.withKnowledgeAuthTx(ctx, sessID, actor, true, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `
				select count(*) from public.kb_articles
				where org_id = $1::uuid and status = 'published'`, actor.OrgID()).Scan(&articlesCount); err != nil {
				return err
			}
			if len(checkIDs) == 0 {
				indexedCheckOK = true
				return nil
			}
			rows, err := tx.Query(ctx, `
				select distinct source_id::text from public.knowledge_chunks
				where org_id = $1::uuid and source_kind = 'note' and source_id = any($2::text[]::uuid[])`,
				actor.OrgID(), checkIDs)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if sErr := rows.Scan(&id); sErr != nil {
					return sErr
				}
				indexedSet[id] = true
			}
			indexedCheckOK = true
			return rows.Err()
		}); qErr != nil {
			log.Printf("ai knowledge: verify status: %v", qErr)
		}
	} else if rt.erpStore != nil && actor.OrgID() != "" {
		_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			sel, sErr := tx.Select(ctx, erpwire.Select{
				Table:   "kb_articles",
				Columns: []string{"id"},
				Where:   []erpwire.Predicate{{Column: "status", Op: erpwire.Equal, Value: "published"}},
				Limit:   2000,
			})
			if sErr == nil {
				articlesCount = len(sel.Rows)
			}
			return sErr
		})
	}

	files := make([]datafactory.LearnedFile, 0, len(orgManifest))
	readyCount := 0
	flaggedCount := 0
	failedCount := 0
	learningCount := 0
	for i := range orgManifest {
		f := orgManifest[i]
		f.Source = rt.knowledgeSource(f.Path, f.Source)
		f.Path = "" // the server's own file path is not the caller's data, and its digits are no ID (D3i)
		if f.RoleTH == "" {
			f.RoleTH = datafactory.KnowledgeRoleLabelTH(f.Role)
		}
		if f.State == "" {
			f.State = "ready"
			f.StatusTH = "พร้อมใช้"
		}
		if f.ReasonTH != "" {
			f.ReasonTH = sanitizeKnowledgeReasonTH(f.ReasonTH, "บันทึกเอกสารเข้าคลังความรู้ไม่สำเร็จ กรุณาลองใหม่อีกครั้ง")
		}
		if f.State == "ready" && (f.NoteID == "" || (indexedCheckOK && !indexedSet[f.NoteID])) {
			f.State = "failed"
			f.StatusTH = "อ่านไม่สำเร็จ"
			if f.ReasonTH == "" || len(f.FailedPages) > 0 { // a partial row's page reason is not why it failed here
				f.ReasonTH = "ยังไม่มีข้อมูลในดัชนีค้นหา กรุณากดลองใหม่"
			}
		}
		switch f.State {
		case "ready":
			readyCount++
		case "flagged":
			flaggedCount++
		case "failed":
			failedCount++
		case "learning":
			learningCount++
		}
		files = append(files, f)
	}
	slices.SortStableFunc(files, func(a, b datafactory.LearnedFile) int {
		if a.UpdatedAt == b.UpdatedAt {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	if len(files) > knowledgeListLimit {
		files = files[:knowledgeListLimit]
	}

	st := knowledgeStatus{
		State:     "ready",
		Articles:  articlesCount,
		Documents: readyCount,
		Flagged:   flaggedCount,
		Failed:    failedCount,
		Files:     files,
	}
	if len(files) > 0 {
		st.UpdatedAt = files[0].UpdatedAt
	}
	busy := learningCount > 0 || running
	var last datafactory.PipelineRun
	if len(runs) > 0 {
		last = runs[0]
	}
	switch {
	case busy:
		st.State = "learning"
		if len(orgManifest) > 0 {
			st.Done, st.Total = len(orgManifest)-learningCount, len(orgManifest)
		} else if last.Status == "running" {
			st.Done, st.Total = last.ProcessedItems, last.TotalItems
		}
	case articlesCount == 0 && readyCount == 0 && failedCount > 0:
		st.State, st.Problem = "problem", "failed"
	case last.Status == "failed" && len(orgManifest) == 0:
		st.State, st.Problem = "problem", "failed"
	case (last.Status == "paused" || last.Status == "running") && len(orgManifest) == 0:
		st.State, st.Problem = "problem", "stopped"
	}
	return st, nil
}

func (rt *daemonRuntime) checkKnowledgeUpload(r *http.Request, actor erpwire.Actor) error {
	live, current, err := rt.actorResolver(r)
	if err != nil || current.Authorize("", rt.now()) != nil || current.OrgID() != actor.OrgID() ||
		current.UserID() != actor.UserID() || current.SiteSelection().Site != actor.SiteSelection().Site ||
		rpcutil.CheckOperatingSite(r, current) != nil || !rt.canAccessDataFactory(live, current) {
		return erpwire.ErrForbidden
	}
	return nil
}

func (rt *daemonRuntime) handleAIKnowledge(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodDelete) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		_, sessID := extractRequestBearerAndSession(r)
		var upload knowledgeUploadResult
		switch r.Method {
		case http.MethodGet:
			rt.maybeRecoverFailedKnowledge(r, ctx, actor)
		case http.MethodPost:
			if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
				status, code := rt.saveKnowledgeUploads(w, r, ctx, sessID, actor, &upload)
				// A held file can finish review without reaching the pre-write check.
				if status == http.StatusForbidden || rt.checkKnowledgeUpload(r, actor) != nil {
					rpcutil.WriteError(w, erpwire.ErrForbidden)
					return
				}
				if upload.Added > 0 || upload.pendingDuplicate {
					rt.recordKnowledgeActorCred(r, actor)
					rt.enqueueKnowledgeLearn(actor.OrgID(), actor.UserID(), false)
				}
				if status != 0 {
					upload.Error = code
					if status == http.StatusRequestEntityTooLarge {
						upload.Message = uploadTooLargeTH
					}
					rpcutil.WriteJSON(w, status, upload)
					return
				}
				break
			}
			// Explicit Retry button (empty POST) retries previously failed entries of this org.
			rt.recordKnowledgeActorCred(r, actor)
			rt.enqueueKnowledgeLearn(actor.OrgID(), actor.UserID(), true)
		case http.MethodDelete:
			rt.dfJobMu.Lock()
			if rt.isOrgLearningLocked(actor.OrgID()) {
				rt.dfJobMu.Unlock()
				// A run in progress may already have read the file and would add it back.
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "learning_busy"})
				return
			}
			manifest, mLoadErr := rt.dataFactory.LoadKnowledgeManifest()
			allowLegacy := mLoadErr == nil && rt.canAdoptLegacyKnowledgeEntries(ctx, actor.OrgID(), manifest)
			targetID := strings.TrimSpace(r.URL.Query().Get("id"))
			removed, inManifest, mErr := rt.dataFactory.RemoveKnowledgeEntryForOrg(actor.OrgID(), targetID, allowLegacy)
			legacyFound := false
			var lErr error
			if mErr == nil && allowLegacy {
				legacyFound, lErr = rt.dataFactory.ForgetFile(ctx, targetID)
			}
			rt.dfJobMu.Unlock()
			if mErr != nil || lErr != nil {
				log.Printf("ai knowledge: forget: manifest=%v legacy=%v", mErr, lErr)
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "forget_failed"})
				return
			}
			if !inManifest && !legacyFound {
				rpcutil.WriteError(w, erpwire.ErrNotFound)
				return
			}
			if inManifest {
				if err := rt.deleteKnowledgeDocNote(ctx, sessID, actor, removed.NoteID, removed.SHA256); err != nil {
					log.Printf("ai knowledge: delete RAG note: %v", err)
				}
			}
		}
		st, err := rt.knowledgeStatus(ctx, sessID, actor)
		if err != nil {
			log.Printf("ai knowledge: status: %v", err)
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "status_failed"})
			return
		}
		upload.Status = &st
		rpcutil.WriteJSON(w, http.StatusOK, upload)
	})
}

type knowledgeUploadResult struct {
	Status           *knowledgeStatus `json:"status,omitempty"`
	Added            int              `json:"added"`
	Skipped          int              `json:"skipped"`
	Duplicate        int              `json:"duplicate"`
	Held             int              `json:"held"`
	ReviewIssues     map[string]int   `json:"review_issues,omitempty"`
	Message          string           `json:"message"`
	Error            string           `json:"error,omitempty"`
	pendingDuplicate bool
}

// Thai notices for a knowledge upload (D3i): a file refused by the patient-data gate or unreadable, a file
// over its cap or of a type not learned, and an upload over the total cap.
const (
	knowledgeHeldTH    = "ไฟล์นี้มีเลขที่ระบุตัวผู้ป่วยหรืออ่านข้อความไม่ได้ จึงไม่ได้เก็บไว้"
	knowledgeSkippedTH = "ไฟล์บางไฟล์ใหญ่เกินกำหนดหรือเป็นชนิดที่ไม่รองรับ จึงข้ามไป"
	uploadTooLargeTH   = "ไฟล์ที่อัปโหลดใหญ่เกินกำหนด จึงไม่ได้รับไว้"
)

// knowledgeUploadNotice is the Thai line for files the upload did not keep, or "" when it kept them all.
func knowledgeUploadNotice(skipped, held int) string {
	switch {
	case held > 0:
		return knowledgeHeldTH
	case skipped > 0:
		return knowledgeSkippedTH
	}
	return ""
}

// saveKnowledgeUploads stores the request's "file" parts (and optional "folder", "role" values) in
// the knowledge folder. Identical SHA-256 uploads deduplicate per org; unsupported/oversized skip. The
// upload is read in memory and screened before anything is written, temp files included (D3i); a file
// the gate refuses or whose text cannot be read is held, not stored.
func (rt *daemonRuntime) saveKnowledgeUploads(w http.ResponseWriter, r *http.Request, ctx context.Context, sessID string, actor erpwire.Actor, out *knowledgeUploadResult) (int, string) {
	parts, values, err := phiguard.ReadUpload(w, r, datafactory.KnowledgeMaxFileBytes, 100<<20)
	if errors.Is(err, phiguard.ErrUploadTooLarge) {
		return http.StatusRequestEntityTooLarge, "upload_too_large"
	} else if err != nil {
		return http.StatusBadRequest, "invalid_upload"
	}
	// r9: a role or folder sent as a file is present but unread, so any file part other than "file" refuses.
	if slices.ContainsFunc(parts, func(p phiguard.Part) bool { return p.Field != "file" }) {
		return http.StatusBadRequest, "invalid_upload"
	}
	if len(parts) == 0 {
		return http.StatusBadRequest, "file_required"
	}
	if len(parts) > knowledgeMaxUploadFiles {
		return http.StatusRequestEntityTooLarge, "too_many_files"
	}
	folder := values["folder"]
	role, err := datafactory.ParseKnowledgeRole(values["role"])
	if err != nil {
		return http.StatusBadRequest, "invalid_role"
	}
	out.ReviewIssues = make(map[string]int)
	reviewCtx := datafactory.WithLocalPageReview(ctx, rt.localPageReader(actor, nil))
	beforeWrite := func() error { return rt.checkKnowledgeUpload(r, actor) }
	for _, p := range parts {
		if p.Over || !datafactory.LearnableFile(p.Name) {
			out.Skipped++
			continue
		}
		entry, dup, replacedNoteID, err := rt.dataFactory.SaveKnowledgeUploadForContext(reviewCtx, actor.OrgID(), actor.UserID(), folder, p.Name, role, bytes.NewReader(p.Data), beforeWrite)
		switch {
		case errors.Is(err, erpwire.ErrForbidden):
			return http.StatusForbidden, "forbidden"
		case reviewUnavailable(err):
			out.ReviewIssues["attachment_review_unavailable"]++
		case errors.Is(err, datafactory.ErrKnowledgeFields):
			out.ReviewIssues["knowledge_fields_unverified"]++
		case errors.Is(err, datafactory.ErrKnowledgeUnsupported), errors.Is(err, datafactory.ErrKnowledgeTooLarge):
			out.Skipped++
		case errors.Is(err, phiguard.ErrBlocked), errors.Is(err, datafactory.ErrKnowledgeUnreadable):
			out.Held++
		case err != nil:
			log.Printf("ai knowledge: save upload: %v", err)
			return http.StatusInternalServerError, "save_failed"
		case dup:
			out.Duplicate++
			out.pendingDuplicate = out.pendingDuplicate || entry.State == "learning"
			if role != "" && entry.NoteID != "" {
				err = rt.dataFactory.WithKnowledgeEntry(entry, func(*datafactory.LearnedFile) error {
					return rt.syncKnowledgeDocACL(ctx, sessID, actor, entry)
				})
				if err != nil && !errors.Is(err, datafactory.ErrKnowledgeChanged) {
					return http.StatusInternalServerError, "save_failed"
				}
			}
		default:
			if replacedNoteID != "" {
				_ = rt.deleteKnowledgeDocNote(ctx, sessID, actor, replacedNoteID, "")
			}
			out.Added++
		}
	}
	out.Message = knowledgeUploadNotice(out.Skipped, out.Held)
	status, code := http.StatusUnprocessableEntity, "patient_data_blocked"
	switch {
	case out.ReviewIssues["attachment_review_unavailable"] > 0:
		status, code = http.StatusServiceUnavailable, "attachment_review_unavailable"
		out.Message = "ตัวตรวจในเครื่องไม่พร้อม จึงไม่ได้เก็บไฟล์ที่ยังตรวจไม่ครบ กรุณาลองใหม่"
	case out.ReviewIssues["knowledge_fields_unverified"] > 0:
		code = "knowledge_fields_unverified"
		out.Message = "ตรวจสอบตัวเลขในเอกสารไม่ได้ จึงไม่ได้เก็บไฟล์นั้น กรุณาตรวจสอบต้นฉบับ"
	}
	if out.Added+out.Duplicate == 0 && (out.Held > 0 || len(out.ReviewIssues) > 0) {
		return status, code
	}
	return 0, ""
}

func (rt *daemonRuntime) handleAIKnowledgeSearch(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		q, valid := rpcutil.CleanText(r.URL.Query().Get("q"), kbMaxQuestionRunes, true)
		if !valid {
			rpcutil.WriteError(w, rpcutil.ErrInvalidPayload)
			return
		}
		if rt.canAccessDataFactory(ctx, actor) {
			rt.maybeRecoverFailedKnowledge(r, ctx, actor)
		}
		hits, notice, err := rt.searchKnowledge(ctx, actor, q)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"query": q, "hits": hits, "notice": notice})
	})
}

// searchKnowledge returns plain cards, best first: KB articles and learned documents the caller may
// read from the shared RAG index (knowledge_chunks + knowledge_document_acls), then ERP records.
func (rt *daemonRuntime) searchKnowledge(ctx context.Context, actor erpwire.Actor, q string) ([]knowledgeHit, string, error) {
	// A query carrying patient data, or too long to screen, reaches no retrieval, embedder or result list.
	// A clinical one still finds documents (owner 12-07: clinical words pass); records are refused below.
	if st, msg := screenRAGQuery(q); st == hospitalrag.RefusedSensitive || st == hospitalrag.Invalid {
		return []knowledgeHit{}, msg, nil
	}
	terms := kbQueryTerms(q)
	uniform := make(map[string]float64, len(terms))
	for _, t := range terms {
		uniform[t] = 1
	}
	supported := func(text string) bool { return kbCoverage(terms, uniform, text) >= kbMinCoverage }
	hits := []knowledgeHit{}

	// Shared RAG index (kb_articles + Data Factory knowledge_notes with knowledge_document_acls).
	passages, published, _, err := rt.kbRetrieve(ctx, actor, q)
	if err != nil {
		return nil, "", err
	}
	category := make(map[string]string, len(published))
	for _, row := range published {
		category[stringValue(row["id"])] = stringValue(row["category"])
	}
	manifestPaths := map[string]bool{}
	seenDocTitles := map[string]bool{}
	allowLegacy := false
	if entries, mErr := rt.dataFactory.LoadKnowledgeManifest(); mErr == nil {
		allowLegacy = rt.canAdoptLegacyKnowledgeEntries(ctx, actor.OrgID(), entries)
		for _, e := range entries {
			if e.Path != "" {
				manifestPaths[filepath.Clean(e.Path)] = true
			}
		}
	}
	for _, p := range passages[:min(len(passages), knowledgeSearchArticles)] {
		if p.isHop { // graph hops are context for answers, not search results
			continue
		}
		body := kbStripTitle(p)
		if p.SourceKind == "note" {
			seenDocTitles[p.Title] = true
			hits = append(hits, knowledgeHit{
				Kind:      "document",
				Title:     p.Title,
				Excerpt:   clipSnippet(body, knowledgeExcerptRunes),
				Source:    "คลังความรู้ AI",
				ArticleID: p.ArticleID,
				Text:      body,
			})
			continue
		}
		hits = append(hits, knowledgeHit{
			Kind:      "article",
			Title:     p.Title,
			Excerpt:   clipSnippet(body, knowledgeExcerptRunes),
			Source:    category[p.ArticleID],
			ArticleID: p.ArticleID,
		})
	}

	// Legacy disk-only Data Factory files (not yet migrated to manifest) stay admin-only and single-org.
	if allowLegacy && rt.canAccessDataFactory(ctx, actor) {
		pack, err := rt.dataFactory.BuildContextPack(dataFactoryViewer(ctx, actor), q, datafactory.ContextPackOptions{
			SeedLimit: 12, IncludeKinds: []string{"file", "dataset", "chunk"}, Embedder: rt.makeDataFactoryEmbedder(ctx),
		})
		if err != nil {
			log.Printf("ai knowledge: search legacy learned documents: %v", err)
		}
		seen := map[string]bool{}
		docs := 0
		for _, n := range pack.Nodes {
			if docs == knowledgeSearchOthers || n.Path == "" || seen[n.Path] || manifestPaths[filepath.Clean(n.Path)] ||
				(n.Kind == "chunk" && !strings.HasPrefix(n.ID, "chunk:file:") && !strings.HasPrefix(n.ID, "chunk:dataset:")) {
				continue
			}
			name := filepath.Base(n.Path)
			if seenDocTitles[name] || !supported(name+"\n"+n.Snippet) {
				continue
			}
			seen[n.Path] = true
			docs++
			hits = append(hits, knowledgeHit{
				Kind:    "document",
				Title:   name,
				Excerpt: clipSnippet(n.Snippet, knowledgeExcerptRunes),
				Source:  rt.knowledgeSource(n.Path, n.Source),
				Text:    n.Snippet,
			})
		}
	}

	res, err := rt.searchKnowledgeRAG(ctx, actor, q, knowledgeSearchOthers, true, false)
	if err != nil {
		log.Printf("ai knowledge: search records: %v", err)
		return hits, "", nil
	}
	if res.Refused {
		return hits, res.GuardrailMessage, nil
	}
	for _, h := range res.Hits {
		body := strings.TrimSpace(strings.TrimPrefix(h.Content, h.ContextualHeader))
		if h.SourceKind == kbSourceKind ||
			(h.SourceKind == "note" && (seenDocTitles[h.Title] || strings.HasPrefix(body, knowledgeNoteBodyPrefix))) ||
			!supported(h.Title+"\n"+body) {
			continue
		}
		hits = append(hits, knowledgeHit{
			Kind:    "record",
			Title:   h.Title,
			Excerpt: clipSnippet(body, knowledgeExcerptRunes),
			Source:  h.Module,
			Href:    h.Href,
		})
	}
	return hits, "", nil
}
