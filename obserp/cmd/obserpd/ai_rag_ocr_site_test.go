package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/harnessdb"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

const privateOCRMarker = "Papertracer"
const privateOCRBody = "Receipt Papertracer office supplies 42.00 THB"

func configurePrivateOCRModel(t *testing.T, env *daemonEnv) {
	t.Helper()
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "SuraponOCR/typhoon-ocr2-0.8b:latest", "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			writeOpenAIReply(w, readOpenAIChat(r).Stream, privateOCRBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(stub.Close)
	env.AIProvider, env.AIBaseURL = "llamacpp", stub.URL
}

func checkPrivateOCRHits(t *testing.T, raw []byte, want ...string) {
	t.Helper()
	var result ragSearchResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Hits) != len(want) || len(result.Citations) != len(want) {
		t.Errorf("got %d hits, %d citations, want %d", len(result.Hits), len(result.Citations), len(want))
		return
	}
	found := map[string]bool{}
	for i, h := range result.Hits {
		id, err := uuid.Parse(h.ID)
		if err != nil || id.Version() != 4 || h.SourceKind != "ocr" || h.SourceID != h.ID || !h.Grounded || !h.UnverifiedOCR ||
			h.Href != "/ocr?scan="+h.ID || !strings.Contains(h.Content, privateOCRMarker) ||
			h.CitationID != "fts5:ocr:"+h.ID || result.Citations[i].CitationID != h.CitationID || !result.Citations[i].Grounded {
			t.Errorf("wrong OCR evidence: %+v", h)
		}
		found[h.ID] = true
	}
	for _, id := range want {
		if !found[id] {
			t.Errorf("missing scan %s", id)
		}
	}
}

func checkPersonalScans(t *testing.T, server *httptest.Server, who *http.Cookie, query string, limit int, want ...string) {
	t.Helper()
	res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/v2/ai/rag/search", map[string]any{
		"query": query, "limit": limit, "auto_index": false, "personal_scans_only": true,
	}, who)
	raw := readAllClose(t, res)
	var out map[string]json.RawMessage
	var hits []map[string]string
	if res.StatusCode != 200 || json.Unmarshal(raw, &out) != nil || len(out) != 3 ||
		string(out["guardrail_status"]) != `"ok"` || string(out["query"]) != `"`+query+`"` ||
		json.Unmarshal(out["hits"], &hits) != nil || hits == nil || len(hits) != len(want) {
		t.Fatalf("personal lookup returned %d, want %d references: %.250s", res.StatusCode, len(want), raw)
	}
	found := map[string]bool{}
	for _, hit := range hits {
		id := hit["source_id"]
		if len(hit) != 5 || hit["source_kind"] != "ocr" || hit["id"] != id || hit["title"] == "" ||
			hit["href"] != "/ocr?scan="+id || uuid.Validate(id) != nil || id[14] != '4' {
			t.Fatalf("unexpected display fields: %+v", hit)
		}
		found[id] = true
	}
	for _, id := range want {
		if !found[id] {
			t.Errorf("missing exact reference %s", id)
		}
	}
}

func TestRAGPersonalScansOnly(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	owner, _ := rt.memAuth.membership(fixtureUserID)
	rt.memAuth.SetMembership(eMember(owner, "00001", "assistant:access assistant:create", "00001", "00002"))
	const code = "RC-53672"
	scan := func(number string) string {
		t.Helper()
		res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
			"text": "Papertracer\nReceipt No " + number + "\nOffice supplies 42.00 THB",
		}, cookie)
		var row struct{ ID string }
		if json.Unmarshal(readAllClose(t, res), &row) != nil || row.ID == "" {
			t.Fatalf("missing scan %d", res.StatusCode)
		}
		return row.ID
	}
	first := scan(code)
	scan("RC-53673")
	spaced := scan("RC 53672")
	scan("RC-53672-B")
	scan("A-RC-53672")
	missing := scan(code)
	ns := ocrHarnessNamespace(fixtureOrgID, fixtureUserID)
	if err := rt.harnessDB.DeleteMemory(t.Context(), ns, "ocr:"+missing); err != nil {
		t.Fatal(err)
	}
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_memories"] = append(rt.memERP.tables["agent_memories"], erpwire.Row{
		"id": uuid.NewString(), "org_id": fixtureOrgID, "user_id": fixtureUserID, "kind": "note", "content": "Papertracer " + code,
	})
	rt.memERP.mu.Unlock()
	checkPersonalScans(t, ts, cookie, strings.ToLower(code), 8, first)
	checkPersonalScans(t, ts, cookie, privateOCRMarker, 1, first)
	checkPersonalScans(t, ts, cookie, "", 8)
	if recs, err := rt.harnessDB.SearchFTS(t.Context(), ns, code, 10); err != nil || len(recs) != 4 {
		t.Fatalf("a missing scan was reindexed: %d rows, %v", len(recs), err)
	}
	if recs, err := rt.harnessDB.SearchFTS(t.Context(), memoryHarnessNamespace(fixtureOrgID, fixtureUserID), privateOCRMarker, 10); err != nil || len(recs) != 0 {
		t.Fatalf("lookup mirrored personal memory: %d rows, %v", len(recs), err)
	}
	// Scan every spelling through the real OCR route before searching, so
	// punctuation and Thai digits cannot be silently folded to a different ID.
	spellings := []string{"RC/53672", "RC.53672", "RC_53672", "RC-๕๓๖๗๒", "RC/12-A.3_4", "RC/๑๒-A.๓_๔", "RC/๑๒-A.๓_4"}
	byCode := map[string]string{code: first}
	for _, number := range spellings {
		byCode[number] = scan(number)
	}
	for number, id := range byCode {
		checkPersonalScans(t, ts, cookie, number, 8, id)
	}
	checkPersonalScans(t, ts, cookie, "53672", 8, spaced)
	for _, absent := range []string{"RC-๑๒", "๕๓๖๗๒", "RC/๑๒-A.๓", "RC/12-A.3", "RC/12-A.3_๔"} {
		checkPersonalScans(t, ts, cookie, absent, 8)
	}
	res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/ai/rag/search", map[string]any{
		"query": privateOCRMarker + " HN 651187", "personal_scans_only": true,
	}, cookie)
	var blocked ragSearchResult
	if json.Unmarshal(readAllClose(t, res), &blocked) != nil || res.StatusCode != 200 || blocked.GuardrailStatus == "" ||
		blocked.GuardrailStatus == "ok" || len(blocked.Hits) != 0 {
		t.Fatal("sensitive lookup was not refused")
	}
	rt.memAuth.SetMembership(eMember(owner, "00001", "assistant:access assistant:create", "00002"))
	checkPersonalScans(t, ts, cookie, code, 8)
}

func TestRAGPersonalScans523(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	owner, _ := rt.memAuth.membership(fixtureUserID)
	ns := ocrHarnessNamespace(fixtureOrgID, fixtureUserID)
	const vendor, code = "Orchid Office", "RC/๑๒-A.๓_๔"
	const raw = vendor + "\nเลขที่ " + code + "\nรวม 17.00 บาท\n"
	// 523 wrote the raw transcription and vendor to FTS on save. The source
	// acquired a NULL site on upgrade, without reindexing the private record.
	store := func(site any, title, text string, card bool) string {
		t.Helper()
		id := uuid.NewString()
		result := map[string]any{"raw_text": text, "fields": map[string]any{"vendor": title, "documentNumber": code}}
		if card {
			result[chatOCRKey] = map[string]any{}
		}
		rt.memERP.mu.Lock()
		rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"], erpwire.Row{
			"id": id, "org_id": fixtureOrgID, "user_id": fixtureUserID, "site_code": site, "result": result,
		})
		rt.memERP.mu.Unlock()
		if err := rt.harnessDB.SaveMemory(t.Context(), harnessdb.MemoryRecord{
			ID: "ocr:" + id, OrgID: ns, Title: vendor, Body: raw,
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	legacy := store(nil, vendor, raw, false)
	store(nil, vendor, strings.TrimSpace(raw), false) // changed bytes despite identical search words
	store(nil, "Different shop", raw, false)
	store(nil, vendor, raw, true)
	store("", vendor, raw, false)      // a new unselected row cannot use the 523 format
	store("00001", vendor, raw, false) // nor can a selected site
	checkPersonalScans(t, ts, cookie, code, 8, legacy)
	checkPersonalScans(t, ts, cookie, vendor, 8, legacy)
	checkPersonalScans(t, ts, cookie, "RC/12-A.3_4", 8)
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	hits := rt.visibleRAGFTSHits(t.Context(), actor, []string{code})
	if len(hits) != 1 || hits[0].ID != legacy || hits[0].Content != strings.TrimSpace(raw) {
		t.Fatalf("expected only the verified 523 transcript: %+v", hits)
	}
	rt.memAuth.SetMembership(eMember(owner, "00001", "assistant:access", "00001", "00002"))
	checkPersonalScans(t, ts, cookie, code, 8)
	rt.memAuth.SetMembership(eMember(owner, "", "work:access", "00001", "00002"))
	checkPersonalScans(t, ts, cookie, code, 8)
	rows, err := rt.harnessDB.SearchFTS(t.Context(), ns, code, 10)
	if err != nil || len(rows) != 6 {
		t.Fatalf("lookup changed the legacy index: %d, %v", len(rows), err)
	}
	for _, row := range rows {
		if row.Title != vendor || row.Body != raw {
			t.Fatal("legacy lookup rewrote FTS")
		}
	}
}

func TestRAGLegacyOCRGrant(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	owner, _ := rt.memAuth.membership(fixtureUserID)
	for _, site := range []any{nil, ""} {
		id := uuid.NewString()
		history := "/api/v2/ai/ocr/history?id=" + id
		rt.memERP.mu.Lock()
		rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"], erpwire.Row{
			"id": id, "org_id": fixtureOrgID, "user_id": fixtureUserID, "site_code": site,
			"result": map[string]any{"raw_text": privateOCRMarker},
		})
		rt.memERP.mu.Unlock()
		if err := rt.harnessDB.SaveMemory(t.Context(), harnessdb.MemoryRecord{
			ID: "ocr:" + id, OrgID: ocrHarnessNamespace(fixtureOrgID, fixtureUserID), Body: privateOCRMarker, Title: "OCR",
		}); err != nil {
			t.Fatal(err)
		}
		check := func(perms string, visible bool, deleteStatus int) {
			t.Helper()
			rt.memAuth.SetMembership(eMember(owner, "", perms, "00001", "00002"))
			res := doSameOriginReq(t, ts.Client(), "GET", ts.URL, history, nil, cookie)
			if got := strings.Contains(string(readAllClose(t, res)), id); got != visible {
				t.Errorf("site=%#v permissions=%s visible=%t", site, perms, got)
			}
			if visible {
				checkPersonalScans(t, ts, cookie, privateOCRMarker, 8, id)
			} else {
				checkPersonalScans(t, ts, cookie, privateOCRMarker, 8)
			}
			res = doSameOriginReq(t, ts.Client(), "DELETE", ts.URL, history, nil, cookie)
			readAllClose(t, res)
			if res.StatusCode != deleteStatus {
				t.Errorf("site=%#v permissions=%s delete=%d, want %d", site, perms, res.StatusCode, deleteStatus)
			}
		}
		check("work:access", false, 404)
		check("assistant:access", true, 404)
		check("assistant:access assistant:delete", true, 200)
	}
}

func TestRAGPrivateOCRSite(t *testing.T) {
	const body, marker = privateOCRBody, privateOCRMarker
	env := testEnv()
	configurePrivateOCRModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := ts.Client()
	cookie := loginFixtureDaemon(t, ts, client)
	owner, _ := rt.memAuth.membership(fixtureUserID)
	const perms = "assistant:access assistant:create"
	north := eMember(owner, "", perms, "00001") // sole grant, no user selection
	rt.memAuth.SetMembership(north)
	request := func(who *http.Cookie, method, path string, payload any, want int) []byte {
		t.Helper()
		res := doSameOriginReq(t, client, method, ts.URL, path, payload, who)
		data := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d, want %d: %.200s", method, path, res.StatusCode, want, data)
		}
		return data
	}
	const history = "/api/v2/ai/ocr/history?id="
	request(cookie, "POST", "/api/v2/ai/ocr/scan", map[string]any{"text": body, "site_code": "00002"}, 400)
	scan := func(input map[string]any) string {
		t.Helper()
		raw := request(cookie, "POST", "/api/v2/ai/ocr/scan", input, 200)
		var result struct{ ID string }
		if json.Unmarshal(raw, &result) != nil || uuid.Validate(result.ID) != nil || !strings.Contains(string(raw), marker) {
			t.Fatalf("scan not saved: %.200s", raw)
		}
		return result.ID
	}
	typed := scan(map[string]any{"text": body, "filename": "typed.pdf"})
	photo := scan(map[string]any{"image_base64": makeValidPNGDataURL(32, 32), "filename": "photo.png", "mode": "general"})
	lookup := func(who *http.Cookie, auto bool, want ...string) {
		t.Helper()
		raw := request(who, "POST", "/api/v2/ai/rag/search", map[string]any{"query": marker, "auto_index": auto}, 200)
		checkPrivateOCRHits(t, raw, want...)
	}
	lookup(cookie, false, typed, photo)
	lookup(cookie, true, typed, photo)
	if !strings.Contains(string(request(cookie, "GET", history+typed, nil, 200)), marker) {
		t.Fatal("own citation does not open")
	}
	// An owner-private ACL can still restrict the source to a different
	// branch. Changing the ACL must take effect without rebuilding FTS.
	for _, tc := range []struct {
		acl     erpwire.Row
		visible bool
	}{
		{erpwire.Row{"visibility": "owner_private", "owner_user_id": fixtureUserID, "site_codes": []string{"00002"}}, false},
		{erpwire.Row{"visibility": "owner_private", "owner_user_id": fixtureAccountantID, "site_codes": []string{"00001"}}, false},
		{erpwire.Row{"visibility": "owner_private", "owner_user_id": fixtureUserID, "site_codes": []any{"00001"}}, true},
		{erpwire.Row{"visibility": "org_public", "site_codes": []string{"00002"}}, false},
		{erpwire.Row{"visibility": "org_public", "site_codes": []string{"00001"}}, true},
		{erpwire.Row{"visibility": "org_public", "site_codes": "00001"}, false},
		{erpwire.Row{"visibility": "module_scoped", "allowed_modules": []string{"payroll"}}, false},
		{erpwire.Row{"visibility": "department_scoped", "department_codes": []string{"Other"}}, false},
		{erpwire.Row{"visibility": "unknown"}, false},
	} {
		tc.acl["org_id"], tc.acl["source_kind"], tc.acl["source_id"] = fixtureOrgID, "ocr", typed
		rt.memERP.mu.Lock()
		rt.memERP.tables["knowledge_document_acls"] = []erpwire.Row{tc.acl}
		rt.memERP.mu.Unlock()
		if got := strings.Contains(string(request(cookie, "GET", history+typed, nil, 200)), marker); got != tc.visible {
			t.Errorf("ACL %+v opened history=%t", tc.acl, got)
		}
		if tc.visible {
			checkPersonalScans(t, ts, cookie, marker, 8, typed, photo)
		} else {
			checkPersonalScans(t, ts, cookie, marker, 8, photo)
		}
	}
	rt.memERP.mu.Lock()
	rt.memERP.tables["knowledge_document_acls"] = nil
	rt.memERP.mu.Unlock()
	request(cookie, "DELETE", history+typed, nil, 404)
	// A private scan is never a shared ERP OCR chunk, even with auto indexing.
	rt.memERP.mu.RLock()
	for _, row := range rt.memERP.tables["knowledge_chunks"] {
		if row["source_id"] == typed || row["source_id"] == photo {
			t.Error("private scan became a knowledge chunk")
		}
	}
	rt.memERP.mu.RUnlock()
	for _, who := range []*http.Cookie{rewindTestUser(t, rt, ts, client, fixtureOrgID), rewindTestUser(t, rt, ts, client, "")} {
		lookup(who, true)
		if strings.Contains(string(request(who, "GET", history+typed, nil, 200)), marker) {
			t.Error("other account opened citation")
		}
	}
	rt.memAuth.SetMembership(eMember(owner, "00001", perms, "00001", "00002"))
	lookup(cookie, false, typed, photo)
	for _, mem := range []erpwire.Membership{
		eMember(owner, "00001", perms, "00002"), // stale choice, sole remaining grant is South
		eMember(owner, "00002", perms, "00001", "00002"),
		eMember(owner, "", perms, "00001", "00002"),
	} {
		rt.memAuth.SetMembership(mem)
		lookup(cookie, true)
		if strings.Contains(string(request(cookie, "GET", history+typed, nil, 200)), marker) {
			t.Errorf("saved site %q grants %v opened north citation", mem.OperatingSite, mem.RoleGrants[0].SiteCodes)
		}
	}
	rt.memAuth.SetMembership(eMember(owner, "00002", perms+" assistant:delete", "00001", "00002"))
	request(cookie, "DELETE", history+typed, nil, 404)
	rt.memAuth.SetMembership(eMember(owner, "00001", perms+" assistant:delete", "00001", "00002"))
	request(cookie, "DELETE", history+typed, nil, 200)
	// A stale FTS row must never resurrect the deleted scan.
	if err := rt.harnessDB.SaveMemory(t.Context(), harnessdb.MemoryRecord{
		ID: "ocr:" + typed, OrgID: ocrHarnessNamespace(fixtureOrgID, fixtureUserID), Body: body,
	}); err != nil {
		t.Fatal(err)
	}
	lookup(cookie, false, photo)

	// A pre-upgrade shared mirror cannot revive the deleted scan. A note
	// returned alongside the surviving photo must not clear its review flag.
	note := uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["notes"] = append(rt.memERP.tables["notes"], erpwire.Row{
		"id": note, "org_id": fixtureOrgID, "title": marker, "tags": "policy",
	})
	rt.memERP.tables["knowledge_chunks"] = append(rt.memERP.tables["knowledge_chunks"], erpwire.Row{
		"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "ocr", "source_id": typed, "ordinal": 0, "content": body,
	})
	rt.memERP.mu.Unlock()
	_, historic := prependContextualHeader("ocr · "+typed, chunkLabel(0, body), body)
	if err := rt.harnessDB.SaveMemory(t.Context(), harnessdb.MemoryRecord{
		ID: "ocr:" + typed + ":0", OrgID: "rag:" + fixtureOrgID, Body: historic,
	}); err != nil {
		t.Fatal(err)
	}
	rt.memAuth.SetMembership(eMember(owner, "00001", perms+" notes:access", "00001", "00002"))
	raw := request(cookie, "POST", "/api/v2/ai/rag/search", map[string]any{"query": marker, "auto_index": true}, 200)
	var mixed ragSearchResult
	if err := json.Unmarshal(raw, &mixed); err != nil {
		t.Fatal(err)
	}
	var gotNote, gotPhoto bool
	for _, h := range mixed.Hits {
		gotNote = gotNote || h.SourceID == note && !h.UnverifiedOCR
		gotPhoto = gotPhoto || h.SourceID == photo && h.UnverifiedOCR
	}
	if len(mixed.Hits) != 2 || !gotNote || !gotPhoto {
		t.Errorf("expected a note and one unverified photo, got %+v", mixed.Hits)
	}
}

func TestRAGPrivateOCRLiveScope(t *testing.T) {
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	const marker = "Ledgermarker"
	ctx := t.Context()
	ns := ocrHarnessNamespace(fixtureOrgID, fixtureUserID)
	grant := erpwire.RoleGrant{RoleKey: "clinic_staff", Permissions: []string{"assistant:access"}, SiteCodes: []string{"00001"}}
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Member, grant)
	store := func(site any, result map[string]any) string {
		t.Helper()
		id := uuid.NewString()
		rt.memERP.mu.Lock()
		rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"], erpwire.Row{
			"id": id, "org_id": fixtureOrgID, "user_id": fixtureUserID, "site_code": site, "result": result,
		})
		rt.memERP.mu.Unlock()
		if err := rt.harnessDB.SaveMemory(ctx, harnessdb.MemoryRecord{ID: "ocr:" + id, OrgID: ns, Body: marker}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	plain := map[string]any{"raw_text": marker}
	legacy := store(nil, plain)
	store("", plain)
	store("00001", map[string]any{"raw_text": marker, chatOCRKey: map[string]any{}})
	store("00001", map[string]any{"raw_text": marker, "filename": "Patient HN 651187"})
	store("00001", map[string]any{"raw_text": "New contents"})
	for range 33 {
		store("00002", plain)
	}
	current := store("00001", plain)
	pick := ragSearchRequest{Query: marker}
	if got, err := (&daemonRuntime{erpStore: rt.erpStore}).searchPersonalScans(ctx, actor, pick); err != nil || len(got.Hits) != 0 {
		t.Fatal("missing FTS must not use another retrieval source")
	}
	if got, err := rt.searchPersonalScans(ctx, actor, pick); err != nil || len(got.Hits) != 1 || got.Hits[0].ID != current {
		t.Fatalf("expected just the current receipt after hidden candidates: %v, %v", got, err)
	}
	hits := rt.visibleRAGFTSHits(ctx, actor, []string{marker})
	if len(hits) != 1 || hits[0].SourceID != current {
		t.Errorf("expected one fresh north scan after invisible page, got %+v", hits)
	}
	grant.Permissions = []string{"work:access"}
	revoked := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Member, grant)
	if hits := rt.visibleRAGFTSHits(ctx, revoked, []string{marker}); len(hits) > 0 {
		t.Errorf("assistant grant lost but still found %d hits", len(hits))
	}
	unselected := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	hits = rt.visibleRAGFTSHits(ctx, unselected, []string{marker})
	if len(hits) != 2 || hits[0].SourceID != legacy {
		t.Errorf("expected old and unselected scans only, got %d", len(hits))
	}
}

func TestLibraryGraphExcludesPrivateOCR(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), DataFactoryDir: dfTempDir(t)})
	owner := loginFixtureDaemon(t, ts, ts.Client())
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	personal, card := uuid.NewString(), (chatOCRBinding{AttachmentID: uuid.NewString()}).id(actor)
	note, doc := uuid.NewString(), uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = []erpwire.Row{
		{"id": personal, "org_id": fixtureOrgID, "user_id": fixtureUserID, "site_code": "", "result": map[string]any{"raw_text": "Invoice"}},
		{"id": card, "org_id": fixtureOrgID, "user_id": fixtureUserID, "site_code": "", "result": map[string]any{chatOCRKey: map[string]any{}}},
	}
	rt.memERP.tables["knowledge_notes"] = []erpwire.Row{{"org_id": fixtureOrgID, "id": note, "title": "Guide", "visibility": "workspace"}}
	rt.memERP.mu.Unlock()
	graph := func() string {
		t.Helper()
		res := doSameOriginReq(t, ts.Client(), "GET", ts.URL, "/api/v2/library/graph", nil, owner)
		raw := string(readAllClose(t, res))
		if res.StatusCode != 200 || !strings.Contains(raw, note) {
			t.Fatal("expected a visible guide in the graph")
		}
		return raw
	}
	link := func(id string, want int) {
		t.Helper()
		res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/library/links", map[string]string{
			"src_kind": "knowledge_note", "src_id": note, "dst_kind": "ocr_document", "dst_id": id,
		}, owner)
		readAllClose(t, res)
		if res.StatusCode != want {
			t.Errorf("link returned %d, want %d", res.StatusCode, want)
		}
	}
	if raw := graph(); strings.Contains(raw, personal) || strings.Contains(raw, card) {
		t.Error("private assistant scans appeared as accounting documents")
	}
	link(personal, 404)
	link(card, 404)
	rt.memERP.mu.Lock()
	rt.memERP.tables["ocr_documents"] = []erpwire.Row{{"org_id": fixtureOrgID, "id": doc, "record_type": "expense_claim"}}
	rt.memERP.mu.Unlock()
	link(doc, 201)
	if !strings.Contains(graph(), doc) {
		t.Fatal("permitted accounting document is missing")
	}
}

// The hospital staff demo grants clinic_staff and ward_nurse at the same site.
// Exercise the real RLS-bound source read with the encrypted FTS mirror enabled.
func TestOCRSelectedSiteNative(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
create function pg_temp.ocr_id(n int) returns uuid language sql immutable as $$
  select ('05240000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values(pg_temp.ocr_id(10),'Private OCR','private-ocr');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.ocr_id(n),'ocr'||n||'@synthetic.invalid',now() from generate_series(1,3) n;
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ocr_id(10),pg_temp.ocr_id(1),'owner'),(pg_temp.ocr_id(10),pg_temp.ocr_id(2),'admin'),
  (pg_temp.ocr_id(10),pg_temp.ocr_id(3),'member');
delete from public.user_roles where user_id=pg_temp.ocr_id(3);
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.ocr_id(10),pg_temp.ocr_id(3),'clinic_staff'),(pg_temp.ocr_id(10),pg_temp.ocr_id(3),'ward_nurse');
insert into public.org_sites(org_id,site_code,name) values
  (pg_temp.ocr_id(10),'00001','North'),(pg_temp.ocr_id(10),'00002','South');
insert into public.hospital_department_catalog values(pg_temp.ocr_id(10),'IPD','Ward');
select set_config('request.jwt.claim.sub',pg_temp.ocr_id(1)::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes)
  select org_id,user_id,role_key,'{00001}','{IPD}' from public.user_roles where user_id=pg_temp.ocr_id(3);
select set_config('request.jwt.claim.sub',pg_temp.ocr_id(2)::text,true);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where user_id=pg_temp.ocr_id(3);`)
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec("update auth.users set encrypted_password=$1 where email in ('ocr1@synthetic.invalid','ocr3@synthetic.invalid')", hash)
	configurePrivateOCRModel(t, tdb.env)
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(25)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	rt.photoReviewer = fixturePhotoReview
	server := httptest.NewServer(rt.server)
	defer server.Close()
	staff := loginUserForFrontier(t, server.Client(), server.URL, "ocr3@synthetic.invalid", password)
	owner := loginUserForFrontier(t, server.Client(), server.URL, "ocr1@synthetic.invalid", password)
	call := func(who *http.Cookie, method, path string, payload any, want int) []byte {
		t.Helper()
		res := doSameOriginReq(t, server.Client(), method, server.URL, path, payload, who)
		raw := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d, want %d: %.250s", method, path, res.StatusCode, want, raw)
		}
		return raw
	}
	scan := func(who *http.Cookie, payload any) string {
		t.Helper()
		raw := call(who, "POST", "/api/v2/ai/ocr/scan", payload, 200)
		var out struct{ ID string }
		if json.Unmarshal(raw, &out) != nil || out.ID == "" {
			t.Fatalf("scan not stored: %.250s", raw)
		}
		return out.ID
	}
	choose := func(site string) {
		t.Helper()
		call(owner, "PUT", "/api/v2/workspace/branches/current", map[string]string{"site_code": site}, 200)
	}
	const legacyNumber = "RX/5-๓.7_๔"
	const legacyBody = "Indigo Supplies\nReceipt No " + legacyNumber
	legacyID := uuid.NewString()
	exec(`insert into public.agent_ocr_results(id,org_id,user_id,result,site_code)
		values($1,'05240000-0000-4000-8000-000000000010','05240000-0000-4000-8000-000000000001',
		jsonb_build_object('raw_text',$2::text,'fields',jsonb_build_object('vendor','Indigo Supplies','documentNumber',$3::text)),null)`,
		legacyID, legacyBody, legacyNumber)
	if err := rt.harnessDB.SaveMemory(ctx, harnessdb.MemoryRecord{
		ID: "ocr:" + legacyID, OrgID: ocrHarnessNamespace("05240000-0000-4000-8000-000000000010", "05240000-0000-4000-8000-000000000001"),
		Title: "Indigo Supplies", Body: legacyBody,
	}); err != nil {
		t.Fatal(err)
	}
	checkPersonalScans(t, server, owner, legacyNumber, 8, legacyID)
	checkPersonalScans(t, server, staff, legacyNumber, 8)
	staffLegacy := uuid.NewString()
	exec(`insert into public.agent_ocr_results(id,org_id,user_id,result,site_code)
		values($1,'05240000-0000-4000-8000-000000000010','05240000-0000-4000-8000-000000000003',
		'{"raw_text":"Prior office purchase"}',null)`, staffLegacy)
	legacyHistory := "/api/v2/ai/ocr/history?id=" + staffLegacy
	if !strings.Contains(string(call(staff, "GET", legacyHistory, nil, 200)), staffLegacy) {
		t.Fatal("the old scan was unavailable before revocation")
	}
	call(staff, "DELETE", legacyHistory, nil, 404)
	find := func(who *http.Cookie, want ...string) {
		t.Helper()
		checkPersonalScans(t, server, who, privateOCRMarker, 8, want...)
		raw := call(who, "POST", "/api/v2/ai/rag/search", map[string]any{"query": privateOCRMarker, "auto_index": false}, 200)
		checkPrivateOCRHits(t, raw, want...)
	}
	text := map[string]string{"text": privateOCRBody, "filename": "office.pdf"}
	typed := scan(staff, text)
	photo := scan(staff, map[string]string{"image_base64": makeValidPNGDataURL(32, 32), "mode": "general"})
	find(staff, typed, photo)
	photoHistory := "/api/v2/ai/ocr/history?id=" + photo
	if raw := string(call(staff, "GET", photoHistory, nil, 200)); !strings.Contains(raw, photo) || !strings.Contains(raw, privateOCRMarker) || strings.Contains(raw, typed) {
		t.Fatal("the citation must open the requested photo alone")
	}
	call(staff, "DELETE", photoHistory, nil, 404)
	choose("00001")
	checkPersonalScans(t, server, owner, legacyNumber, 8)
	find(owner)
	if strings.Contains(string(call(owner, "GET", photoHistory, nil, 200)), privateOCRMarker) {
		t.Fatal("the owner opened another user's citation at the same site")
	}
	own := scan(owner, text)
	// A card may be opened only in its own conversation and site. Its
	// matching words must never get a second, general-purpose citation.
	const conversations = "/api/v2/ai/conversations"
	var thread struct{ Item struct{ ID string } }
	if err := json.Unmarshal(call(owner, "POST", conversations, map[string]string{"title": "Private receipt"}, 201), &thread); err != nil || thread.Item.ID == "" {
		t.Fatal("missing conversation")
	}
	att := uploadStoredFile(t, server.Client(), server.URL, owner, "chat", "order.pdf", makeTextPDFBytes(t, []string{privateOCRBody}), 201)
	card := map[string]any{"conversation_id": thread.Item.ID, "attachment_id": att["id"]}
	bound := scan(owner, card)
	if id, err := uuid.Parse(bound); err != nil || id.Version() != 8 {
		t.Fatal("expected a bound scan")
	}
	// An intentionally different picture reaches its own check only if the
	// current user can still open this card. This never files a real claim.
	checkReceipt := func(visible bool) {
		t.Helper()
		const path = "/api/v2/finance/expenses"
		payload := map[string]any{"category": "Office", "reviewed_receipt": map[string]any{
			"scan_id": bound, "spent_on": "2026-12-04", "total_satang": 4200, "picture": makeValidPNGDataURL(16, 16),
		}}
		if visible {
			if !strings.Contains(string(call(owner, "POST", path, payload, 422)), "picture_not_scanned") {
				t.Fatal("authorized receipt did not reach picture validation")
			}
			return
		}
		call(owner, "POST", path, payload, 404)
	}
	checkReceipt(true)
	// A previously staged proposal must lose access at the same time as
	// the receipt, even though the proposal itself still belongs to the user.
	pending := erpActionProposal{
		ID: "apr-" + uuid.NewString(), ActionType: "create_expense_claim", Status: "PENDING_APPROVAL",
		OrgID: "05240000-0000-4000-8000-000000000010", ProposedByUserID: "05240000-0000-4000-8000-000000000001",
		TaintSources: []string{"ocr:" + bound},
		Rationale:    privateOCRMarker,
		Payload:      map[string]any{"category": "Office", "date": "2026-12-04", "amount_satang": float64(4200)},
	}
	if err := frontierStateFor(rt).stageApproval(pending); err != nil {
		t.Fatal(err)
	}
	checkApproval := func(visible bool) {
		t.Helper()
		raw := string(call(owner, "GET", "/api/v2/ai/approvals", nil, 200))
		if !strings.Contains(raw, pending.ID) {
			t.Fatal("lost maker proposal")
		}
		for _, value := range []string{privateOCRMarker, "ocr:" + bound, `"amount_satang":4200`, `"date":"2026-12-04"`} {
			if strings.Contains(raw, value) != visible {
				t.Errorf("wrong proposal visibility for selected site, want visible=%v", visible)
				break
			}
		}
	}
	checkApproval(true)
	checkDecision := func(decision string, status int) {
		t.Helper()
		raw := call(owner, "POST", "/api/v2/ai/approvals/decide", map[string]string{"id": pending.ID, "decision": decision}, status)
		if decision == "reject" && (!strings.Contains(string(raw), pending.ID) || strings.Contains(string(raw), privateOCRMarker) || strings.Contains(string(raw), bound) || strings.Contains(string(raw), `"amount_satang"`)) {
			t.Error("reject revealed source from unavailable room")
		}
		if status == 404 && (!strings.Contains(string(raw), "ocr_context_unavailable") || strings.Contains(string(raw), privateOCRMarker)) {
			t.Fatal("unexpected receipt refusal")
		}
	}
	card["reuse_only"], card["ocr_context_id"] = true, bound
	turn := map[string]any{"conversation_id": thread.Item.ID, "attachment_ids": []any{att["id"]}, "ocr_context_id": bound,
		"message": "Summarize this receipt", "use_rag": false, "use_tools": false}
	call(owner, "POST", "/api/v2/ai/chat", turn, 200)
	if !strings.Contains(string(call(owner, "GET", conversations+"?id="+thread.Item.ID, nil, 200)), bound) {
		t.Fatal("missing card in the original thread")
	}
	if raw := call(owner, "POST", conversations+"/fork", map[string]string{"source": "erp", "conversation_id": thread.Item.ID}, 422); !strings.Contains(string(raw), "attachment_bound_to_original_conversation") {
		t.Fatal("a conversation-specific OCR card cannot move with its unbound upload")
	}
	find(owner, own)
	call(owner, "GET", stringValue(att["preview_url"]), nil, 200)
	choose("00002")
	checkReceipt(false)
	checkApproval(false)
	checkDecision("approve", 404)
	for _, key := range []string{"preview_url", "download_url"} {
		call(owner, "GET", stringValue(att[key]), nil, 404)
	}
	for _, path := range []string{conversations, conversations + "/" + thread.Item.ID} {
		raw := string(call(owner, "GET", path, nil, 200))
		if strings.Contains(raw, stringValue(att["id"])) || strings.Contains(raw, "order.pdf") {
			t.Fatal("unavailable file in history")
		}
	}
	call(owner, "POST", "/api/v2/ai/chat", map[string]any{"message": "Summarize", "attachment_ids": []any{att["id"]}}, 404)
	call(owner, "POST", "/api/v2/ai/kb/ask", map[string]any{"question": "Summarize", "attachment_ids": []any{att["id"]}}, 404)
	find(owner)
	call(owner, "POST", "/api/v2/ai/ocr/scan", card, 404)
	call(owner, "POST", "/api/v2/ai/chat", turn, 404)
	history := "/api/v2/ai/ocr/history?id=" + own
	if strings.Contains(string(call(owner, "GET", history, nil, 200)), privateOCRMarker) {
		t.Fatal("wrong branch opened the citation")
	}
	call(owner, "DELETE", history, nil, 404)
	choose("00001")
	call(owner, "GET", stringValue(att["download_url"]), nil, 200)
	if scan(owner, card) != bound {
		t.Fatal("lost original chat binding")
	}
	checkReceipt(true)
	checkApproval(true)
	call(owner, "DELETE", conversations+"?id="+thread.Item.ID, nil, 200)
	checkReceipt(false)
	checkApproval(false)
	checkDecision("approve", 404)
	checkDecision("reject", 200)
	call(owner, "DELETE", history, nil, 200)
	find(owner)
	find(staff, typed, photo)
	exec(`select set_config('request.jwt.claim.sub','05240000-0000-4000-8000-000000000001',true);
update public.staff_role_bindings set active=false,approved_by=null,requested_by=auth.uid()
  where user_id='05240000-0000-4000-8000-000000000003' and role_key='clinic_staff'`)
	find(staff)
	if strings.Contains(string(call(staff, "GET", photoHistory, nil, 200)), privateOCRMarker) {
		t.Fatal("the citation still opened after the grant was removed")
	}
	if strings.Contains(string(call(staff, "GET", legacyHistory, nil, 200)), staffLegacy) {
		t.Error("old history still visible after binding deactivation")
	}
	exec(`delete from public.user_roles where user_id='05240000-0000-4000-8000-000000000003' and role_key='clinic_staff'`)
	if strings.Contains(string(call(staff, "GET", legacyHistory, nil, 200)), staffLegacy) {
		t.Error("old history still visible after assistant role removal")
	}
	call(staff, "DELETE", legacyHistory, nil, 404)
}
