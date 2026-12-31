package main

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// F25 rights decision: the owner's AI sessions, transcripts, agents, tasks, task memory, agent usage
// and the cached owner report are owner-only on every read path. One row per reviewer anchor; the
// fixture stores real session text, which the pipeline writes as chunk:session nodes.
func TestDataFactoryOwnerOnlyReadPaths(t *testing.T) {
	const secret = "Quokkamarker"
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := ts.Client()
	ctx := t.Context()
	df := rt.dataFactory
	if err := df.BindWorkspace(ctx, fixtureOrgID); err != nil {
		t.Fatal(err)
	}

	// Owner transcript, stored the way the collector stores it.
	src, sess := secret+"-src", secret+"-s1"
	text := "payroll ledger สรุปเงินเดือนลับของเจ้าของ " + secret + " VAT 7% satang ภาษี ใบกำกับภาษี"
	sessDir := filepath.Join(df.SessionsDir(), src)
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var transcript strings.Builder // long enough that the pipeline splits it into several chunk:session nodes
	for i := range 16 {
		role := []string{"user", "assistant"}[i%2]
		transcript.WriteString(`{"source":"` + src + `","session":"` + sess + `","role":"` + role + `","text":"` + strings.Repeat(text+" ", 3) + `","ts":"2026-12-10T00:00:00Z"}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(sessDir, sess+".jsonl"), []byte(transcript.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(df.TrainFile(), []byte(`{"messages":[{"role":"user","content":"`+text+`"}]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dfTempDir(t), "payroll")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "payroll-ledger.md"), []byte("# payroll ledger\nVAT 7% satang ภาษี ใบกำกับภาษี\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := df.ConfirmWorkspaceRoots(ctx, []string{root}); err != nil {
		t.Fatal(err)
	}
	var promptMu sync.Mutex
	var storedPrompts []string // prompts whose output is stored and shown to every Data Factory viewer
	capture := func(p string) {
		promptMu.Lock()
		storedPrompts = append(storedPrompts, p)
		promptMu.Unlock()
	}
	firstRun, err := df.RunWorkflowPipeline(ctx, datafactory.PipelineOptions{
		Roots: []string{root}, IncludeDisk: true, IncludeSessions: true, SummarizeTopN: 8,
		SummarizeFunc: func(_ context.Context, _, user string) (string, error) { capture(user); return "summary", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	communityPrompts := strings.Join(storedPrompts, "\n")
	db, err := sqlitedriver.Open("file:"+filepath.ToSlash(df.GraphDBFile())+"?_pragma=busy_timeout(5000)", fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var chunks int
	if err := db.QueryRow(`SELECT count(*) FROM gv_nodes WHERE kind='chunk' AND id LIKE 'chunk:session:%' AND content LIKE '%` + secret + `%'`).Scan(&chunks); err != nil || chunks == 0 {
		var ids []string
		rows, _ := db.Query(`SELECT id || ' | ' || substr(content,1,120) FROM gv_nodes`)
		for rows != nil && rows.Next() {
			var v string
			_ = rows.Scan(&v)
			ids = append(ids, v)
		}
		t.Fatalf("fixture has no chunk:session transcript text: %d %v %+v\n%s", chunks, err, firstRun, strings.Join(ids, "\n"))
	}
	if _, err := df.CreateLongTermTask(ctx, datafactory.CreateTaskInput{Title: secret + " task", Goal: secret + " owner goal"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := df.SaveAdvisorReport(datafactory.AdvisorReport{GeneratedAt: "2026-12-10T00:00:00Z", Evidence: datafactory.DiskEvidence{Agents: []datafactory.AgentUsageStats{{Source: src}}}}); err != nil {
		t.Fatal(err)
	}
	rt.dfJobMu.Lock()
	rt.dfTaskCancels[secret+"-active"] = func() {}
	rt.dfJobMu.Unlock()
	if _, _, err := df.GetBotRole(ctx, "erp_accountant"); err != nil { // seeds the built-in roles
		t.Fatal(err)
	}
	if res, err := db.Exec(`UPDATE gv_bot_roles SET base_model='base-model', active_model='erp-accountant-ft', status='finetuned' WHERE id='erp_accountant'`); err != nil {
		t.Fatal(err)
	} else if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("erp_accountant role rows = %d", n)
	}

	hash, err := nativeauth.HashPasswordArgon2id("Fixture-Workspace-2026!")
	if err != nil {
		t.Fatal(err)
	}
	call := func(role erpwire.Role, method, path string, body any) string {
		t.Helper()
		id := uuid.NewString()
		rt.memAuth.AddUser(nativeauth.UserRecord{ID: id, Email: id + "@example.invalid", EncryptedPass: hash}, fixtureMembership{UserID: id, OrgID: fixtureOrgID, OrgName: "Fixture", Role: role}, nil, nil)
		login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": id + "@example.invalid", "password": "Fixture-Workspace-2026!"}, nil)
		_ = readAllClose(t, login)
		cookie := findSessionCookie(login, rt.vault.Name())
		if cookie == nil {
			t.Fatal("missing fixture session")
		}
		res := doSameOriginReq(t, client, method, ts.URL, path, body, cookie)
		return res.Status + " " + string(readAllClose(t, res))
	}
	api := func(method, path string, body any) func(erpwire.Role) string {
		return func(role erpwire.Role) string { return call(role, method, "/api/v2/ai/data-factory"+path, body) }
	}
	var tracker agent.TaintTracker
	tool := func(role erpwire.Role) string {
		actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, role)
		raw, _, _, _ := rt.executeAgentTool(ctx, nil, actor, &tracker, nil, time.Now(), "search_data_factory", `{"query":"payroll ledger สรุปเงินเดือนลับ"}`)
		return raw
	}
	stored := func(run func()) func(erpwire.Role) string {
		return func(erpwire.Role) string {
			promptMu.Lock()
			storedPrompts = nil
			promptMu.Unlock()
			run()
			promptMu.Lock()
			defer promptMu.Unlock()
			return strings.Join(storedPrompts, "\n")
		}
	}

	rows := []struct {
		anchor string
		read   func(erpwire.Role) string
		leak   string // what the owner reads here and a bound admin must not
		shared bool   // output is stored for every viewer: nobody may read the transcript through it
	}{
		{anchor: "graphvec.go:2016,3036 graph query over chunk:session", read: api(http.MethodPost, "/graph/query", map[string]any{"query": "payroll ledger สรุปเงินเดือนลับ", "include_kinds": []string{"chunk", "file", "session"}}), leak: secret},
		{anchor: "graph_entities.go graph view", read: api(http.MethodGet, "/graph/view", nil), leak: secret},
		{anchor: "ai_tools.go:1038 search_data_factory tool", read: tool, leak: secret},
		{anchor: "ai_data_factory_handlers.go:145 overview", read: api(http.MethodGet, "/overview", nil), leak: secret},
		{anchor: "ai_data_factory_handlers.go:207 search", read: api(http.MethodGet, "/search?q="+url.QueryEscape("สรุปเงินเดือนลับ"), nil), leak: secret},
		{anchor: "ai_data_factory_handlers.go:233 session", read: api(http.MethodGet, "/session?source="+src+"&session="+sess, nil), leak: secret},
		{anchor: "ai_data_factory_handlers.go:366 export overview", read: api(http.MethodPost, "/export", map[string]any{}), leak: secret},
		{anchor: "ai_data_factory_handlers.go:388 training download", read: api(http.MethodGet, "/download?kind=train", nil), leak: secret},
		{anchor: "ai_data_factory_graph_handlers.go:116 graph stats counts and Thai session edges", read: api(http.MethodGet, "/graph/stats", nil), leak: `"session":`},
		{anchor: "ai_data_factory_graph_handlers.go:131 active task IDs", read: api(http.MethodGet, "/graph/stats", nil), leak: secret + "-active"},
		{anchor: "ai_data_factory_graph_handlers.go:582 pipeline status counts", read: api(http.MethodGet, "/pipeline/status", nil), leak: `"session":`},
		{anchor: "ai_data_factory_graph_handlers.go:659 task by id", read: func(role erpwire.Role) string {
			var id string
			_ = db.QueryRow(`SELECT id FROM gv_tasks LIMIT 1`).Scan(&id)
			return call(role, http.MethodGet, "/api/v2/ai/data-factory/tasks?id="+id, nil)
		}, leak: secret},
		{anchor: "ai_data_factory_graph_handlers.go:671 task list and working memory", read: api(http.MethodGet, "/tasks", nil), leak: secret},
		{anchor: "advisor.go:1725 agent usage, ai_data_factory_handlers.go:735 cached owner report", read: api(http.MethodGet, "/advisor", nil), leak: secret},
		{anchor: "advisor.go:1725 agent usage in a fresh scan", read: api(http.MethodPost, "/advisor/analyze", map[string]any{"use_local_ai": false}), leak: secret},
		{anchor: "graphvec.go:2414 community summary prompts", read: func(erpwire.Role) string { return communityPrompts }, leak: secret, shared: true},
		{anchor: "benchmark.go:433 benchmark prompts", read: stored(func() {
			_, err := df.RunThreeWayBenchmark(ctx, datafactory.BenchmarkOptions{RoleID: "erp_accountant", MaxSamples: 2}, func(_ context.Context, _, _, user string, _ float64) (string, error) {
				capture(user)
				return "ok", nil
			})
			if err != nil {
				t.Errorf("benchmark: %v", err)
			}
		}), leak: secret, shared: true},
	}
	for _, row := range rows {
		t.Run(row.anchor, func(t *testing.T) {
			if row.shared {
				out := row.read(erpwire.Owner)
				if !strings.Contains(out, "payroll") {
					t.Fatalf("no stored prompt drew on the workspace: %.600s", out)
				}
				if strings.Contains(out, row.leak) {
					t.Fatalf("stored output carries the owner's transcript: %.600s", out)
				}
				return
			}
			if out := row.read(erpwire.Owner); !strings.Contains(out, row.leak) {
				t.Fatalf("owner lost %q: %.600s", row.leak, out)
			}
			if out := row.read(erpwire.Admin); strings.Contains(out, row.leak) {
				t.Fatalf("bound admin read %q: %.600s", row.leak, out)
			}
		})
	}
}
