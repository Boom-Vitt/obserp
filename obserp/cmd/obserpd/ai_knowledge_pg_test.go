package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func startBundledKnowledgePostgres(t *testing.T, env *daemonEnv) (context.Context, string, *pgxpool.Pool) {
	t.Helper()
	baseBundle := strings.TrimSpace(os.Getenv("OBSERP_NATIVE_TEST_BUNDLE"))
	if baseBundle == "" {
		const installed = "/Applications/obserp.app/Contents/Resources/bundle"
		if _, err := os.Stat(filepath.Join(installed, "postgres", "bin", "initdb")); err == nil {
			baseBundle = installed
		}
	}
	if baseBundle == "" {
		t.Skip("set OBSERP_NATIVE_TEST_BUNDLE or install /Applications/obserp.app to run the Data Factory PostgreSQL proof")
	}
	repoMigrations, err := filepath.Abs(filepath.Join("..", "..", "..", "db", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(repoMigrations); err != nil {
		t.Fatalf("migrations dir %s: %v", repoMigrations, err)
	}

	staged := t.TempDir()
	for _, entry := range []string{"obserpd", "obserpd.exe", "node", "erp"} {
		src := filepath.Join(baseBundle, entry)
		if _, statErr := os.Stat(src); statErr == nil {
			if linkErr := os.Symlink(src, filepath.Join(staged, entry)); linkErr != nil {
				t.Fatal(linkErr)
			}
		}
	}
	stagedPG := filepath.Join(staged, "postgres")
	if err := os.MkdirAll(stagedPG, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"bin", "lib", "share", "include"} {
		src := filepath.Join(baseBundle, "postgres", entry)
		if _, statErr := os.Stat(src); statErr == nil {
			if linkErr := os.Symlink(src, filepath.Join(stagedPG, entry)); linkErr != nil {
				t.Fatal(linkErr)
			}
		}
	}
	preludeBytes, err := os.ReadFile(filepath.Join(baseBundle, "postgres", "prelude-after-auth.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stagedPG, "prelude-after-auth.sql"), preludeBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(stagedPG, "migrations"), os.DirFS(repoMigrations)); err != nil {
		t.Fatal(err)
	}

	layout, err := bundle.Discover(staged)
	if err != nil || layout.Postgres == "" {
		t.Skipf("staged bundle %q lacks portable Postgres: %v", staged, err)
	}

	reserved := map[int]bool{3100: true, 3200: true, 3210: true, 54329: true, 54339: true, 54429: true}
	var port int
	for range 16 {
		ln, listenErr := net.Listen("tcp", "127.0.0.1:0")
		if listenErr != nil {
			t.Fatal(listenErr)
		}
		candidate := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if !reserved[candidate] {
			port = candidate
			break
		}
	}
	if port == 0 {
		t.Fatal("could not reserve free loopback port")
	}

	t.Setenv("OBSERP_PG_PORT", strconv.Itoa(port))
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	kbNoModel(t, env)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)

	base := t.TempDir()
	pgData := filepath.Join(base, "pg")
	if err := bundle.EnsurePostgres(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsurePostgres: %v", err)
	}
	t.Cleanup(func() { _ = bundle.StopPostgres(layout, pgData) })
	if err := bundle.EnsureSlimDatabase(ctx, layout, pgData); err != nil {
		t.Fatalf("EnsureSlimDatabase: %v", err)
	}

	pwBytes, err := os.ReadFile(filepath.Join(pgData+".secrets", "admin.password"))
	if err != nil {
		t.Fatal(err)
	}
	dsn := fmt.Sprintf("postgresql://boombignose:%s@127.0.0.1:%d/boombignose?sslmode=disable",
		url.QueryEscape(strings.TrimSpace(string(pwBytes))), port)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)

	if _, err := admin.Exec(ctx, `UPDATE private.authentication_policy SET totp_required = false WHERE singleton`); err != nil {
		t.Fatalf("disable totp policy: %v", err)
	}
	return ctx, pgData, admin
}

// TestAIKnowledgePostgresHTTPProof proves Data Factory / Knowledge upload-to-indexed
// persistence against a bundled PostgreSQL cluster with real app roles (admin,
// accountant+grp_cfo, member+clinic_staff): authenticated uploads index chunks
// through knowledge_notes triggers without elevated table grants, re-uploads and
// deletes propagate cleanly, role-restricted docs stay hidden from unauthorized
// roles, member delete attempts are rejected by both HTTP and PostgreSQL RLS,
// and blurry scans are flagged without silent indexing.
func TestAIKnowledgePostgresHTTPProof(t *testing.T) {
	env := testEnv()
	ctx, pgData, admin := startBundledKnowledgePostgres(t, env)
	base := filepath.Dir(pgData)

	exec := func(q string, args ...any) {
		t.Helper()
		if _, execErr := admin.Exec(ctx, q, args...); execErr != nil {
			t.Fatalf("%s: %v", q, execErr)
		}
	}

	org := uuid.NewString()
	password := "DF-PG-Proof-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'Hospital Knowledge PG Proof', $2)`, org, "df-pg-proof-"+org[:8])
	exec(`INSERT INTO public.kb_articles (id, org_id, title, category, body, status) VALUES
		($1::uuid, $3::uuid, 'นโยบายควบคุมการติดเชื้อ', 'พยาบาล', 'ล้างมือก่อนตรวจผู้ป่วยทุกครั้ง', 'published'),
		($2::uuid, $3::uuid, 'ระเบียบเบิกเวชภัณฑ์', 'คลังยา', 'เบิกเวชภัณฑ์ผ่านระบบคลังก่อน 15:00 น.', 'published')`,
		uuid.NewString(), uuid.NewString(), org)

	userSpecs := []struct {
		key      string
		baseRole string
		extraKey string
	}{
		{key: "admin", baseRole: "admin"},
		{key: "cfo", baseRole: "accountant", extraKey: "grp_cfo"},
		{key: "nurse", baseRole: "member", extraKey: "clinic_staff"},
	}
	userIDs := make(map[string]string, len(userSpecs))
	for _, u := range userSpecs {
		uid := uuid.NewString()
		userIDs[u.key] = uid
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"hospital"}'::jsonb)`,
			uid, u.key+"@hospital.test", hash)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`,
			org, uid, u.baseRole)
		if u.extraKey != "" {
			exec(`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3) ON CONFLICT DO NOTHING`,
				org, uid, u.extraKey)
		}
	}

	rt, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		DataDir:         pgData,
		DataFactoryDir:  filepath.Join(base, "df"),
		CookieMasterKey: testDaemonKey(77),
	}, "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	rt.photoReviewer = fixturePhotoReview
	rt.knowledgeOCR = func(_ context.Context, _ string, _ int, raw []byte) (datafactory.PageOCRResult, error) {
		if ok, reason := datafactory.CheckScanImageQuality(raw); !ok {
			return datafactory.PageOCRResult{}, &datafactory.PageRefusedError{ReasonTH: reason}
		}
		return datafactory.PageOCRResult{Text: "Readable scan in the office"}, nil
	}
	if err := rt.dataFactory.BindWorkspace(ctx, org); err != nil {
		rt.Close()
		t.Fatalf("BindWorkspace: %v", err)
	}
	ts := httptest.NewServer(rt.server)
	t.Cleanup(func() {
		ts.Close()
		rt.Close()
	})

	client := &http.Client{Timeout: 30 * time.Second}
	login := func(key string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login",
			map[string]string{"email": key + "@hospital.test", "password": password}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s: %d %s", key, res.StatusCode, body)
		}
		return cookie
	}

	adminCookie := login("admin")
	cfoCookie := login("cfo")
	nurseCookie := login("nurse")

	chunkCount := func(noteID string) int {
		t.Helper()
		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE org_id = $1::uuid AND source_kind = 'note' AND source_id = $2::uuid`, org, noteID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	noteCount := func(noteID string) int {
		t.Helper()
		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_notes WHERE org_id = $1::uuid AND id = $2::uuid`, org, noteID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Pre-seed one failed manifest entry (as left on disk before upgrading past the SQLSTATE 42501 bug)
	// and verify the first knowledge GET recovers it automatically without raw DB text and without a new upload.
	kDir := rt.dataFactory.KnowledgeDir()
	if err := os.MkdirAll(kDir, 0o700); err != nil {
		t.Fatal(err)
	}
	recoveredBytes := []byte("# คู่มือฟื้นฟูหลังอัปเดต\nRECOVERY-TOKEN-956 เมื่อเปิดหน้าคลังความรู้ ระบบต้องจัดทำดัชนีเอกสารที่ค้างอัตโนมัติ\n")
	recoveredPath := filepath.Join(kDir, "recovered-sop.md")
	if err := os.WriteFile(recoveredPath, recoveredBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	recSum := sha256.Sum256(recoveredBytes)
	recHex := hex.EncodeToString(recSum[:])
	recEntry := []datafactory.LearnedFile{{
		ID:        "doc:" + recHex[:24],
		SHA256:    recHex,
		Name:      "recovered-sop.md",
		KindLabel: "Markdown",
		State:     "failed",
		StatusTH:  "อ่านไม่สำเร็จ",
		ReasonTH:  "บันทึกเข้าดัชนีค้นหาไม่สำเร็จ: ERROR: permission denied for table knowledge_chunks (SQLSTATE 42501)",
		RoleTH:    "ทุกคนในองค์กร",
		UpdatedAt: time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
		Path:      recoveredPath,
	}}
	recJSON, err := json.Marshal(recEntry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kDir, ".knowledge-manifest.json"), recJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	var preRecovered knowledgeResponse
	if code := knowledgeGet(t, client, ts, adminCookie, http.MethodGet, "/api/v2/ai/knowledge", &preRecovered); code != http.StatusOK {
		t.Fatalf("initial knowledge get: %d", code)
	}
	if preRecovered.Status.Documents != 0 {
		t.Fatalf("failed pre-recovery row must not count as ready doc: %+v", preRecovered.Status)
	}
	for _, f := range preRecovered.Status.Files {
		for _, badTok := range []string{"knowledge_chunks", "SQLSTATE", "42501", "ERROR:"} {
			if strings.Contains(f.ReasonTH, badTok) {
				t.Fatalf("raw DB text %q leaked in initial status ReasonTH: %q", badTok, f.ReasonTH)
			}
		}
	}
	recovered := waitKnowledgeSettled(t, client, ts, adminCookie)
	if recovered.Status.Documents != 1 || recovered.Status.Failed != 0 || len(recovered.Status.Files) != 1 {
		t.Fatalf("startup recovery did not complete cleanly: %+v", recovered.Status)
	}
	recFile := recovered.Status.Files[0]
	if recFile.Name != "recovered-sop.md" || recFile.State != "ready" || recFile.StatusTH != "พร้อมใช้" || recFile.NoteID == "" {
		t.Fatalf("recovered file invalid: %+v", recFile)
	}
	if noteCount(recFile.NoteID) != 1 || chunkCount(recFile.NoteID) == 0 {
		t.Fatalf("recovered file missing DB note/chunks: note=%d chunks=%d", noteCount(recFile.NoteID), chunkCount(recFile.NoteID))
	}
	if recAsk := kbAsk(t, ts, client, adminCookie, "RECOVERY-TOKEN-956", ""); recAsk.Refused {
		t.Fatalf("recovered doc not answerable via kb/ask: %+v", recAsk)
	}

	triageV1 := makeTextPDFBytes(t, []string{
		"ER-TRIAGE-V1 Emergency Triage ESI Level 1 Critical Resuscitation Bay Red-1 immediate response within 0 minutes",
	})
	eightPages := make([]string, 8)
	for i := range eightPages {
		eightPages[i] = fmt.Sprintf("PDPA-HOSPITAL-8P Page %d Hospital patient health data retention and consent policy clause %d", i+1, i+1)
	}
	generalAndBad := map[string][]byte{
		"er-triage.pdf":       triageV1,
		"room-tariff.csv":     append([]byte("\xEF\xBB\xBF"), []byte("room_type,rate_thb,wing\nICU Single,14500,อาคาร A\nWard Standard,3200,อาคาร B\n")...),
		"staff-handbook.docx": makeDOCXBytes(t, []string{"คู่มือบุคลากรโรงพยาบาลสาธิต", "สิทธิการลาพักร้อนพยาบาลอายุงานครบ 1 ปี ลาพักร้อนได้ 14 วันทำการ และยื่นล่วงหน้า 7 วัน"}),
		"pdpa-8p.pdf":         makeTextPDFBytes(t, eightPages),
		"washed-out.jpg":      makeFaintScanImage(t),
	}
	code, up := knowledgeUploadBytes(t, client, ts, adminCookie, "", generalAndBad)
	if code != http.StatusOK || up.Added != 5 {
		t.Fatalf("upload 4 general + 1 blurry scan: code=%d %+v", code, up)
	}
	finDoc := map[string][]byte{
		"doctor-fee-wht.docx": makeDOCXBytes(t, []string{"FINANCE-ONLY ระเบียบค่าธรรมเนียมแพทย์ DF", "การจ่ายค่าธรรมเนียมแพทย์ DF รอบวันที่ 25 หักภาษี ณ ที่จ่าย ภ.ง.ด.53 อัตรา 3% และต้องกระทบยอดบัญชีทุกสิ้นเดือน"}),
	}
	code, upFin := knowledgeUploadBytes(t, client, ts, adminCookie, "accountant", finDoc)
	if code != http.StatusOK || upFin.Added != 1 {
		t.Fatalf("upload accountant docx: code=%d %+v", code, upFin)
	}

	settled := waitKnowledgeSettled(t, client, ts, adminCookie)
	if settled.Status.Articles != 2 || settled.Status.Documents != 6 || settled.Status.Flagged != 1 || settled.Status.Failed != 0 || len(settled.Status.Files) != 7 {
		t.Fatalf("unexpected settled status: %+v", settled.Status)
	}

	byName := make(map[string]datafactory.LearnedFile, len(settled.Status.Files))
	readyNames := []string{"recovered-sop.md", "er-triage.pdf", "room-tariff.csv", "staff-handbook.docx", "pdpa-8p.pdf", "doctor-fee-wht.docx"}
	for _, f := range settled.Status.Files {
		byName[f.Name] = f
	}
	for _, name := range readyNames {
		f, ok := byName[name]
		if !ok || f.State != "ready" || f.StatusTH != "พร้อมใช้" || f.NoteID == "" {
			t.Fatalf("ready doc %s invalid: %+v", name, f)
		}
	}
	bad := byName["washed-out.jpg"]
	if bad.State != "flagged" || bad.NoteID != "" || !strings.Contains(bad.ReasonTH, "จางหรือเบลอ") {
		t.Fatalf("washed-out scan should be flagged without note: %+v", bad)
	}

	var totalChunks int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE org_id = $1::uuid AND source_kind = 'note'`, org).Scan(&totalChunks); err != nil {
		t.Fatal(err)
	}
	if totalChunks < len(readyNames) {
		t.Fatalf("expected >= %d indexed chunks in knowledge_chunks, got %d", len(readyNames), totalChunks)
	}
	for _, name := range readyNames {
		nid := byName[name].NoteID
		if noteCount(nid) != 1 || chunkCount(nid) == 0 {
			t.Fatalf("%s missing DB note/chunks: note=%d chunks=%d", name, noteCount(nid), chunkCount(nid))
		}
	}

	// Duplicate exact upload returns duplicate=1 and keeps 6 files.
	code, dupUp := knowledgeUploadBytes(t, client, ts, adminCookie, "", map[string][]byte{"er-triage.pdf": triageV1})
	if code != http.StatusOK || dupUp.Duplicate != 1 || dupUp.Added != 0 || dupUp.Status.Documents != 6 {
		t.Fatalf("duplicate upload: code=%d %+v", code, dupUp)
	}

	// Re-upload updated content under the same filename: triggers replace old chunks cleanly without SQLSTATE 42501.
	oldTriageNoteID := byName["er-triage.pdf"].NoteID
	triageV2 := makeTextPDFBytes(t, []string{
		"ER-TRIAGE-V2 Updated Emergency Triage ESI Level 1 Critical Resuscitation Bay Red-2 protocol revision",
	})
	code, updUp := knowledgeUploadBytes(t, client, ts, adminCookie, "", map[string][]byte{"er-triage.pdf": triageV2})
	if code != http.StatusOK || updUp.Added != 1 {
		t.Fatalf("updated upload: code=%d %+v", code, updUp)
	}
	settled = waitKnowledgeSettled(t, client, ts, adminCookie)
	if settled.Status.Documents != 6 || settled.Status.Flagged != 1 {
		t.Fatalf("status after updated upload: %+v", settled.Status)
	}
	var newTriage datafactory.LearnedFile
	for _, f := range settled.Status.Files {
		byName[f.Name] = f
		if f.Name == "er-triage.pdf" {
			newTriage = f
		}
	}
	if newTriage.State != "ready" || newTriage.NoteID == "" || chunkCount(newTriage.NoteID) == 0 {
		t.Fatalf("updated er-triage.pdf did not re-index cleanly: %+v", newTriage)
	}
	if newTriage.NoteID != oldTriageNoteID && (noteCount(oldTriageNoteID) != 0 || chunkCount(oldTriageNoteID) != 0) {
		t.Fatalf("old replaced note/chunks remained: note=%d chunks=%d", noteCount(oldTriageNoteID), chunkCount(oldTriageNoteID))
	}
	var v1Search, v2Search knowledgeSearchResponse
	knowledgeGet(t, client, ts, adminCookie, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape("ER-TRIAGE-V1"), &v1Search)
	if slices.ContainsFunc(v1Search.Hits, func(h knowledgeHit) bool { return strings.Contains(h.Excerpt, "ER-TRIAGE-V1") }) {
		t.Fatalf("old content still searchable after re-upload: %+v", v1Search.Hits)
	}
	newTriageNoteID := newTriage.NoteID
	knowledgeGet(t, client, ts, adminCookie, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape("ER-TRIAGE-V2"), &v2Search)
	if !slices.ContainsFunc(v2Search.Hits, func(h knowledgeHit) bool { return h.ArticleID == newTriageNoteID }) {
		t.Fatalf("new content missing from search: %+v", v2Search.Hits)
	}
	if v2Ask := kbAsk(t, ts, client, adminCookie, "ER-TRIAGE-V2 Bay Red-2 protocol", ""); v2Ask.Refused || !strings.Contains(v2Ask.Answer, "Bay Red-2") {
		t.Fatalf("kb/ask did not answer updated upload: %+v", v2Ask)
	}

	// Role ACL: admin and cfo (accountant+grp_cfo) read doctor-fee-wht.docx; nurse (member+clinic_staff) cannot.
	finQuery := "ค่าธรรมเนียมแพทย์ DF ภ.ง.ด.53"
	finNoteID := byName["doctor-fee-wht.docx"].NoteID
	// The library writes manual edges separately from imported note links.
	checkGraph := func(cookie *http.Cookie, linked bool) {
		t.Helper()
		var result ragSearchResult
		if code := knowledgeGet(t, client, ts, cookie, http.MethodGet, "/api/v2/ai/rag/search?q=956", &result); code != http.StatusOK {
			t.Fatalf("RAG status %d", code)
		}
		seed, neighbor := false, false
		for _, hit := range result.Hits {
			seed = seed || hit.SourceID == recFile.NoteID
			if hit.SourceID == finNoteID {
				if !linked || hit.MatchKind != "graph" || hit.Href != "/notes/"+finNoteID || hit.CitationID != "note:"+finNoteID+"#graph" || !strings.Contains(hit.Content, "FINANCE-ONLY") {
					t.Fatalf("unexpected finance result, linked=%v, kind=%q", linked, hit.MatchKind)
				}
				neighbor = true
			}
		}
		if !seed || neighbor != linked {
			t.Fatalf("seed=%v neighbor=%v want neighbor=%v", seed, neighbor, linked)
		}
	}
	checkGraph(adminCookie, false)
	link := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/library/links", map[string]any{
		"src_kind": libKindNote, "src_id": recFile.NoteID, "dst_kind": libKindNote, "dst_id": finNoteID, "relation": "references",
	}, adminCookie)
	var created struct{ Link struct{ ID string } }
	if json.Unmarshal(readAllClose(t, link), &created) != nil || link.StatusCode != http.StatusCreated || created.Link.ID == "" {
		t.Fatalf("create note link: %d", link.StatusCode)
	}
	checkGraph(nurseCookie, false)
	checkGraph(adminCookie, true)
	if code := knowledgeGet(t, client, ts, adminCookie, http.MethodDelete, "/api/v2/library/links?id="+created.Link.ID, nil); code != http.StatusOK {
		t.Fatalf("unlink: %d", code)
	}
	checkGraph(adminCookie, false)

	for _, r := range []struct {
		name   string
		cookie *http.Cookie
	}{{"admin", adminCookie}, {"cfo", cfoCookie}} {
		var sr knowledgeSearchResponse
		if c := knowledgeGet(t, client, ts, r.cookie, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(finQuery), &sr); c != http.StatusOK {
			t.Fatalf("%s search: %d", r.name, c)
		}
		if !slices.ContainsFunc(sr.Hits, func(h knowledgeHit) bool { return h.ArticleID == finNoteID }) {
			t.Fatalf("%s should find doctor-fee-wht.docx in search, got %+v", r.name, sr.Hits)
		}
		if ask := kbAsk(t, ts, client, r.cookie, finQuery, ""); ask.Refused {
			t.Fatalf("%s kb/ask refused restricted doc: %+v", r.name, ask)
		}
	}

	hrQuery := "ลาพักร้อนพยาบาลอายุงานครบ 1 ปี"
	hrNoteID := byName["staff-handbook.docx"].NoteID
	var nurseHRSearch, nurseFinSearch knowledgeSearchResponse
	knowledgeGet(t, client, ts, nurseCookie, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(hrQuery), &nurseHRSearch)
	if !slices.ContainsFunc(nurseHRSearch.Hits, func(h knowledgeHit) bool { return h.ArticleID == hrNoteID }) {
		t.Fatalf("nurse should find org-wide staff-handbook.docx, got %+v", nurseHRSearch.Hits)
	}
	if nurseHRAsk := kbAsk(t, ts, client, nurseCookie, hrQuery, ""); nurseHRAsk.Refused {
		t.Fatalf("nurse kb/ask refused org-wide doc: %+v", nurseHRAsk)
	}
	knowledgeGet(t, client, ts, nurseCookie, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(finQuery), &nurseFinSearch)
	if slices.ContainsFunc(nurseFinSearch.Hits, func(h knowledgeHit) bool { return h.ArticleID == finNoteID }) {
		t.Fatalf("nurse saw accountant-only doctor-fee-wht.docx in search: %+v", nurseFinSearch.Hits)
	}
	if nurseFinAsk := kbAsk(t, ts, client, nurseCookie, finQuery, ""); !nurseFinAsk.Refused || len(nurseFinAsk.Citations) != 0 {
		t.Fatalf("nurse kb/ask leaked accountant-only doc: %+v", nurseFinAsk)
	}
	if c := knowledgeGet(t, client, ts, nurseCookie, http.MethodGet, "/api/v2/kb/articles/"+byName["doctor-fee-wht.docx"].NoteID, nil); c != http.StatusNotFound {
		t.Fatalf("nurse fetched restricted article directly: %d", c)
	}

	// Member delete protection: HTTP returns 403; raw authenticated SQL cannot delete knowledge_chunks (42501) or admin's knowledge_notes (0 rows via RLS).
	handbook := byName["staff-handbook.docx"]
	if c := knowledgeGet(t, client, ts, nurseCookie, http.MethodDelete, "/api/v2/ai/knowledge?id="+url.QueryEscape(handbook.ID), nil); c != http.StatusForbidden {
		t.Fatalf("member HTTP delete status: %d, want 403", c)
	}
	var nurseSessID, nurseAAL string
	if err := admin.QueryRow(ctx, `SELECT id::text, coalesce(aal, 'aal1') FROM auth.sessions WHERE user_id = $1::uuid ORDER BY created_at DESC LIMIT 1`,
		userIDs["nurse"]).Scan(&nurseSessID, &nurseAAL); err != nil {
		t.Fatalf("query nurse session: %v", err)
	}
	nurseClaims, err := json.Marshal(map[string]string{
		"sub":        userIDs["nurse"],
		"session_id": nurseSessID,
		"aal":        nurseAAL,
		"role":       "authenticated",
	})
	if err != nil {
		t.Fatal(err)
	}
	withNurseRoleTx := func(fn func(pgx.Tx) error) {
		t.Helper()
		tx, txErr := admin.Begin(ctx)
		if txErr != nil {
			t.Fatal(txErr)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, txErr = tx.Exec(ctx, `SET LOCAL ROLE authenticated`); txErr != nil {
			t.Fatal(txErr)
		}
		if _, txErr = tx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true)`, string(nurseClaims)); txErr != nil {
			t.Fatal(txErr)
		}
		if fnErr := fn(tx); fnErr != nil {
			t.Fatal(fnErr)
		}
	}
	withNurseRoleTx(func(tx pgx.Tx) error {
		_, delErr := tx.Exec(ctx, `DELETE FROM public.knowledge_chunks WHERE org_id = $1::uuid`, org)
		var pgErr *pgconn.PgError
		if !errors.As(delErr, &pgErr) || pgErr.Code != "42501" {
			return fmt.Errorf("expected SQLSTATE 42501 deleting knowledge_chunks as authenticated, got %v", delErr)
		}
		return nil
	})
	withNurseRoleTx(func(tx pgx.Tx) error {
		tag, delErr := tx.Exec(ctx, `DELETE FROM public.knowledge_notes WHERE org_id = $1::uuid AND id = $2::uuid`, org, handbook.NoteID)
		if delErr != nil {
			return fmt.Errorf("delete knowledge_notes RLS check: %w", delErr)
		}
		if tag.RowsAffected() != 0 {
			return fmt.Errorf("member affected %d rows deleting admin note", tag.RowsAffected())
		}
		return nil
	})

	// Admin delete removes note, chunks, search results, and kb/ask answers.
	var delResp knowledgeResponse
	if c := knowledgeGet(t, client, ts, adminCookie, http.MethodDelete, "/api/v2/ai/knowledge?id="+url.QueryEscape(handbook.ID), &delResp); c != http.StatusOK || delResp.Status.Documents != 5 {
		t.Fatalf("admin delete: code=%d %+v", c, delResp)
	}
	if noteCount(handbook.NoteID) != 0 || chunkCount(handbook.NoteID) != 0 {
		t.Fatalf("deleted doc left DB rows: note=%d chunks=%d", noteCount(handbook.NoteID), chunkCount(handbook.NoteID))
	}
	var afterDelSearch knowledgeSearchResponse
	knowledgeGet(t, client, ts, adminCookie, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape(hrQuery), &afterDelSearch)
	if slices.ContainsFunc(afterDelSearch.Hits, func(h knowledgeHit) bool { return strings.Contains(h.Title, "staff-handbook.docx") }) {
		t.Fatalf("deleted doc still in search: %+v", afterDelSearch.Hits)
	}
	if afterDelAsk := kbAsk(t, ts, client, adminCookie, hrQuery, ""); !afterDelAsk.Refused {
		t.Fatalf("deleted doc still answered kb/ask: %+v", afterDelAsk)
	}
}

// TestAIKnowledgePostgresCrossOrgAndSessionRevocation verifies multi-org manifest isolation,
// original-uploader author_id attribution, and immediate termination of background writes on
// session revocation (logout) or admin role demotion against bundled PostgreSQL.
func TestAIKnowledgePostgresCrossOrgAndSessionRevocation(t *testing.T) {
	env := testEnv()
	ctx, pgData, admin := startBundledKnowledgePostgres(t, env)
	base := filepath.Dir(pgData)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	orgA, orgB := uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'Org Alpha', $3), ($2::uuid, 'Org Beta', $4)`,
		orgA, orgB, "org-alpha-"+orgA[:8], "org-beta-"+orgB[:8])

	password := "DF-Security-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	users := []struct {
		key, org, role string
	}{
		{"adminA1", orgA, "admin"},
		{"adminA2", orgA, "admin"},
		{"adminB", orgB, "admin"},
	}
	userIDs := make(map[string]string, len(users))
	for _, u := range users {
		uid := uuid.NewString()
		userIDs[u.key] = uid
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"hospital"}'::jsonb)`,
			uid, strings.ToLower(u.key)+"@hospital.test", hash)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`,
			u.org, uid, u.role)
	}

	noteCountForOrg := func(orgID, titleSub string) int {
		t.Helper()
		var n int
		if titleSub == "" {
			if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_notes WHERE org_id = $1::uuid`, orgID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_notes WHERE org_id = $1::uuid AND title LIKE $2`, orgID, "%"+titleSub+"%").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	chunkCountForOrg := func(orgID string) int {
		t.Helper()
		var n int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE org_id = $1::uuid AND source_kind = 'note'`, orgID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	loginAs := func(client *http.Client, rt *daemonRuntime, ts *httptest.Server, key string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login",
			map[string]string{"email": strings.ToLower(key) + "@hospital.test", "password": password}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s: %d %s", key, res.StatusCode, body)
		}
		return cookie
	}

	seedOrgAFailed := func(kDir string) {
		t.Helper()
		orgDir := filepath.Join(kDir, strings.ToLower(orgA))
		if err := os.MkdirAll(orgDir, 0o700); err != nil {
			t.Fatal(err)
		}
		docBytes := []byte("# Org A Secret\nORG-A-ONLY-SECRET-956 confidential policy document\n")
		docPath := filepath.Join(orgDir, "org-a-secret.md")
		if err := os.WriteFile(docPath, docBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(docBytes)
		manifest := []datafactory.LearnedFile{{
			ID:         "doc:" + hex.EncodeToString(sum[:])[:24],
			OrgID:      strings.ToLower(orgA),
			UploaderID: userIDs["adminA1"],
			SHA256:     hex.EncodeToString(sum[:]),
			Name:       "org-a-secret.md",
			KindLabel:  "Markdown",
			State:      "failed",
			StatusTH:   "อ่านไม่สำเร็จ",
			RoleTH:     "ทุกคนในองค์กร",
			UpdatedAt:  time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
			Path:       docPath,
		}}
		raw, _ := json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(kDir, ".knowledge-manifest.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	client := &http.Client{Timeout: 30 * time.Second}

	// Part A1: Daemon bound to orgB sees failed orgA entry on shared KnowledgeDir; adminB GET/POST/search never index or leak it.
	rtB, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		DataDir:         pgData,
		DataFactoryDir:  filepath.Join(base, "df-b"),
		CookieMasterKey: testDaemonKey(78),
	}, "")
	if err != nil {
		t.Fatalf("buildDaemon rtB: %v", err)
	}
	if err := rtB.dataFactory.BindWorkspace(ctx, orgB); err != nil {
		rtB.Close()
		t.Fatalf("BindWorkspace orgB: %v", err)
	}
	seedOrgAFailed(rtB.dataFactory.KnowledgeDir())
	tsB := httptest.NewServer(rtB.server)
	adminBCookieB := loginAs(client, rtB, tsB, "adminB")

	var bGet, bRetry knowledgeResponse
	if c := knowledgeGet(t, client, tsB, adminBCookieB, http.MethodGet, "/api/v2/ai/knowledge", &bGet); c != http.StatusOK || bGet.Status.Documents != 0 || bGet.Status.Failed != 0 || len(bGet.Status.Files) != 0 {
		tsB.Close()
		rtB.Close()
		t.Fatalf("orgB GET leaked or counted orgA manifest entry: code=%d %+v", c, bGet)
	}
	if c := knowledgeGet(t, client, tsB, adminBCookieB, http.MethodPost, "/api/v2/ai/knowledge", &bRetry); c != http.StatusOK || bRetry.Status.Documents != 0 || len(bRetry.Status.Files) != 0 {
		tsB.Close()
		rtB.Close()
		t.Fatalf("orgB POST retry touched orgA entry: code=%d %+v", c, bRetry)
	}
	rtB.dfJobWG.Wait()
	if noteCountForOrg(orgA, "") != 0 || noteCountForOrg(orgB, "") != 0 || chunkCountForOrg(orgB) != 0 {
		tsB.Close()
		rtB.Close()
		t.Fatalf("orgB indexed orgA secret: notesA=%d notesB=%d chunksB=%d", noteCountForOrg(orgA, ""), noteCountForOrg(orgB, ""), chunkCountForOrg(orgB))
	}
	var bSearch knowledgeSearchResponse
	knowledgeGet(t, client, tsB, adminBCookieB, http.MethodGet, "/api/v2/ai/knowledge/search?q="+url.QueryEscape("ORG-A-ONLY-SECRET-956"), &bSearch)
	if len(bSearch.Hits) != 0 {
		tsB.Close()
		rtB.Close()
		t.Fatalf("orgB search returned hits for orgA secret: %+v", bSearch.Hits)
	}
	loadedAfterB, lErr := rtB.dataFactory.LoadKnowledgeManifest()
	if lErr != nil || len(loadedAfterB) != 1 || loadedAfterB[0].State != "failed" || !strings.EqualFold(loadedAfterB[0].OrgID, orgA) {
		tsB.Close()
		rtB.Close()
		t.Fatalf("orgB mutated orgA manifest entry: %+v err=%v", loadedAfterB, lErr)
	}
	tsB.Close()
	rtB.Close()

	// Part A2: Daemon bound to orgA blocks adminB (403) and lets adminA1 recover orgA's failed entry into orgA only.
	rtA, err := buildDaemon(ctx, daemonConfig{
		Env:             env,
		DataDir:         pgData,
		DataFactoryDir:  filepath.Join(base, "df-a"),
		CookieMasterKey: testDaemonKey(79),
	}, "")
	if err != nil {
		t.Fatalf("buildDaemon rtA: %v", err)
	}
	if err := rtA.dataFactory.BindWorkspace(ctx, orgA); err != nil {
		rtA.Close()
		t.Fatalf("BindWorkspace orgA: %v", err)
	}
	seedOrgAFailed(rtA.dataFactory.KnowledgeDir())
	tsA := httptest.NewServer(rtA.server)
	t.Cleanup(func() {
		tsA.Close()
		rtA.Close()
	})

	adminBCookieA := loginAs(client, rtA, tsA, "adminB")
	if c := knowledgeGet(t, client, tsA, adminBCookieA, http.MethodGet, "/api/v2/ai/knowledge", nil); c != http.StatusForbidden {
		t.Fatalf("orgB admin on orgA daemon GET status=%d, want 403", c)
	}
	adminA1Cookie := loginAs(client, rtA, tsA, "adminA1")
	adminA2Cookie := loginAs(client, rtA, tsA, "adminA2")

	var preA knowledgeResponse
	if c := knowledgeGet(t, client, tsA, adminA1Cookie, http.MethodGet, "/api/v2/ai/knowledge", &preA); c != http.StatusOK {
		t.Fatalf("adminA1 GET: %d", c)
	}
	settledA := waitKnowledgeSettled(t, client, tsA, adminA1Cookie)
	if settledA.Status.Documents != 1 || noteCountForOrg(orgA, "Org A Secret") != 1 || noteCountForOrg(orgB, "") != 0 {
		t.Fatalf("adminA1 did not recover orgA entry exclusively: %+v notesA=%d notesB=%d", settledA.Status, noteCountForOrg(orgA, "Org A Secret"), noteCountForOrg(orgB, ""))
	}

	// Part B: Queued multi-admin uploads in the same org preserve each uploader's author_id.
	enteredGate := make(chan struct{})
	releaseGate := make(chan struct{})
	var gateOnce sync.Once
	rtA.dfJobMu.Lock()
	rtA.onKnowledgeEntryDone = func(name string) {
		if name == "01-gate.md" {
			gateOnce.Do(func() { close(enteredGate) })
			<-releaseGate
		}
	}
	rtA.dfJobMu.Unlock()

	code, upA1 := knowledgeUpload(t, client, tsA, adminA1Cookie, map[string]string{
		"01-gate.md":  "# Gate Doc\nMULTI-ADMIN-GATE-1 initial document",
		"02-by-a1.md": "# By A1\nAUTHOR-A1-DOC uploaded by adminA1",
	})
	if code != http.StatusOK || upA1.Added != 2 {
		t.Fatalf("upload A1: code=%d %+v", code, upA1)
	}
	<-enteredGate
	code, upA2 := knowledgeUpload(t, client, tsA, adminA2Cookie, map[string]string{
		"03-by-a2.md": "# By A2\nAUTHOR-A2-DOC uploaded by adminA2 while A1 ran",
	})
	if code != http.StatusOK || upA2.Added != 1 {
		close(releaseGate)
		t.Fatalf("upload A2: code=%d %+v", code, upA2)
	}
	close(releaseGate)
	afterMulti := waitKnowledgeSettled(t, client, tsA, adminA1Cookie)
	rtA.dfJobMu.Lock()
	rtA.onKnowledgeEntryDone = nil
	rtA.dfJobMu.Unlock()

	byName := map[string]datafactory.LearnedFile{}
	for _, f := range afterMulti.Status.Files {
		byName[f.Name] = f
	}
	for name, wantAuthor := range map[string]string{"02-by-a1.md": userIDs["adminA1"], "03-by-a2.md": userIDs["adminA2"]} {
		f := byName[name]
		var gotAuthor string
		if err := admin.QueryRow(ctx, `SELECT author_id::text FROM public.knowledge_notes WHERE org_id = $1::uuid AND id = $2::uuid`, orgA, f.NoteID).Scan(&gotAuthor); err != nil {
			t.Fatalf("author query for %s: %v", name, err)
		}
		if gotAuthor != wantAuthor {
			t.Fatalf("%s author_id = %s, want %s", name, gotAuthor, wantAuthor)
		}
	}

	// Part C: Mid-run session revocation (POST /api/auth/logout) stops the run before subsequent entries.
	rtA.dfJobMu.Lock()
	rtA.onKnowledgeEntryDone = func(name string) {
		if name == "revoke-1.md" {
			logoutRes := doSameOriginReq(t, client, http.MethodPost, tsA.URL, "/api/auth/logout", nil, adminA1Cookie)
			body := readAllClose(t, logoutRes)
			if logoutRes.StatusCode != http.StatusOK {
				t.Errorf("mid-run logout status=%d body=%s", logoutRes.StatusCode, body)
			}
		}
	}
	rtA.dfJobMu.Unlock()

	code, upRev := knowledgeUpload(t, client, tsA, adminA1Cookie, map[string]string{
		"revoke-1.md": "# Revoke 1\nBEFORE-REVOKE-TOKEN processed before logout",
		"revoke-2.md": "# Revoke 2\nAFTER-REVOKE-TOKEN must not be indexed",
	})
	if code != http.StatusOK || upRev.Added != 2 {
		t.Fatalf("upload revoke batch: code=%d %+v", code, upRev)
	}
	rtA.dfJobWG.Wait()
	rtA.dfJobMu.Lock()
	rtA.onKnowledgeEntryDone = nil
	rtA.dfJobMu.Unlock()

	if noteCountForOrg(orgA, "Revoke 1") != 1 {
		t.Fatalf("expected revoke-1.md note before logout, got %d", noteCountForOrg(orgA, "Revoke 1"))
	}
	if noteCountForOrg(orgA, "Revoke 2") != 0 {
		t.Fatalf("revoke-2.md must NOT be indexed after session revocation, got %d notes", noteCountForOrg(orgA, "Revoke 2"))
	}

	// Part D: Mid-run role demotion stops the run before subsequent entries.
	rtA.dfJobMu.Lock()
	rtA.onKnowledgeEntryDone = func(name string) {
		if name == "demote-1.md" {
			exec(`UPDATE public.memberships SET role = 'member' WHERE org_id = $1::uuid AND user_id = $2::uuid`, orgA, userIDs["adminA2"])
		}
	}
	rtA.dfJobMu.Unlock()

	code, upDem := knowledgeUpload(t, client, tsA, adminA2Cookie, map[string]string{
		"demote-1.md": "# Demote 1\nBEFORE-DEMOTE-TOKEN processed while admin",
		"demote-2.md": "# Demote 2\nAFTER-DEMOTE-TOKEN must not be indexed",
	})
	if code != http.StatusOK || upDem.Added != 2 {
		t.Fatalf("upload demote batch: code=%d %+v", code, upDem)
	}
	rtA.dfJobWG.Wait()
	rtA.dfJobMu.Lock()
	rtA.onKnowledgeEntryDone = nil
	rtA.dfJobMu.Unlock()

	if noteCountForOrg(orgA, "Demote 1") != 1 {
		t.Fatalf("expected demote-1.md note before demotion, got %d", noteCountForOrg(orgA, "Demote 1"))
	}
	if noteCountForOrg(orgA, "Demote 2") != 0 {
		t.Fatalf("demote-2.md must NOT be indexed after role demotion, got %d notes", noteCountForOrg(orgA, "Demote 2"))
	}
}
