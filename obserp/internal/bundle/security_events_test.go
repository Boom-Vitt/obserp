package bundle

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// No test in this package may reach a database through the sign-in gateway.
func init() { recordLoginEvent = func(string, string, string, string, string) {} }

type loginEvent struct{ event, identity, scope, ip, userAgent string }

func captureLoginEvents(t *testing.T) *[]loginEvent {
	t.Helper()
	events := &[]loginEvent{}
	previous := recordLoginEvent
	recordLoginEvent = func(event, identity, scope, ip, userAgent string) {
		*events = append(*events, loginEvent{event, identity, scope, ip, userAgent})
	}
	t.Cleanup(func() { recordLoginEvent = previous })
	return events
}

func TestSignInGatewayRecordsOneEventPerFailureAndLockout(t *testing.T) {
	events := captureLoginEvents(t)
	const password = "FAKE-PASSWORD-0001"
	proxy := limitPasswordLogins(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Test-Success") == "1" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(400)
	}))
	login := func(success bool) int {
		r := httptest.NewRequest("POST", "http://launcher/auth/v1/token?grant_type=password",
			strings.NewReader(`{"email":"Fake.User@example.test","password":"`+password+`"}`))
		r.RemoteAddr = "198.51.100.20:1234"
		r.Header.Set("User-Agent", "Example Browser 1.0")
		r.Header.Set("Authorization", "Bearer FAKE-TOKEN-0001")
		if success {
			r.Header.Set("Test-Success", "1")
		}
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, r)
		return w.Code
	}
	if login(true) != 200 || len(*events) != 0 {
		t.Fatalf("a successful sign-in is recorded by the database, not the gateway: %#v", *events)
	}
	if login(false) != 400 || len(*events) != 1 {
		t.Fatalf("a failed sign-in must record exactly one event: %#v", *events)
	}
	first := (*events)[0]
	if first.event != "sign_in_failed" || first.identity != "email:fake.user@example.test" || first.scope != "account" ||
		first.ip != "198.51.100.20" || first.userAgent != "Example Browser 1.0" {
		t.Fatalf("unexpected failure event: %#v", first)
	}
	for i := 1; i < accountFailureLimit; i++ {
		login(false)
	}
	if len(*events) != accountFailureLimit {
		t.Fatalf("each failure records one event: %d", len(*events))
	}
	for i := 0; i < 3; i++ {
		if login(true) != 429 {
			t.Fatal("account should be locked")
		}
	}
	if len(*events) != accountFailureLimit+1 {
		t.Fatalf("a lockout must record exactly one event per window: %#v", (*events)[accountFailureLimit:])
	}
	if last := (*events)[accountFailureLimit]; last.event != "lockout" || last.scope != "account" {
		t.Fatalf("unexpected lockout event: %#v", last)
	}
	if all := fmt.Sprintf("%#v", *events); strings.Contains(all, password) || strings.Contains(all, "FAKE-TOKEN-0001") {
		t.Fatal("a password or token reached the security event")
	}
}

func TestSecurityEventSQLCannotBeBrokenByInput(t *testing.T) {
	hostile := `x'); drop table public.security_events; --`
	if encoded := sqlText(hostile); strings.ContainsAny(strings.TrimSuffix(strings.TrimPrefix(encoded, "convert_from(decode('"), "','hex'),'utf8')"), `';- `) {
		t.Fatalf("untrusted text must be hex encoded: %s", encoded)
	}
	sql, err := operatorAllowlistSQL("11111111-1111-4111-8111-111111111111,22222222-2222-4222-8222-222222222222")
	if err != nil || sql != "select public.sync_operator_allowlist(array['11111111-1111-4111-8111-111111111111','22222222-2222-4222-8222-222222222222']::uuid[])" {
		t.Fatalf("unexpected allowlist statement: %q %v", sql, err)
	}
	if sql, err = operatorAllowlistSQL(""); err != nil || sql != "select public.sync_operator_allowlist(array[]::uuid[])" {
		t.Fatalf("an empty allowlist must still be reported: %q %v", sql, err)
	}
	if _, err = operatorAllowlistSQL(hostile); err == nil {
		t.Fatal("a value that is not a UUID must be refused")
	}
}
