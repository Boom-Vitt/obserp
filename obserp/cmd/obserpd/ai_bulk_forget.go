package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

// Item 271 ME04, ME12: a forget request matching several of the user's own memories lists them and deletes nothing;
// one confirm (POST /api/v2/ai/memories/forget) deletes exactly the listed ones. The confirm is server code bound
// to the user and conversation, works once, and a new chat message, cancel or ten quiet minutes void it.

const bulkForgetTTL = 10 * time.Minute

// forgetEverythingRe reads "everything about me" in a forget request (spaces dropped for Thai): ความจำทั้งหมด
// ที่เกี่ยวกับฉัน, ทุกอย่างของผม, everything about me, all my memories. It names only the asker's own memories.
var forgetEverythingRe = regexp.MustCompile(`^(?:(?:ความจำ|ข้อมูล|เรื่อง)?(?:ของ(?:ฉัน|ผม|ดิฉัน|หนู|เรา))?(?:ทั้งหมด|ทุกอย่าง|ทุกเรื่อง)(?:ที่)?(?:เกี่ยวกับ(?:ตัว)?(?:ฉัน|ผม|ดิฉัน|หนู|เรา)|ของ(?:ฉัน|ผม|ดิฉัน|หนู|เรา))?|(?i:everything|all(?: of)?(?: my)? memories|all)(?i: (?:about|of) me| you know(?: about me)?)?)$`)

func forgetsEverything(form string) bool {
	s := collapseMemoryWhitespace(form)
	if hasThai(s) {
		s = strings.ReplaceAll(s, " ", "")
	}
	return forgetEverythingRe.MatchString(strings.TrimRight(s, ".!"))
}

type bulkForgetPending struct {
	orgID, userID, convID string
	revisions             map[string]int64 // memory id -> revision as listed
	thai                  bool
	expires               time.Time
}

// offerBulkForget stores the listed memories under a fresh token, replacing any earlier listing in the conversation.
func (rt *daemonRuntime) offerBulkForget(actor erpwire.Actor, convID string, items []aiMemoryItem, thai bool, now time.Time) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	p := bulkForgetPending{orgID: actor.OrgID(), userID: actor.UserID(), convID: bulkForgetConv(convID), revisions: map[string]int64{}, thai: thai, expires: now.Add(bulkForgetTTL)}
	for _, it := range items {
		p.revisions[it.ID] = it.Revision
	}
	st := frontierStateFor(rt)
	st.forgetMu.Lock()
	defer st.forgetMu.Unlock()
	st.dropBulkForgetLocked(actor, convID, now)
	if st.forgetPending == nil {
		st.forgetPending = map[string]bulkForgetPending{}
	}
	st.forgetPending[token] = p
	return token, nil
}

// dropBulkForget voids the user's listing in this conversation: any new chat message answers it with no.
func (rt *daemonRuntime) dropBulkForget(actor erpwire.Actor, convID string, now time.Time) {
	st := frontierStateFor(rt)
	st.forgetMu.Lock()
	defer st.forgetMu.Unlock()
	st.dropBulkForgetLocked(actor, convID, now)
}

// dropUserBulkForget voids every listing of the user: a KB question carries no chat conversation, yet it is a new
// message in the thread the list was shown in (item 271 r1).
func (rt *daemonRuntime) dropUserBulkForget(actor erpwire.Actor, now time.Time) {
	st := frontierStateFor(rt)
	st.forgetMu.Lock()
	defer st.forgetMu.Unlock()
	for tok, p := range st.forgetPending {
		if now.After(p.expires) || (p.orgID == actor.OrgID() && p.userID == actor.UserID()) {
			delete(st.forgetPending, tok)
		}
	}
}

// memoryWithheldTH stands in for a saved memory the patient-data mask cannot clean, such as a labelled name.
const memoryWithheldTH = "[ความจำนี้มีข้อมูลระบุตัวผู้ป่วย จึงไม่แสดง]"

// maskMemoryText screens saved memory text on its way to the client or a reply as typed chat text is screened
// (blankPatientIDs): numbers blanked, and a memory the gate still flags, such as a labelled patient name, withheld
// whole. A memory saved through the memories API is not screened as a chat turn is (item 271 r1, r2).
func maskMemoryText(s string) string {
	if out, _, ok := blankPatientIDs(s); ok {
		return redactImageReply(out)
	}
	return memoryWithheldTH
}

// maskedMemories copies memory items for the client through maskMemoryText.
func maskedMemories(items []aiMemoryItem) []aiMemoryItem {
	out := make([]aiMemoryItem, len(items))
	for i, it := range items {
		it.Content, it.SubjectKey = maskMemoryText(it.Content), maskMemoryText(it.SubjectKey)
		out[i] = it
	}
	return out
}

// maskMemoryFields masks every memory a chat event carries: memory_event's memory and candidates, meta's recall
// and the retrieval hits a memory is indexed as.
func maskMemoryFields(ev map[string]any) {
	for _, k := range []string{"memory", "candidates", "recalled_memories", "rag_hits"} {
		switch v := ev[k].(type) {
		case aiMemoryItem:
			ev[k] = maskedMemories([]aiMemoryItem{v})[0]
		case []aiMemoryItem:
			ev[k] = maskedMemories(v)
		case []ragHit:
			hits := slices.Clone(v)
			for i := range hits {
				if hits[i].SourceKind == "memory" {
					hits[i].Content, hits[i].ContextualHeader = maskMemoryText(hits[i].Content), maskMemoryText(hits[i].ContextualHeader)
				}
			}
			ev[k] = hits
		}
	}
}

func (st *runtimeFrontierState) dropBulkForgetLocked(actor erpwire.Actor, convID string, now time.Time) {
	convID = bulkForgetConv(convID)
	for tok, p := range st.forgetPending {
		if now.After(p.expires) || (p.orgID == actor.OrgID() && p.userID == actor.UserID() && p.convID == convID) {
			delete(st.forgetPending, tok)
		}
	}
}

// bulkForgetConv is the one key a list binds to. PostgreSQL's uuid input and uuid.Validate read any case, braces,
// urn:uuid: and hyphens as the same conversation, so a list keyed on the letters sent outlived a next message that
// spelled its thread another way (item 271 r3, class H). Any hyphen placement folds, wider than PostgreSQL: that
// only voids more lists or redeems one in its own thread.
func bulkForgetConv(convID string) string {
	convID = strings.TrimSpace(convID)
	s := strings.TrimPrefix(strings.ToLower(convID), "urn:uuid:")
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		s = s[1 : len(s)-1]
	}
	if s = strings.ReplaceAll(s, "-", ""); len(s) == 32 {
		if id, err := uuid.Parse(s); err == nil {
			return id.String()
		}
	}
	return convID
}

// takeBulkForget hands out a listing once, and only to the user and conversation it was shown in; a stranger's
// try leaves it for the owner.
func (rt *daemonRuntime) takeBulkForget(actor erpwire.Actor, convID, token string, now time.Time) (bulkForgetPending, bool) {
	convID = bulkForgetConv(convID)
	st := frontierStateFor(rt)
	st.forgetMu.Lock()
	defer st.forgetMu.Unlock()
	for tok, p := range st.forgetPending {
		if subtle.ConstantTimeCompare([]byte(tok), []byte(token)) != 1 {
			continue
		}
		if convID == "" || p.orgID != actor.OrgID() || p.userID != actor.UserID() || p.convID != convID {
			return bulkForgetPending{}, false
		}
		delete(st.forgetPending, tok)
		return p, now.Before(p.expires)
	}
	return bulkForgetPending{}, false
}

// deleteListedMemories deletes, in one write, the listed memories that are still the user's, still active and
// unedited since the listing; a memory saved or edited after it stays.
func (rt *daemonRuntime) deleteListedMemories(ctx context.Context, actor erpwire.Actor, revisions map[string]int64) (int, error) {
	st := frontierStateFor(rt)
	ids := make([]string, 0, len(revisions))
	for id := range revisions {
		if meta, ok := st.getMemoryMeta(actor.OrgID(), actor.UserID(), id); !ok || meta.ValidTo == "" {
			ids = append(ids, id)
		}
	}
	var deleted []string
	err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		owned := []erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
			{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
		}
		sel, err := tx.Select(ctx, erpwire.Select{Table: "agent_memories", Columns: []string{"id", "revision", "agent_id"},
			Where: append(owned, erpwire.Predicate{Column: "id", Op: erpwire.In, Value: ids}), Limit: maxMemoriesPerUser})
		if err != nil {
			return err
		}
		for _, row := range sel.Rows {
			it := rowToMemoryItem(row)
			rev, ok := revisions[it.ID]
			if !ok || rev != it.Revision || it.AgentID != "" {
				continue
			}
			// The delete repeats the owner and revision checks, so an edit that lands after the select still keeps its memory.
			rows, err := tx.Delete(ctx, "agent_memories", append(owned[:2:2],
				erpwire.Predicate{Column: "id", Op: erpwire.Equal, Value: it.ID},
				erpwire.Predicate{Column: "revision", Op: erpwire.Equal, Value: rev}), []string{"id"})
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				deleted = append(deleted, it.ID)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, id := range deleted {
		st.deleteMemoryMeta(actor.OrgID(), actor.UserID(), id)
		rt.deleteMemoryFromHarness(ctx, actor.OrgID(), actor.UserID(), id)
	}
	return len(deleted), nil
}

// bulkForgetAskReply asks for the one confirm in server words only: the card beside the button quotes the list from
// the event it redeems, so saved text never reaches the answer (item 271 r2, class F).
func bulkForgetAskReply(prompt string, n int) string {
	count := strconv.Itoa(n)
	return byLang(hasThai(prompt),
		`พบความจำของคุณที่ตรงกัน `+count+` รายการ ตามรายการด้านล่าง ยังไม่ได้ลบรายการใด กด "ยืนยันลบ" เพื่อลบทั้ง `+count+` รายการ หรือกด "ยกเลิก" เพื่อเก็บไว้ตามเดิม`,
		`Found `+count+` of your memories that match, listed below. Nothing is deleted yet. Press "Delete all" to delete all `+count+`, or "Cancel" to keep them.`)
}

// savedConversation reports whether convID is one of the actor's own saved chats. A bulk forget list is offered
// only there, since the confirm redeems it by that conversation (item 271 r2, class D).
func (rt *daemonRuntime) savedConversation(ctx context.Context, actor erpwire.Actor, convID string) bool {
	if convID == "" || rt.erpStore == nil || (rt.appPool != nil && uuid.Validate(convID) != nil) {
		return false
	}
	found := false
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		sel, err := tx.Select(ctx, erpwire.Select{Table: "agent_conversations", Columns: []string{"id"}, Where: []erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
			{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			{Column: "id", Op: erpwire.Equal, Value: convID},
		}, Limit: 1})
		found = err == nil && len(sel.Rows) > 0
		return err
	})
	return err == nil && found
}

type bulkForgetRequest struct {
	Token          string `json:"token"`
	ConversationID string `json:"conversation_id"`
	Confirm        bool   `json:"confirm"`
}

// handleAIMemoryForget answers the confirm or cancel button of a bulk forget listing.
func (rt *daemonRuntime) handleAIMemoryForget(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		var req bulkForgetRequest
		if err := rpcutil.DecodeJSON(r, 4096, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if !rt.holdsAnyGrant(ctx, actor, agentToolAccess["forget_memory"]) {
			// Revoked since the list: refuse, and use the token up so a returned grant does not revive it (item 271 r1).
			rt.takeBulkForget(actor, strings.TrimSpace(req.ConversationID), strings.TrimSpace(req.Token), now)
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "role_unauthorized", "deleted": 0})
			return
		}
		p, ok := rt.takeBulkForget(actor, strings.TrimSpace(req.ConversationID), strings.TrimSpace(req.Token), now)
		if !ok {
			// Unknown, used, expired, voided, another user's or another conversation's: all read the same.
			rpcutil.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "forget_confirm_expired", "deleted": 0})
			return
		}
		if !req.Confirm {
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": 0,
				"reply": byLang(p.thai, "ยกเลิกแล้ว ไม่ได้ลบความจำใด", "Cancelled. Nothing was deleted.")})
			return
		}
		n, err := rt.deleteListedMemories(ctx, actor, p.revisions)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		reply := byLang(p.thai, "ลบความจำแล้ว "+strconv.Itoa(n)+" รายการ", "Deleted "+strconv.Itoa(n)+" memories.")
		if kept := len(p.revisions) - n; kept > 0 {
			reply += byLang(p.thai, " ("+strconv.Itoa(kept)+" รายการถูกแก้หรือลบไปก่อนแล้ว จึงไม่ได้ลบ)", " ("+strconv.Itoa(kept)+" changed or gone since the list, not deleted)")
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": n, "reply": reply})
	}
}

func byLang(thai bool, th, en string) string {
	if thai {
		return th
	}
	return en
}
