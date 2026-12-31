package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

// The Local AI Home reads live kernel and store state; employees never see
// model paths or origins.
func TestAIHomeStatusIsLiveAndHidesAdminDetailsFromEmployees(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 10 * time.Second}
	login := func(email, pass string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": email, "password": pass}, nil)
		_ = res.Body.Close()
		cookie := findSessionCookie(res, kernel.DefaultCookieName)
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s: %d", email, res.StatusCode)
		}
		return cookie
	}
	home := func(cookie *http.Cookie) (map[string]any, string) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/home", nil, cookie)
		raw, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		var out map[string]any
		if res.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("home: %d %s", res.StatusCode, raw)
		}
		return out, string(raw)
	}

	// Live store state: two indexed sources in three chunks, one note link (seeded),
	// two of my OCR scans with one already saved as an expense receipt.
	// The daemon indexes the demo KB at start; let it finish so it does not add to these figures.
	kbWaitFor(t, 10*time.Second, "the start-up KB indexing", func() bool { return kbAllPublishedIndexed(rt) })
	rt.memERP.mu.Lock()
	rt.memERP.tables["knowledge_chunks"] = []erpwire.Row{
		{"id": "k1", "org_id": fixtureOrgID, "source_kind": "note", "source_id": "n1", "created_at": "2026-12-04T01:00:00Z"},
		{"id": "k2", "org_id": fixtureOrgID, "source_kind": "note", "source_id": "n1", "created_at": "2026-12-04T01:00:00Z"},
		{"id": "k3", "org_id": fixtureOrgID, "source_kind": "note", "source_id": "n2", "created_at": "2026-12-05T02:30:00Z"},
		{"id": "k4", "org_id": "other-org", "source_kind": "note", "source_id": "x", "created_at": "2026-12-06T00:00:00Z"},
	}
	scanA, scanB := uuid.NewString(), uuid.NewString()
	rt.memERP.tables["agent_ocr_results"] = []erpwire.Row{
		{"id": scanA, "org_id": fixtureOrgID, "user_id": fixtureUserID, "created_at": "2026-12-05T03:00:00Z"},
		{"id": scanB, "org_id": fixtureOrgID, "user_id": fixtureUserID, "created_at": "2026-12-05T03:10:00Z"},
	}
	rt.memERP.tables["expenses"] = append(rt.memERP.tables["expenses"], erpwire.Row{"id": "ex-ocr", "org_id": fixtureOrgID, "receipt_client_key": scanA})
	rt.memERP.mu.Unlock()
	// One phone paired with this workspace and one with another; the fixture's network_peers row is not a linked device.
	for _, org := range []string{fixtureOrgID, uuid.NewString()} {
		if err := rt.appendPairedDevice(t.Context(), pairedDeviceRecord{ID: uuid.NewString(), OrgID: org, Name: "iPhone", Platform: "ios"}); err != nil {
			t.Fatal(err)
		}
	}

	owner := login(fixtureEmail, "test-sovereign-pass-2026!")
	out, _ := home(owner)
	df, _ := out["data_factory"].(map[string]any)
	if df["documents"] != float64(2) || df["chunks"] != float64(3) || df["graph_links"] != float64(1) || df["last_ingest_at"] != "2026-12-05T02:30:00Z" {
		t.Fatalf("data factory: %v", df)
	}
	if out["ocr_pending"] != float64(1) {
		t.Fatalf("ocr pending: %v", out["ocr_pending"])
	}
	edge, _ := out["edge"].(map[string]any)
	if edge["this_device"] != "desktop" || edge["linked_devices"] != float64(1) {
		t.Fatalf("edge: %v", edge)
	}
	engine, _ := out["engine"].(map[string]any)
	if _, ok := engine["models"].([]any); !ok {
		t.Errorf("engine.models must be an array: %v", engine)
	}
	if engine["last_answer_ms"] != nil || engine["warm"] != false {
		t.Fatalf("engine before any answer: %v", engine)
	}
	sec, _ := out["security"].(map[string]any)
	egress, _ := sec["egress"].(string)
	if !strings.Contains(" local linked_mac remote_blocked ", " "+egress+" ") || sec["local_only"] != (egress != "remote_blocked") || sec["audit_log"] != true {
		t.Fatalf("security: %v", sec)
	}
	if _, ok := out["kb_history"].(bool); !ok {
		t.Fatalf("kb_history: %v", out["kb_history"])
	}
	if _, ok := out["admin"].(map[string]any); !ok {
		t.Fatalf("owner sees admin details: %v", out)
	}

	rt.recordAnswer(1234 * time.Millisecond)
	out, _ = home(owner)
	engine, _ = out["engine"].(map[string]any)
	if engine["last_answer_ms"] != float64(1234) || engine["warm"] != true {
		t.Fatalf("engine after an answer: %v", engine)
	}

	memberID := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id("Member-Pass-2026!")
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: memberID, Email: "staff@home.test", EncryptedPass: hash},
		fixtureMembership{UserID: memberID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member}, nil, nil)
	out, raw := home(login("staff@home.test", "Member-Pass-2026!"))
	if _, ok := out["admin"]; ok || strings.Contains(raw, "http://") || strings.Contains(raw, "https://") || strings.Contains(raw, "/Users/") {
		t.Fatalf("employee sees admin details: %s", raw)
	}
	if out["ocr_pending"] != float64(0) {
		t.Fatalf("employee sees another user's OCR queue: %v", out["ocr_pending"])
	}

	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/home", nil, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
}

// countingTx answers like erpcore on PostgreSQL: a total only when the select asks to count.
type countingTx struct{ err error }

func (tx countingTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	if tx.err != nil || !q.Count {
		return erpwire.Selection{}, tx.err
	}
	n := int64(7)
	return erpwire.Selection{Total: &n}, nil
}

func (countingTx) ReadRPC(context.Context, string, erpwire.Row) (json.RawMessage, error) {
	return nil, errors.New("unused")
}

// A Home count asks the store for its total, and a figure that cannot be read is logged once, by name only.
func TestHomeCountAsksForTotalAndWarnsOncePerSource(t *testing.T) {
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	if n, ok := countRows(t.Context(), countingTx{}, "home_count_ok", erpwire.Actor{}); !ok || n != 7 {
		t.Fatalf("count = %d %v, want 7 true", n, ok)
	}
	missing := countingTx{err: errors.New(`relation "public.home_count_missing" does not exist: row detail`)}
	for range 3 {
		if _, ok := countRows(t.Context(), missing, "home_count_missing", erpwire.Actor{}); ok {
			t.Fatal("a failed count must not become a figure")
		}
	}
	if got := logs.String(); strings.Count(got, "home_count_missing") != 1 || strings.Contains(got, "row detail") || strings.Contains(got, "home_count_ok") {
		t.Fatalf("warnings = %q, want one line naming only the missing table", got)
	}
}

func TestHomeEgress(t *testing.T) {
	t.Parallel()
	const mac = "https://mac.example.ts.net:3445"
	for _, c := range []struct {
		mobile                 bool
		origin, reason, linked string
		want                   string
	}{
		{false, "http://127.0.0.1:8081", "", "", "local"},
		{false, "", "", "", "local"}, // managed direct MLX not started yet
		{false, "", "non_loopback_origin_refused", "", "remote_blocked"},
		{false, "https://api.example.com", "", "", "remote_blocked"},
		{true, mac, "", mac, "linked_mac"},
		{true, "", "ai_via_org_server", mac, "remote_blocked"},
		{true, "https://other.example.ts.net", "", mac, "remote_blocked"},
	} {
		if got := homeEgress(c.mobile, c.origin, c.reason, c.linked); got != c.want {
			t.Errorf("homeEgress(%v, %q, %q) = %s, want %s", c.mobile, c.origin, c.reason, got, c.want)
		}
	}
}
