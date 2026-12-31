package bundle

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOTPVerificationFailuresCannotBeResetByNewChallenges(t *testing.T) {
	previous := recordMFAEvent
	defer func() { recordMFAEvent = previous }()
	events := []loginEvent{}
	recordMFAEvent = func(factor, event, scope, ip, ua string) {
		events = append(events, loginEvent{event, factor, scope, ip, ua})
	}
	calls := 0
	proxy := limitOTPVerifications(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.HasSuffix(r.URL.Path, "challenge") {
			w.WriteHeader(200)
		} else {
			w.WriteHeader(422)
		}
	}))
	request := func(factor, operation, ip string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://example.invalid/auth/v1/factors/"+factor+"/"+operation, strings.NewReader(`{"code":"123456","challenge_id":"synthetic"}`))
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, r)
		return w
	}
	factor := "11111111-1111-4111-8111-111111111111"
	for i := 0; i < accountFailureLimit; i++ {
		if request(factor, "verify", "198.51.100.1").Code != 422 {
			t.Fatal("verification refused early")
		}
	}
	if request(factor, "challenge", "198.51.100.1").Code != 200 {
		t.Fatal("challenge should use provider's admission")
	}
	before := calls
	for i := 0; i < 3; i++ {
		w := request(factor, "verify", "198.51.100.2")
		if w.Code != 429 || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `"code":"rate_limited"`) {
			t.Fatal("missing shared lockout response")
		}
	}
	if calls != before || len(events) != accountFailureLimit+1 || events[len(events)-1].event != "lockout" {
		t.Fatalf("lockout must precede upstream and log once: %#v", events)
	}
	if request("22222222-2222-4222-8222-222222222222", "verify", "198.51.100.2").Code != 422 {
		t.Fatal("another factor should retain its own bucket")
	}
	for _, event := range events {
		if strings.Contains(event.identity, "123456") {
			t.Fatal("OTP leaked into event")
		}
	}
}

func TestOTPTransportFailuresDoNotLockAccount(t *testing.T) {
	previous := recordMFAEvent
	defer func() { recordMFAEvent = previous }()
	events := 0
	recordMFAEvent = func(string, string, string, string, string) { events++ }
	proxy := limitOTPVerifications(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	for i := 0; i < accountFailureLimit+2; i++ {
		r := httptest.NewRequest("POST", "http://example.invalid/auth/v1/factors/11111111-1111-4111-8111-111111111111/verify", nil)
		r.RemoteAddr = "198.51.100.5:1234"
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, r)
		if w.Code != 503 {
			t.Fatal("transport errors consumed code attempts")
		}
	}
	if events != 0 {
		t.Fatal("transport errors must not record credential failures")
	}
}

func TestOTPIPBudgetSpansFactorsAndSurvivesSuccess(t *testing.T) {
	previous := recordMFAEvent
	defer func() { recordMFAEvent = previous }()
	recordMFAEvent = func(string, string, string, string, string) {}
	status := http.StatusBadRequest
	proxy := limitOTPVerifications(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
	attempt := func(factor string) int {
		r := httptest.NewRequest("POST", "http://example.invalid/auth/v1/factors/"+factor+"/verify", nil)
		r.RemoteAddr = "198.51.100.22:1234"
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, r)
		return w.Code
	}
	factor := "11111111-1111-4111-8111-111111111111"
	for i := 0; i < accountFailureLimit-1; i++ {
		if attempt(factor) != 400 {
			t.Fatal("factor blocked early")
		}
	}
	status = 200
	if attempt(factor) != 200 {
		t.Fatal("permitted successful verification refused")
	}
	status = 400
	for i := 0; i < ipFailureLimit-(accountFailureLimit-1); i++ {
		if attempt(fmt.Sprintf("22222222-2222-4222-8222-%012d", i)) != 400 {
			t.Fatal("IP budget was exhausted before its threshold")
		}
	}
	if attempt("33333333-3333-4333-8333-333333333333") != 429 {
		t.Fatal("varying factors bypassed IP budget")
	}
}
