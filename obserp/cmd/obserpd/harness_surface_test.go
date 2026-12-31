package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// The sweep's own copy of the harness policy, so a change to the product list shows up here.
var (
	sweepBlocked = []string{"/api/v2/erp/", "/api/v2/hospital/", "/api/v2/commercial/", "/api/v2/finance/", "/api/v2/ops/",
		"/api/v2/orm/", "/api/v2/sync/", "/api/v2/ai/approvals/", "/api/v2/ai/plan/", "/api/v2/workspace/blueprint/",
		"/api/v2/workspace/company-world/", "/oauth/meta/", "/api/v2/workflow/"}
	sweepKept = []string{"/api/auth", "/auth", "/api/health", "/api/mobile", "/ws", "/api/v2/ai", "/api/v2/kb",
		"/api/v2/data-factory", "/api/v2/library", "/api/v2/storage", "/api/v2/network", "/api/v2/remote", "/api/v2/integrations", "/api/v2/workspace/summary",
		"/api/v2/workspace/notes", "/api/v2/workspace/drive", "/api/v2/workspace/brand", "/api/v2/workspace/chat",
		"/api/v2/workspace/meetings", "/api/v2/workspace/learn",
		"/api/v2/workspace/accounts", "/api/v2/workspace/custom-roles", "/api/v2/workspace/it-policy", "/api/v2/workspace/it-audit"}
)

func sweepClass(path string) string {
	for _, p := range sweepBlocked {
		if strings.HasPrefix(path+"/", p) { // the added slash keeps /ai/plan/ off /ai/planner
			return "blocked"
		}
	}
	for _, p := range sweepKept {
		if path == p || strings.HasPrefix(path, p+"/") {
			return "kept"
		}
	}
	return ""
}

// startSurfaceDaemon starts the memory fixture in one surface mode and returns every exact route it registered.
func startSurfaceDaemon(t *testing.T, mode string) (*daemonRuntime, *httptest.Server, map[string]http.Handler) {
	t.Helper()
	var routes map[string]http.Handler
	rt, ts := startBoundTestDaemon(t, daemonConfig{
		SurfaceMode:     mode,
		HarnessDBPath:   filepath.Join(t.TempDir(), "memory.sqlite"),
		ConfigureRoutes: func(_ *daemonRuntime, _ *authHandlers, r map[string]http.Handler) { routes = r },
	})
	return rt, ts, routes
}

// surfaceDisabled reports whether a request got the harness gate's answer. A timeout counts as not disabled.
func surfaceDisabled(t *testing.T, client *http.Client, ts *httptest.Server, method, path string, cookie *http.Cookie) bool {
	t.Helper()
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader("{}")
	}
	req, err := http.NewRequest(method, ts.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode == http.StatusNotFound && strings.Contains(string(raw), `"code":"erp_surface_disabled"`) &&
		strings.Contains(res.Header.Get("Cache-Control"), "no-store") && strings.HasPrefix(res.Header.Get("Content-Type"), "application/json")
}

func getJSONMap(t *testing.T, client *http.Client, ts *httptest.Server, path string, cookie *http.Cookie) map[string]any {
	t.Helper()
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, cookie)
	raw := readAllClose(t, res)
	var out map[string]any
	if res.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil {
		t.Fatalf("GET %s = %d %s", path, res.StatusCode, raw)
	}
	return out
}

func TestHarnessSurfaceRouteSweep(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"full", "harness"} {
		t.Run(mode, func(t *testing.T) {
			_, ts, routes := startSurfaceDaemon(t, mode)
			client := &http.Client{Timeout: 3 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			harness := mode == "harness"

			if got := getJSONMap(t, client, ts, "/api/auth/session", cookie)["surface_mode"]; got != mode {
				t.Errorf("session surface_mode = %v, want %s", got, mode)
			}
			if got := getJSONMap(t, client, ts, "/api/health", nil)["erpEnabled"]; got != !harness {
				t.Errorf("health erpEnabled = %v in %s", got, mode)
			}
			if home := getJSONMap(t, client, ts, "/api/v2/ai/home", cookie); harness {
				if v, ok := home["ocr_pending"]; !ok || v != nil {
					t.Errorf("harness AI home ocr_pending = %v (present %v), want null", v, ok)
				}
			}

			type probe struct{ method, path, class string }
			for _, route := range []string{"/api/v2/ai/ocr/templates", "/api/v2/ai/voice/speak", "/api/v2/storage/files"} {
				if routes[route] == nil {
					t.Errorf("missing route %s", route)
				}
			}
			var probes []probe
			for _, k := range slices.Sorted(func(yield func(string) bool) {
				for k := range routes {
					if !yield(k) {
						return
					}
				}
			}) {
				class := sweepClass(k)
				if class == "" {
					t.Errorf("route %s is in neither the blocked nor the kept families; classify it in harness_surface.go and this test", k)
					continue
				}
				probes = append(probes, probe{http.MethodGet, k, class})
			}
			for _, p := range sweepBlocked { // routes that exist only on Postgres, and the bare family path
				probes = append(probes, probe{http.MethodGet, p + "zz-none", "blocked"}, probe{http.MethodGet, strings.TrimSuffix(p, "/"), "blocked"})
			}
			probes = append(probes,
				probe{http.MethodPost, "/api/v2/ai/approvals/decide", "blocked"},
				probe{http.MethodGet, "/api/v2/ai/planner", "kept"},
				probe{http.MethodGet, "/api/v2/storage/files/zz-none/preview", "kept"},
				probe{http.MethodDelete, "/api/v2/ai/ocr/templates/zz-none", "kept"},
				probe{http.MethodGet, "/api/v2/workspace/summary", "kept"},
				probe{http.MethodGet, "/api/v2/workspace/notes", "kept"},
				probe{http.MethodGet, "/api/v2/workspace/drive", "kept"},
				probe{http.MethodGet, "/api/v2/workspace/brand", "kept"},
				probe{http.MethodPatch, "/api/v2/workspace/accounts/zz-none/roles", "kept"},
				probe{http.MethodGet, "/api/v2/kb/articles/zz-none", "kept"},
			)
			for _, p := range probes {
				want := harness && p.class == "blocked"
				if got := surfaceDisabled(t, client, ts, p.method, p.path, cookie); got != want {
					t.Errorf("%s %s (%s): disabled=%v, want %v", p.method, p.path, p.class, got, want)
				}
			}
			// The gate answers before sign-in.
			if got := surfaceDisabled(t, client, ts, http.MethodGet, "/api/v2/finance/overview", nil); got != harness {
				t.Errorf("signed-out finance overview: disabled=%v in %s", got, mode)
			}
		})
	}
}

func TestHarnessSurfaceAgentToolsOnlySix(t *testing.T) {
	t.Parallel()
	rt := &daemonRuntime{surfaceMode: "harness"}
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	six := []string{"forget_memory", "recall_memory", "save_memory", "search_data_factory", "search_knowledge_rag", "think"}
	offered := rt.availableAgentToolNames(t.Context(), nil, owner)
	for _, name := range offered {
		if !slices.Contains(six, name) {
			t.Errorf("harness offers %s; only %v may be offered", name, six)
		}
	}
	for _, name := range []string{"forget_memory", "recall_memory", "save_memory", "search_knowledge_rag", "think"} {
		if !slices.Contains(offered, name) {
			t.Errorf("harness owner is not offered %s: %v", name, offered)
		}
	}
	for _, name := range []string{"propose_erp_action", "list_inventory_products", "get_finance_overview", "search_hospital_sop"} {
		var tracker agent.TaintTracker
		_, reason, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, time.Now(), name, `{}`)
		if ok || reason != "role_unauthorized" {
			t.Errorf("%s called by name in harness: ok=%v reason=%q", name, ok, reason)
		}
	}
}

func TestHarnessSurfaceNoERPContextForChat(t *testing.T) {
	t.Parallel()
	rt, _, _ := startSurfaceDaemon(t, "harness")
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	if got := rt.collectAssistantERPContext(t.Context(), owner); got != nil {
		t.Fatalf("harness chat ERP context = %v, want nothing", got)
	}
}

// An invoice chunk indexed while the server ran in full mode must not come back once it runs in harness.
func TestHarnessSurfaceSearchDropsERPKinds(t *testing.T) {
	t.Parallel()
	rt, _, _ := startSurfaceDaemon(t, "full")
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	kinds := func(query string, autoIndex bool) []string {
		res, err := rt.searchKnowledgeRAG(t.Context(), owner, query, 30, autoIndex, false)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range res.Hits {
			out = append(out, h.SourceKind)
		}
		return out
	}
	if got := kinds("Siam Artisan Coffee", true); !slices.Contains(got, "invoice") {
		t.Fatalf("full mode should index and find the fixture invoice, got kinds %v", got)
	}
	rt.surfaceMode = "harness"
	// "Thonglor Wellness" reaches an invoice and a quote mirrored into the FTS index in full mode (the fts5 leg).
	for _, q := range []string{"Siam Artisan Coffee", "Thonglor Wellness"} {
		for _, k := range kinds(q, true) {
			if k == "invoice" || k == "quote" || k == "purchase_order" {
				t.Fatalf("harness search for %q returned an ERP %s chunk", q, k)
			}
		}
	}
}

// obserp Lite: the lite build tag locks the harness surface; settings, env and configure-surface cannot reopen ERP.
func TestHarnessSurfaceLiteBuildLock(t *testing.T) {
	prev := bundle.LockedSurfaceMode
	bundle.LockedSurfaceMode = "harness"
	t.Cleanup(func() { bundle.LockedSurfaceMode = prev })
	t.Setenv("OBSERP_SURFACE_MODE", "full")

	if mode, err := bundle.CheckSurfaceMode(); err != nil || mode != "harness" {
		t.Fatalf("locked CheckSurfaceMode = %q, %v", mode, err)
	}
	if err := bundle.ConfigureSurfaceMode(t.TempDir(), "full"); err == nil {
		t.Fatal("configure-surface full must be refused on a Lite build")
	}
	rt, ts, _ := startSurfaceDaemon(t, "full")
	if rt.surfaceMode != "harness" {
		t.Fatalf("Lite build started in %q", rt.surfaceMode)
	}
	if !surfaceDisabled(t, &http.Client{Timeout: 3 * time.Second}, ts, http.MethodGet, "/api/v2/finance/overview", nil) {
		t.Fatal("Lite build serves finance")
	}
}
