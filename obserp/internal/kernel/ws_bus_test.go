package kernel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/gorilla/websocket"
)

func dialWSWithAuth(t *testing.T, tsURL, origin, orgID, userID string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(tsURL, "http") + "/ws?org=" + orgID + "&user=" + userID
	hdr := http.Header{}
	if origin != "" {
		hdr.Set("Origin", origin)
		hdr.Set("Sec-Fetch-Site", "same-origin")
	}
	return websocket.DefaultDialer.Dial(wsURL, hdr)
}

func TestWSBusTenantIsolationOriginGuardAndPGNotify(t *testing.T) {
	const (
		orgA  = "11111111-1111-4111-8111-111111111111"
		orgB  = "22222222-2222-4222-8222-222222222222"
		user1 = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		user2 = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		recID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	)

	var srv *Server
	bus := NewWSBus(WSBusOptions{
		CheckOrigin: func(r *http.Request) bool {
			return srv.CheckOrigin(r)
		},
		Authenticate: func(r *http.Request) (string, string, error) {
			org := r.URL.Query().Get("org")
			user := r.URL.Query().Get("user")
			if org == "" || user == "" {
				return "", "", erpwire.ErrUnauthenticated
			}
			return org, user, nil
		},
	})
	defer bus.Close()

	var err error
	srv, err = NewServer(Config{
		AllowedHosts: []string{"127.0.0.1"},
		WSBus:        bus,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. Cross-site WebSocket Hijack (CSWSH) with evil Origin -> 403.
	if badConn, resp, dialErr := dialWSWithAuth(t, ts.URL, "https://evil.attacker.com", orgA, user1); dialErr == nil {
		_ = badConn.Close()
		t.Fatal("cross-origin WebSocket upgrade unexpectedly succeeded")
	} else if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin WS returned %d, want 403", resp.StatusCode)
	}

	// 2. Missing Origin -> 403.
	if badConn, resp, dialErr := dialWSWithAuth(t, ts.URL, "", orgA, user1); dialErr == nil {
		_ = badConn.Close()
		t.Fatal("originless WebSocket upgrade unexpectedly succeeded")
	} else if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("originless WS returned %d, want 403", resp.StatusCode)
	}

	// 3. Unauthenticated WS -> 401.
	if badConn, resp, dialErr := dialWSWithAuth(t, ts.URL, ts.URL, "", ""); dialErr == nil {
		_ = badConn.Close()
		t.Fatal("unauthenticated WebSocket upgrade unexpectedly succeeded")
	} else if resp != nil && resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated WS returned %d, want 401", resp.StatusCode)
	}

	// 4. Connect User1 in OrgA, User2 in OrgA, and User1 in OrgB.
	connA1, _, err := dialWSWithAuth(t, ts.URL, ts.URL, orgA, user1)
	if err != nil {
		t.Fatalf("dial orgA/user1 failed: %v", err)
	}
	defer connA1.Close()

	connA2, _, err := dialWSWithAuth(t, ts.URL, ts.URL, orgA, user2)
	if err != nil {
		t.Fatalf("dial orgA/user2 failed: %v", err)
	}
	defer connA2.Close()

	connB1, _, err := dialWSWithAuth(t, ts.URL, ts.URL, orgB, user1)
	if err != nil {
		t.Fatalf("dial orgB/user1 failed: %v", err)
	}
	defer connB1.Close()

	// 5. Postgres LISTEN/NOTIFY org-wide event (`chat_messages`) pushes to OrgA only.
	t0 := time.Now()
	delivered, err := bus.HandlePGNotification(`{"org_id":"` + orgA + `","table":"chat_messages","op":"INSERT","id":"` + recID + `"}`)
	if err != nil || delivered != 2 {
		t.Fatalf("HandlePGNotification delivered=%d err=%v, want 2/nil", delivered, err)
	}

	_ = connA1.SetReadDeadline(time.Now().Add(time.Second))
	_, msgA1, err := connA1.ReadMessage()
	if err != nil {
		t.Fatalf("connA1 failed to read event: %v", err)
	}
	if elapsed := time.Since(t0); elapsed > 50*time.Millisecond {
		t.Fatalf("WS fanout too slow: %v", elapsed)
	}
	var gotEvt Event
	if err := json.Unmarshal(msgA1, &gotEvt); err != nil {
		t.Fatalf("invalid WS JSON frame: %v", err)
	}
	if gotEvt.Channel != "db.chat_messages" || gotEvt.OrgID != orgA || gotEvt.Op != "INSERT" || gotEvt.RecordID != recID {
		t.Fatalf("unexpected WS event: %+v", gotEvt)
	}

	_ = connA2.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := connA2.ReadMessage(); err != nil {
		t.Fatalf("connA2 failed to read org event: %v", err)
	}

	// OrgB MUST receive zero frames for OrgA events.
	_ = connB1.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, leaked, err := connB1.ReadMessage(); err == nil {
		t.Fatalf("tenant isolation breach: orgB received orgA frame: %s", leaked)
	}

	// 6. User-targeted AI stream + notifications push ONLY to target user1 in orgA.
	if n := bus.PublishAIStream(orgA, user1, json.RawMessage(`{"delta":"สวัสดี"}`)); n != 1 {
		t.Fatalf("PublishAIStream delivered=%d, want 1", n)
	}
	_ = connA1.SetReadDeadline(time.Now().Add(time.Second))
	if _, frame, err := connA1.ReadMessage(); err != nil || !strings.Contains(string(frame), "ai.stream") {
		t.Fatalf("connA1 missed AI stream frame: %v %s", err, frame)
	}
	_ = connA2.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, leaked, err := connA2.ReadMessage(); err == nil {
		t.Fatalf("user isolation breach: user2 received user1 AI stream: %s", leaked)
	}

	// 7. Reject unallowlisted tables / malformed PG NOTIFY payloads and invalid channels.
	for _, bad := range []string{
		`{"org_id":"` + orgA + `","table":"auth_users","op":"SELECT"}`,
		`{"org_id":"not-a-uuid","table":"notifications","op":"INSERT"}`,
		`{"org_id":"` + orgA + `","table":"notifications","op":"DROP"}`,
		`{bad`,
	} {
		if _, err := bus.HandlePGNotification(bad); err == nil {
			t.Fatalf("accepted invalid pg_notify payload: %s", bad)
		}
	}
	if err := bus.ListenPostgres(context.Background(), nil, "bad; DROP TABLE"); err == nil {
		t.Fatal("accepted invalid LISTEN channel name")
	}
}
