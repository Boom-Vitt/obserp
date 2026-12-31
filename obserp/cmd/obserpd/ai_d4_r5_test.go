package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Class T (root trust): a stored root is scanned only while it passes the same home check as a
// requested one. Rows are the ways a root reaches the store outside that check; holds rows must still index.
func TestD4R5StoredRootsPassTheHomeCheckOnEveryRun(t *testing.T) {
	// Physical paths: the UI sends back the confirmed roots the store returns, which are resolved.
	home, _ := filepath.EvalSymlinks(dfTempDir(t))
	t.Setenv("HOME", home)
	mk := func(dir string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "r5-note.md"), []byte("# R5 note\nR5_ROOT_MARKER\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "chat.jsonl"), []byte(`{"role":"user","content":"R5_ROOT_MARKER"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	sessions := mk(filepath.Join(home, ".data-factory", "sessions"))
	claudeProjects := mk(filepath.Join(home, ".claude", "projects"))
	library := mk(filepath.Join(home, "Library", "notes"))
	outsideBase, _ := filepath.EvalSymlinks(dfTempDir(t))
	outside := mk(filepath.Join(outsideBase, "outside-home"))
	good := mk(filepath.Join(home, "ledger-docs"))
	demoPG := filepath.Join(home, ".local", "share", "obserp-r5", "pg")
	appDocs := mk(filepath.Join(home, ".local", "share", "obserp-r5", "data-factory-docs"))
	if err := os.MkdirAll(demoPG, 0o700); err != nil {
		t.Fatal(err)
	}

	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: filepath.Join(dfTempDir(t), "store")})
	rt.dataDir = demoPG
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	// The CLI confirm path stores these without the home check; a store from before r5 holds them too.
	if _, err := rt.dataFactory.ConfirmWorkspaceRoots(t.Context(), []string{sessions, claudeProjects, library, outside, good}); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	indexed := func(root string) int {
		t.Helper()
		db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(rt.dataFactory.GraphDBFile())+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		phys, _ := filepath.EvalSymlinks(root)
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE path LIKE ? OR path LIKE ?`, root+"%", phys+"%").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func(roots ...string) (int, string) {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run",
			map[string]any{"roots": roots, "sync": true, "include_sessions": false, "include_ocr": false}, owner)
		return res.StatusCode, string(readAllClose(t, res))
	}

	for _, tc := range []struct{ name, root string }{
		{"breaks/session store", sessions},
		{"breaks/agent transcript store", claudeProjects},
		{"breaks/home Library", library},
		{"breaks/outside home", outside},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code, body := run(tc.root); code == http.StatusOK || indexed(tc.root) != 0 {
				t.Fatalf("stored root %s ran: %d %s, %d nodes", tc.root, code, body, indexed(tc.root))
			}
			// Mixed with a good root, the bad one is skipped, not scanned.
			if code, body := run(tc.root, good); code != http.StatusOK || indexed(tc.root) != 0 {
				t.Fatalf("mixed run with %s: %d %s, %d nodes", tc.root, code, body, indexed(tc.root))
			}
		})
	}
	t.Run("breaks/all stored roots fail the check -> 409 root_unavailable", func(t *testing.T) {
		if code, body := run(sessions, outside); code != http.StatusConflict || !strings.Contains(body, "root_unavailable") {
			t.Fatalf("got %d %s", code, body)
		}
	})
	t.Run("holds/home folder", func(t *testing.T) {
		if code, body := run(good); code != http.StatusOK || indexed(good) == 0 {
			t.Fatalf("good root: %d %s, %d nodes", code, body, indexed(good))
		}
	})
	t.Run("holds/app docs folder", func(t *testing.T) {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{"roots": []string{appDocs}, "confirm": true}, owner)
		if raw := readAllClose(t, res); res.StatusCode != http.StatusOK {
			t.Fatalf("confirm app docs: %d %s", res.StatusCode, raw)
		}
		if code, body := run(appDocs); code != http.StatusOK || indexed(appDocs) == 0 {
			t.Fatalf("app docs: %d %s, %d nodes", code, body, indexed(appDocs))
		}
	})
}

// Class C (viewer context): every chat-time read of view-scoped Data Factory data uses the actor's view,
// not the shared request context main.go starts every request with. A later finding is one more row.
func TestD4R5ChatReadsRoleAsTheActorsView(t *testing.T) {
	f := newR5Models(t)
	chat := map[string]any{"message": "R5 ledger question", "scope": "general", "bot_role_id": f.roleID, "use_tools": false, "use_rag": false, "use_memory": false}
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		want   func(model string) bool
	}{
		{"breaks/owner default model is the owner's checkpoint", f.owner, func(m string) bool { return m == f.ckpt }},
		{"holds/admin default model is never the owner's checkpoint", f.admin, func(m string) bool { return m != "" && m != f.ckpt }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, model, body := f.post(t, tc.cookie, http.MethodPost, "/api/v2/ai/chat", chat)
			if code != http.StatusOK || !tc.want(model) {
				t.Fatalf("chat requested %q: %d %s", model, code, body)
			}
		})
	}
}

// Class O (owner-derived models, owner 12-12): a derived checkpoint is the owner's AI data, so a non-owner
// who names it, or whose default would land on it, is refused on every entry; the owner keeps using it.
func TestD4R5DerivedModelIsOwnerOnlyOnEveryEntry(t *testing.T) {
	f := newR5Models(t)
	ck := f.ckpt
	chat := map[string]any{"message": "R5 ledger question", "scope": "general", "bot_role_id": f.roleID, "use_tools": false, "use_rag": false, "use_memory": false}
	named := map[string]any{"model": ck}
	for k, v := range chat {
		named[k] = v
	}
	bench := map[string]any{"role_id": f.roleID, "base_model": "base-r5", "finetuned_model": ck}
	advisor := map[string]any{"use_local_ai": true, "model": ck}

	served := func(code int, models, _ string) bool { return code == http.StatusOK && strings.Contains(models, ck) }
	notServed := func(code int, models, _ string) bool {
		return code == http.StatusOK && models != "" && !strings.Contains(models, ck)
	}
	refused := func(code int, models, _ string) bool {
		return code == http.StatusForbidden && !strings.Contains(models, ck)
	}
	allowed := func(code int, _, _ string) bool { return code != http.StatusForbidden }
	listed := func(want bool) func(int, string, string) bool {
		return func(code int, _, body string) bool {
			return code == http.StatusOK && strings.Contains(body, ck) == want
		}
	}
	viaHTTP := func(cookie *http.Cookie, method, path string, body map[string]any, ok func(int, string, string) bool) func(t *testing.T) (bool, string) {
		return func(t *testing.T) (bool, string) {
			code, models, out := f.post(t, cookie, method, path, body)
			return ok(code, models, out), fmt.Sprintf("%d stub got %q: %s", code, models, out)
		}
	}
	// Mobile and internal calls reach the routes through rt.server in-process, not the listener.
	inProcess := func(cookie *http.Cookie, ok func(int, string, string) bool) func(t *testing.T) (bool, string) {
		return func(t *testing.T) (bool, string) {
			f.reset()
			raw, _ := json.Marshal(named)
			r := httptest.NewRequest(http.MethodPost, f.ts.URL+"/api/v2/ai/chat", bytes.NewReader(raw))
			r.Header.Set("Origin", f.ts.URL)
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Content-Type", "application/json")
			r.AddCookie(cookie)
			rec := httptest.NewRecorder()
			f.rt.server.ServeHTTP(rec, r)
			models := f.models()
			return ok(rec.Code, models, rec.Body.String()), fmt.Sprintf("%d stub got %q: %s", rec.Code, models, rec.Body.String())
		}
	}
	internalGET := func(cookie *http.Cookie, want bool) func(t *testing.T) (bool, string) {
		return func(t *testing.T) (bool, string) {
			r := httptest.NewRequest(http.MethodGet, f.ts.URL+"/", nil)
			r.Header.Set("Origin", f.ts.URL)
			r.AddCookie(cookie)
			var out map[string]any
			if !f.rt.invokeInternalGET(context.Background(), r, "/api/v2/ai/status", &out) {
				return false, "internal GET failed"
			}
			raw, _ := json.Marshal(out)
			return strings.Contains(string(raw), ck) == want, string(raw)
		}
	}
	// The CLI is the machine owner's local use: it calls the store with an unmarked context.
	cli, shared := context.Background(), datafactory.ViewAs(context.Background(), false)
	stubChat := func(context.Context, string, string, string, float64) (string, error) {
		return "", errors.New("stub chat")
	}
	benchErr := func(ctx context.Context) error {
		_, err := f.rt.dataFactory.RunThreeWayBenchmark(ctx, datafactory.BenchmarkOptions{RoleID: f.roleID, BaseModel: "base-r5", FineTunedModel: ck}, stubChat)
		return err
	}
	notOwned := func(err error) bool { return err != nil && strings.Contains(err.Error(), "not owned") }

	for _, tc := range []struct {
		name string
		run  func(*testing.T) (bool, string)
	}{
		{"holds/chat, owner, default", viaHTTP(f.owner, http.MethodPost, "/api/v2/ai/chat", chat, served)},
		{"holds/chat, owner, explicit", viaHTTP(f.owner, http.MethodPost, "/api/v2/ai/chat", named, served)},
		{"holds/chat, admin, default", viaHTTP(f.admin, http.MethodPost, "/api/v2/ai/chat", chat, notServed)},
		{"breaks/chat, admin, explicit", viaHTTP(f.admin, http.MethodPost, "/api/v2/ai/chat", named, refused)},
		{"holds/mobile+internal in-process chat, owner, explicit", inProcess(f.owner, served)},
		{"breaks/mobile+internal in-process chat, admin, explicit", inProcess(f.admin, refused)},
		{"holds/status API, owner, list and default", viaHTTP(f.owner, http.MethodGet, "/api/v2/ai/status", nil, listed(true))},
		{"breaks/status API, admin, list and default", viaHTTP(f.admin, http.MethodGet, "/api/v2/ai/status", nil, listed(false))},
		{"holds/internal GET status, owner", internalGET(f.owner, true)},
		{"breaks/internal GET status, admin", internalGET(f.admin, false)},
		{"breaks/benchmark API, admin, explicit", viaHTTP(f.admin, http.MethodPost, "/api/v2/ai/data-factory/benchmark", bench, refused)},
		{"breaks/advisor API, admin, explicit", viaHTTP(f.admin, http.MethodPost, "/api/v2/ai/data-factory/advisor/analyze", advisor, refused)},
		{"holds/advisor API, owner, explicit", viaHTTP(f.owner, http.MethodPost, "/api/v2/ai/data-factory/advisor/analyze", advisor, allowed)},
		{"holds/benchmark API, owner, explicit", viaHTTP(f.owner, http.MethodPost, "/api/v2/ai/data-factory/benchmark", bench, allowed)},
		{"holds/cli store, owner owns the checkpoint", func(t *testing.T) (bool, string) { return f.rt.dataFactory.OwnsDerivedModel(cli, ck), "" }},
		{"holds/cli benchmark, owner passes the ownership check", func(t *testing.T) (bool, string) { err := benchErr(cli); return !notOwned(err), fmt.Sprint(err) }},
		{"breaks/store marked shared, owns no derived model", func(t *testing.T) (bool, string) { return !f.rt.dataFactory.OwnsDerivedModel(shared, ck), "" }},
		{"breaks/store benchmark marked shared, refused", func(t *testing.T) (bool, string) { err := benchErr(shared); return notOwned(err), fmt.Sprint(err) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ok, detail := tc.run(t); !ok {
				t.Fatal(detail)
			}
		})
	}
}

// r5Models is a bound daemon whose local runtime serves a base model and the owner's fine-tuned checkpoint.
type r5Models struct {
	rt           *daemonRuntime
	ts           *httptest.Server
	client       *http.Client
	owner, admin *http.Cookie
	roleID, ckpt string
	mu           sync.Mutex
	requested    []string
}

func newR5Models(t *testing.T) *r5Models {
	t.Helper()
	f := &r5Models{client: &http.Client{Timeout: 20 * time.Second}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"base-r5"},{"id":"`+f.ckpt+`"}]}`)
		case "/v1/chat/completions":
			var body struct{ Model string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.requested = append(f.requested, body.Model)
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"ok"}}]}`+"\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	env := testEnv()
	env.AIProvider, env.AIBaseURL = "mlx", server.URL
	f.rt, f.ts = startBoundTestDaemon(t, daemonConfig{Env: env, ModelID: "base-r5"})
	if err := f.rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	role, err := f.rt.dataFactory.UpsertBotRole(t.Context(), datafactory.CreateRoleInput{Name: "R5 ledger", SystemPrompt: "Answer ledger questions.", BaseModel: "base-r5"})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.roleID, f.ckpt = role.ID, datafactory.DerivedModelPrefix+f.rt.dataFactory.DerivedModelNamespace()+"-r5-owner"
	f.mu.Unlock()
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(f.rt.dataFactory.GraphDBFile())+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// The owner's fine-tune activated a checkpoint; no shared build exists.
	if _, err := db.Exec(`UPDATE gv_bot_roles SET active_model = ?, status = 'adapter_ready', last_finetuned_at = '2026-12-12T00:00:00Z' WHERE id = ?`, f.ckpt, role.ID); err != nil {
		t.Fatal(err)
	}
	f.owner = loginFixtureDaemon(t, f.ts, f.client)
	addFrontierTestUser(t, f.rt, fixtureOrgID, "Fixture Org", "r5-admin@example.test", "r5-admin-pass-123", erpwire.Admin)
	f.admin = loginUserForFrontier(t, f.client, f.ts.URL, "r5-admin@example.test", "r5-admin-pass-123")
	return f
}

func (f *r5Models) reset() {
	f.mu.Lock()
	f.requested = nil
	f.mu.Unlock()
}

// models lists the models the runtime was asked to run since the last reset.
func (f *r5Models) models() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.requested, ",")
}

func (f *r5Models) post(t *testing.T, cookie *http.Cookie, method, path string, body map[string]any) (int, string, string) {
	f.reset()
	var payload any
	if body != nil {
		payload = body
	}
	res := doSameOriginReq(t, f.client, method, f.ts.URL, path, payload, cookie)
	out := string(readAllClose(t, res))
	return res.StatusCode, f.models(), out
}
