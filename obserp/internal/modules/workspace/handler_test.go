package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type stubReadStore struct {
	lastSelect erpwire.Select
	lastRPC    string
	rows       map[string][]erpwire.Row
	rpcResult  json.RawMessage
}

func (s *stubReadStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&stubReadTx{store: s})
}

type stubReadTx struct{ store *stubReadStore }

func (tx *stubReadTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	tx.store.lastSelect = q
	rows := tx.store.rows[q.Table]
	total := int64(len(rows))
	return erpwire.Selection{Rows: rows, Total: &total}, nil
}

func (tx *stubReadTx) ReadRPC(_ context.Context, name string, _ erpwire.Row) (json.RawMessage, error) {
	tx.store.lastRPC = name
	if len(tx.store.rpcResult) > 0 {
		return tx.store.rpcResult, nil
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func testActor(t *testing.T, now time.Time) erpwire.Actor {
	t.Helper()
	a, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID:      "11111111-1111-4111-8111-111111111111",
			OrgID:       "22222222-2222-4222-8222-222222222222",
			OrgName:     "Cream Ledger Co.",
			Role:        erpwire.Owner,
			Permissions: []string{"chat:access"},
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestWorkspaceRoutesAndOrgScoping(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	actor := testActor(t, now)
	store := &stubReadStore{
		rows: map[string][]erpwire.Row{
			"chat_messages": {{"id": "c1", "org_id": actor.OrgID(), "channel": "general", "body": "hello"}},
			"notes":         {{"id": "n1", "org_id": actor.OrgID(), "title": "Q4 Close"}},
			"drive_files":   {{"id": "d1", "org_id": actor.OrgID(), "name": "ledger.pdf"}},
			"meetings":      {{"id": "m1", "org_id": actor.OrgID(), "title": "Standup"}},
			"learn_modules": {{"id": "l1", "org_id": actor.OrgID(), "title": "PDPA 101"}},
			"network_peers": {{"id": "p1", "org_id": actor.OrgID(), "label": "bangkok-edge"}},
		},
	}

	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actor, nil
	}, func() time.Time { return now })

	for _, path := range []string{
		"/api/v2/workspace/summary",
		"/api/v2/workspace/chat",
		"/api/v2/workspace/notes",
		"/api/v2/workspace/drive",
		"/api/v2/workspace/meetings",
		"/api/v2/workspace/learn",
		"/api/v2/workspace/network",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s code=%d body=%s", path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), actor.OrgID()) {
			t.Fatalf("GET %s omitted actor org_id: %s", path, rec.Body.String())
		}
		if len(store.lastSelect.Where) == 0 || store.lastSelect.Where[0].Column != "org_id" || store.lastSelect.Where[0].Value != actor.OrgID() {
			t.Fatalf("GET %s did not scope select by org_id: %+v", path, store.lastSelect.Where)
		}
	}

	for path, wantRPC := range map[string]string{
		"/api/v2/workspace/acl":           "workspace_acl",
		"/api/v2/workspace/assistant":     "assistant_workspace_profiles",
		"/api/v2/workspace/company-world": "company_arcade_snapshot",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || store.lastRPC != wantRPC {
			t.Fatalf("GET %s code=%d gotRPC=%q want=%q", path, rec.Code, store.lastRPC, wantRPC)
		}
	}

	// Reject unauthenticated requests cleanly.
	unauth := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
	}, func() time.Time { return now })
	rec := httptest.NewRecorder()
	unauth.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/chat", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec.Code)
	}

	// ReadStore-only handler fails closed on POST writes.
	roPost := httptest.NewRecorder()
	h.ServeHTTP(roPost, httptest.NewRequest(http.MethodPost, "/api/v2/workspace/notes", bytes.NewBufferString(`{"title":"ReadOnly","tags":"ops"}`)))
	if roPost.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on ReadStore-only POST, got %d", roPost.Code)
	}
}

type stubWorkspaceStore struct {
	mu         sync.RWMutex
	nextID     int
	writeCalls atomic.Int64
	rows       map[string][]erpwire.Row
}

func (s *stubWorkspaceStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&stubWorkspaceTx{store: s})
}

func (s *stubWorkspaceStore) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	s.writeCalls.Add(1)
	return fn(&stubWorkspaceTx{store: s})
}

type stubWorkspaceTx struct{ store *stubWorkspaceStore }

func (tx *stubWorkspaceTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	src := tx.store.rows[q.Table]
	filtered := make([]erpwire.Row, 0, len(src))
	for _, row := range src {
		ok := true
		for _, p := range q.Where {
			if p.Op == erpwire.Equal && fmt.Sprint(row[p.Column]) != fmt.Sprint(p.Value) {
				ok = false
				break
			}
			if p.Op == erpwire.ILike {
				needle := strings.ToLower(strings.Trim(fmt.Sprint(p.Value), "%"))
				if needle != "" && !strings.Contains(strings.ToLower(fmt.Sprint(row[p.Column])), needle) {
					ok = false
					break
				}
			}
		}
		if ok {
			filtered = append(filtered, row)
		}
	}
	total := int64(len(filtered))
	return erpwire.Selection{Rows: filtered, Total: &total}, nil
}

func (tx *stubWorkspaceTx) ReadRPC(_ context.Context, _ string, _ erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}

func (tx *stubWorkspaceTx) Command(_ context.Context, _ string, _ erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *stubWorkspaceTx) Insert(_ context.Context, ins erpwire.Insert) ([]erpwire.Row, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	if tx.store.rows == nil {
		tx.store.rows = make(map[string][]erpwire.Row)
	}
	out := make([]erpwire.Row, 0, len(ins.Rows))
	for _, src := range ins.Rows {
		tx.store.nextID++
		row := make(erpwire.Row, len(src)+1)
		for k, v := range src {
			row[k] = v
		}
		row["id"] = fmt.Sprintf("w0000000-0000-4000-8000-%012d", tx.store.nextID)
		tx.store.rows[ins.Table] = append(tx.store.rows[ins.Table], row)
		out = append(out, row)
	}
	return out, nil
}

func (tx *stubWorkspaceTx) Update(context.Context, string, erpwire.Row, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *stubWorkspaceTx) Delete(_ context.Context, table string, where []erpwire.Predicate, _ []string) ([]erpwire.Row, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	var kept, deleted []erpwire.Row
	for _, row := range tx.store.rows[table] {
		match := true
		for _, p := range where {
			if p.Op == erpwire.Equal && fmt.Sprint(row[p.Column]) != fmt.Sprint(p.Value) {
				match = false
			}
		}
		if match {
			deleted = append(deleted, row)
		} else {
			kept = append(kept, row)
		}
	}
	tx.store.rows[table] = kept
	return deleted, nil
}

func makeWorkspaceOrgActor(t *testing.T, now time.Time, orgID string, role erpwire.Role) erpwire.Actor {
	t.Helper()
	a, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID: "11111111-1111-4111-8111-111111111111",
			OrgID:  orgID,
			Role:   role,
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestWorkspaceNotesPostAuthIsolationAndRace(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	orgA := "22222222-2222-4222-8222-222222222222"
	orgB := "33333333-3333-4333-8333-333333333333"
	store := &stubWorkspaceStore{}
	actorA := makeWorkspaceOrgActor(t, now, orgA, erpwire.Member)
	actorB := makeWorkspaceOrgActor(t, now, orgB, erpwire.Owner)

	hA := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorA, nil
	}, func() time.Time { return now })
	hB := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorB, nil
	}, func() time.Time { return now })

	// 1. Valid POST creates note scoped to actorA's org and stamps updated_at.
	rec := httptest.NewRecorder()
	hA.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v2/workspace/notes", bytes.NewBufferString(`{"title":"Close Nov 2026 VAT","tags":"finance,vat"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST note code=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"title":"Close Nov 2026 VAT"`, `"tags":"finance,vat"`, `"updated_at":"2026-11-25"`, orgA} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("POST note missing %s in %s", want, rec.Body.String())
		}
	}

	// 2. Cross-tenant org_id isolation.
	getB := httptest.NewRecorder()
	hB.ServeHTTP(getB, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/notes", nil))
	if getB.Code != http.StatusOK || strings.Contains(getB.Body.String(), "Close Nov 2026 VAT") {
		t.Fatalf("cross-tenant note leaked to orgB: code=%d body=%s", getB.Code, getB.Body.String())
	}
	smuggle := httptest.NewRecorder()
	hA.ServeHTTP(smuggle, httptest.NewRequest(http.MethodPost, "/api/v2/workspace/notes", bytes.NewBufferString(`{"title":"Spoof","tags":"x","org_id":"`+orgB+`"}`)))
	if smuggle.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting client org_id, got %d", smuggle.Code)
	}

	// 3. 403 without record:write (viewer role / step-up required) never invokes store.Write.
	beforeWrites := store.writeCalls.Load()
	hNoWrite := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		_, err := erpwire.BindActor(
			erpwire.VerifiedIdentity{UserID: actorA.UserID(), Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
			erpwire.Membership{UserID: actorA.UserID(), OrgID: orgA, Role: erpwire.Role("viewer")},
			false,
			now,
		)
		return r.Context(), erpwire.Actor{}, err
	}, func() time.Time { return now })
	forbRec := httptest.NewRecorder()
	hNoWrite.ServeHTTP(forbRec, httptest.NewRequest(http.MethodPost, "/api/v2/workspace/notes", bytes.NewBufferString(`{"title":"Denied","tags":""}`)))
	if forbRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without record:write, got %d", forbRec.Code)
	}

	// 4. Input validation rejections.
	for _, badBody := range []string{
		`{"title":"","tags":"x"}`,
		`{"title":"Bad\nTitle","tags":"x"}`,
		`{"title":"` + strings.Repeat("น", 201) + `","tags":"x"}`,
		`{"title":"Valid","tags":"x","unknown":true}`,
	} {
		badRec := httptest.NewRecorder()
		hA.ServeHTTP(badRec, httptest.NewRequest(http.MethodPost, "/api/v2/workspace/notes", bytes.NewBufferString(badBody)))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %q, got %d body=%s", badBody, badRec.Code, badRec.Body.String())
		}
	}
	if store.writeCalls.Load() != beforeWrites {
		t.Fatalf("rejected POSTs reached store.Write: before=%d after=%d", beforeWrites, store.writeCalls.Load())
	}

	// 5. Concurrent -race stress across Org A writes and Org B reads.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if idx%2 == 0 {
				r := httptest.NewRecorder()
				payload := fmt.Sprintf(`{"title":"Note-%d","tags":"race,ops"}`, idx)
				hA.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/api/v2/workspace/notes", bytes.NewBufferString(payload)))
				if r.Code != http.StatusCreated {
					t.Errorf("concurrent POST note failed: %d %s", r.Code, r.Body.String())
				}
				return
			}
			r := httptest.NewRecorder()
			hB.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/notes", nil))
			if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "Note-") {
				t.Errorf("concurrent orgB GET leaked or failed: %d %s", r.Code, r.Body.String())
			}
		}()
	}
	wg.Wait()
}

func makeDriveActor(t *testing.T, now time.Time, orgID string, perms []string) erpwire.Actor {
	t.Helper()
	a, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID:      "11111111-1111-4111-8111-111111111111",
			OrgID:       orgID,
			Role:        erpwire.Member,
			Permissions: perms,
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestWorkspaceDriveDownloadAllowedAndRefused(t *testing.T) {
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	orgA := "22222222-2222-4222-8222-222222222222"
	orgB := "33333333-3333-4333-8333-333333333333"
	fileID := "44444444-4444-4444-8444-444444444444"
	trashedID := "55555555-5555-4555-8555-555555555555"
	badTypeID := "66666666-6666-4666-8666-666666666666"
	symlinkID := "77777777-7777-4777-8777-777777777777"
	v1ID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1"
	v2ID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2"
	badTypeVerID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa3"
	symVerID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa4"
	htmlID := "88888888-8888-4888-8888-888888888888"
	htmlVerID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa5"

	filesRoot := t.TempDir()
	pdfBytes := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")
	pdfSum := sha256.Sum256(pdfBytes)
	htmlBytes := []byte("<h1>hello</h1>")
	htmlSum := sha256.Sum256(htmlBytes)
	if err := os.WriteFile(filepath.Join(filesRoot, v2ID), pdfBytes, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filesRoot, htmlVerID), htmlBytes, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filesRoot, badTypeVerID), []byte("MZ"), 0o400); err != nil {
		t.Fatal(err)
	}
	badSum := sha256.Sum256([]byte("MZ"))
	if err := os.Symlink(filepath.Join(filesRoot, v2ID), filepath.Join(filesRoot, symVerID)); err != nil {
		t.Fatal(err)
	}

	store := &stubWorkspaceStore{
		rows: map[string][]erpwire.Row{
			"drive_files": {
				{"id": fileID, "org_id": orgA, "name": "รายงาน-Q4.pdf", "trashed_at": nil},
				{"id": trashedID, "org_id": orgA, "name": "old.pdf", "trashed_at": "2026-12-01T00:00:00Z"},
				{"id": badTypeID, "org_id": orgA, "name": "payload.exe", "trashed_at": nil},
				{"id": symlinkID, "org_id": orgA, "name": "link.pdf", "trashed_at": nil},
				{"id": htmlID, "org_id": orgA, "name": "snippet.html", "trashed_at": nil},
			},
			"drive_file_versions": {
				{"id": v1ID, "org_id": orgA, "file_id": fileID, "version": int64(1), "size_bytes": int64(5), "content_type": "text/plain", "sha256": strings.Repeat("0", 64)},
				{"id": v2ID, "org_id": orgA, "file_id": fileID, "version": int64(2), "size_bytes": int64(len(pdfBytes)), "content_type": "application/pdf", "sha256": hex.EncodeToString(pdfSum[:])},
				{"id": badTypeVerID, "org_id": orgA, "file_id": badTypeID, "version": int64(1), "size_bytes": int64(2), "content_type": "application/x-msdownload", "sha256": hex.EncodeToString(badSum[:])},
				{"id": symVerID, "org_id": orgA, "file_id": symlinkID, "version": int64(1), "size_bytes": int64(len(pdfBytes)), "content_type": "application/pdf", "sha256": hex.EncodeToString(pdfSum[:])},
				{"id": htmlVerID, "org_id": orgA, "file_id": htmlID, "version": int64(1), "size_bytes": int64(len(htmlBytes)), "content_type": "text/html", "sha256": hex.EncodeToString(htmlSum[:])},
			},
		},
	}

	actorA := makeDriveActor(t, now, orgA, []string{"drive:access"})
	actorNoDrive := makeDriveActor(t, now, orgA, []string{"notes:access"})
	actorB := makeDriveActor(t, now, orgB, []string{"drive:access"})

	newHandler := func(a erpwire.Actor) *Handler {
		return NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
			return r.Context(), a, nil
		}, func() time.Time { return now }).WithFilesRoot(filesRoot)
	}

	hA := newHandler(actorA)
	rec := httptest.NewRecorder()
	hA.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+fileID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET drive download code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), pdfBytes) {
		t.Fatalf("downloaded bytes mismatch: got %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("Content-Type = %q, want application/pdf", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != "sandbox" {
		t.Fatalf("Content-Security-Policy = %q, want sandbox", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "attachment; ") || !strings.Contains(got, "filename*=UTF-8''") {
		t.Fatalf("Content-Disposition = %q", got)
	}

	// HTML files must be served as application/octet-stream with nosniff.
	htmlRec := httptest.NewRecorder()
	hA.ServeHTTP(htmlRec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+htmlID, nil))
	if htmlRec.Code != http.StatusOK || htmlRec.Header().Get("Content-Type") != "application/octet-stream" ||
		htmlRec.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(htmlRec.Body.Bytes(), htmlBytes) {
		t.Fatalf("GET text/html drive = code=%d ct=%q nosniff=%q", htmlRec.Code, htmlRec.Header().Get("Content-Type"), htmlRec.Header().Get("X-Content-Type-Options"))
	}

	// Refusals: missing auth, missing drive:access, cross-org, trashed, bad path/query, disallowed type, symlink, bad hash.
	unauth := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
	}, func() time.Time { return now }).WithFilesRoot(filesRoot)
	for _, tc := range []struct {
		name string
		h    *Handler
		path string
		want int
	}{
		{"unauthenticated", unauth, "/api/v2/workspace/drive/" + fileID, http.StatusUnauthorized},
		{"no_drive_access", newHandler(actorNoDrive), "/api/v2/workspace/drive/" + fileID, http.StatusForbidden},
		{"cross_org", newHandler(actorB), "/api/v2/workspace/drive/" + fileID, http.StatusNotFound},
		{"trashed_file", hA, "/api/v2/workspace/drive/" + trashedID, http.StatusNotFound},
		{"invalid_id", hA, "/api/v2/workspace/drive/not-a-uuid", http.StatusBadRequest},
		{"query_smuggling", hA, "/api/v2/workspace/drive/" + fileID + "?path=/etc/passwd", http.StatusBadRequest},
		{"disallowed_mime", hA, "/api/v2/workspace/drive/" + badTypeID, http.StatusNotFound},
		{"symlink_refused", hA, "/api/v2/workspace/drive/" + symlinkID, http.StatusNotFound},
	} {
		r := httptest.NewRecorder()
		tc.h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if r.Code != tc.want {
			t.Fatalf("%s: GET %s = %d, want %d (body=%s)", tc.name, tc.path, r.Code, tc.want, r.Body.String())
		}
	}

	// Tampered disk bytes mismatch sha256 -> refused.
	if err := os.Chmod(filepath.Join(filesRoot, v2ID), 0o600); err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte(nil), pdfBytes...)
	tampered[0] = 'X'
	if err := os.WriteFile(filepath.Join(filesRoot, v2ID), tampered, 0o400); err != nil {
		t.Fatal(err)
	}
	tamperRec := httptest.NewRecorder()
	hA.ServeHTTP(tamperRec, httptest.NewRequest(http.MethodGet, "/api/v2/workspace/drive/"+fileID, nil))
	if tamperRec.Code != http.StatusNotFound {
		t.Fatalf("tampered file returned %d, want 404", tamperRec.Code)
	}
}
