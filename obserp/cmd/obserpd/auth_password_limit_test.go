package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/jackc/pgx/v5"
)

// The verifier is an outcome only. No transport, credentials, or database.
func TestNativePasswordBudget(t *testing.T) {
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	var events []string
	h := &authHandlers{
		passwords: bundle.NewPasswordLimiter(clock),
		recordLogin: func(event, identity, scope, ip string) {
			events = append(events, strings.Join([]string{event, identity, scope, ip}, " "))
		},
	}
	r := &http.Request{RemoteAddr: "192.0.2.1:1234", Header: http.Header{}}
	r.Header.Set("X-Forwarded-For", "192.0.2.99")
	r.Header.Set("X-BBN-Client-IP", "192.0.2.98")
	checked := 0
	check := func(email string, outcome error) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		ok := h.checkPassword(w, r, email, func() error { checked++; return outcome })
		if ok != (w.Code == 200) {
			t.Fatalf("unexpected admission for status %d", w.Code)
		}
		return w
	}
	const name = "staff@example.invalid"
	wrong := nativeauth.ErrInvalidCredentials
	for range 4 {
		if w := check(name, wrong); w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	if w := check(name, errors.New("mock unavailable")); w.Code != 500 {
		t.Fatal("outage should remain an internal error")
	}
	if w := check(" Staff@Example.Invalid ", nativeauth.ErrUserBanned); w.Code != 401 || w.Body.String() != "{\"error\":\"invalid_credentials\"}\n" {
		t.Fatal("suspension must not disclose account existence")
	}
	if len(events) != 5 || events[4] != "sign_in_failed email:staff@example.invalid account 192.0.2.1" {
		t.Fatalf("unexpected audit %v", events)
	}
	now = now.Add(898*time.Second + 600*time.Millisecond)
	r.RemoteAddr = "[2001:db8::2]:2222"
	for range 2 {
		w := check(name, nil)
		if w.Code != 429 || w.Header().Get("Retry-After") != "2" || !strings.Contains(w.Body.String(), `"retry_after":2`) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("retry metadata %v %s", w.Header(), w.Body.String())
		}
	}
	if checked != 6 || len(events) != 6 || events[5] != "lockout email:staff@example.invalid account 2001:db8::2" {
		t.Fatal("locked attempts must skip verification and report once")
	}
	r.RemoteAddr = "192.0.2.1:3333"
	if check("other@example.invalid", nil).Code != 200 {
		t.Fatal("another account blocked")
	}
	now = now.Add(1400 * time.Millisecond)
	if check(name, nil).Code != 200 {
		t.Fatal("still blocked at expiry")
	}
}

func TestNativePasswordSuccessAndNeutralOutcomes(t *testing.T) {
	var events int
	h := &authHandlers{
		passwords:   bundle.NewPasswordLimiter(func() time.Time { return time.Unix(1000, 0) }),
		recordLogin: func(string, string, string, string) { events++ },
	}
	r := &http.Request{RemoteAddr: "192.0.2.2:2222"}
	check := func(result error, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.checkPassword(w, r, "example", func() error { return result })
		if w.Code != want {
			t.Fatalf("status %d, want %d", w.Code, want)
		}
	}
	for range 4 {
		check(nativeauth.ErrInvalidCredentials, 401)
	}
	check(erpwire.ErrAuthUnavailable, 503)
	check(nativeauth.ErrSessionRevoked, 401)
	check(erpwire.ErrBadArguments, 422)
	check(nil, 200)
	for range 5 {
		check(nativeauth.ErrInvalidCredentials, 401)
	}
	check(nil, 429)
	if events != 10 {
		t.Fatalf("want 9 refusals and 1 lockout, got %d", events)
	}
}

func TestNativePasswordIPAndRestart(t *testing.T) {
	clock := func() time.Time { return time.Unix(1000, 0) }
	var failures, locks int
	h := &authHandlers{
		passwords: bundle.NewPasswordLimiter(clock),
		recordLogin: func(event, _, scope, _ string) {
			if event == "lockout" && scope == "ip" {
				locks++
			} else if event == "sign_in_failed" {
				failures++
			}
		},
	}
	r := &http.Request{Header: http.Header{}}
	for i := range 50 {
		r.RemoteAddr = fmt.Sprintf("[::ffff:192.0.2.3]:%d", 2000+i)
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", i))
		w := httptest.NewRecorder()
		h.checkPassword(w, r, fmt.Sprintf("dummy%d", i), func() error { return nativeauth.ErrInvalidCredentials })
		if w.Code != 401 {
			t.Fatal(w.Code)
		}
		if i == 45 && !h.checkPassword(httptest.NewRecorder(), r, "other", func() error { return nil }) {
			t.Fatal("early refusal")
		}
	}
	r.RemoteAddr = "192.0.2.3:3456"
	w := httptest.NewRecorder()
	h.checkPassword(w, r, "dummy", func() error { t.Fatal("IP lock missed"); return nil })
	if w.Code != 429 || w.Header().Get("Retry-After") != "900" || failures != 50 || locks != 1 {
		t.Fatal(w.Code, failures, locks)
	}
	h.passwords = bundle.NewPasswordLimiter(clock)
	if !h.checkPassword(httptest.NewRecorder(), r, "dummy", func() error { return nil }) {
		t.Fatal("budget should be local to one runtime")
	}
}

func TestNativePasswordReservations(t *testing.T) {
	h := &authHandlers{
		passwords:   bundle.NewPasswordLimiter(func() time.Time { return time.Unix(1000, 0) }),
		recordLogin: func(string, string, string, string) {},
	}
	r := &http.Request{RemoteAddr: "192.0.2.2:1234"}
	var entered, finished sync.WaitGroup
	release := make(chan struct{})
	for range 5 {
		entered.Add(1)
		finished.Go(func() {
			h.checkPassword(httptest.NewRecorder(), r, "dummy", func() error {
				entered.Done()
				<-release
				return nativeauth.ErrInvalidCredentials
			})
		})
	}
	entered.Wait()
	w := httptest.NewRecorder()
	h.checkPassword(w, r, "dummy", func() error { t.Error("pending attempts ignored"); return nil })
	close(release)
	finished.Wait()
	if w.Code != 429 {
		t.Fatal(w.Code)
	}
}

func TestNativePasswordOverlappingLimits(t *testing.T) {
	var locks []string
	h := &authHandlers{
		passwords: bundle.NewPasswordLimiter(func() time.Time { return time.Unix(1000, 0) }),
		recordLogin: func(event, _, scope, _ string) {
			if event == "lockout" {
				locks = append(locks, scope)
			}
		},
	}
	r := &http.Request{RemoteAddr: "192.0.2.3:1234"}
	for i := range 50 {
		name := fmt.Sprintf("dummy%d", i)
		if i >= 45 {
			name = "combined"
		}
		w := httptest.NewRecorder()
		h.checkPassword(w, r, name, func() error { return nativeauth.ErrInvalidCredentials })
		if w.Code != 401 {
			t.Fatal("refused before the combined threshold")
		}
	}
	for _, name := range []string{"combined", "combined", "other"} {
		w := httptest.NewRecorder()
		h.checkPassword(w, r, name, func() error { t.Fatal("unexpected verification"); return nil })
		if w.Code != 429 || strings.Join(locks, ",") != "account,ip" {
			t.Fatalf("both scopes must be reported exactly once on the first refusal, got %v", locks)
		}
	}
}

func TestNativePasswordPendingCooldown(t *testing.T) {
	for _, tc := range []struct{ limit, result int }{{5, 200}, {5, 401}, {50, 200}, {50, 401}} {
		locks := 0
		h := &authHandlers{
			passwords:   bundle.NewPasswordLimiter(func() time.Time { return time.Unix(1000, 0) }),
			recordLogin: func(string, string, string, string) { locks++ },
		}
		r := &http.Request{RemoteAddr: "192.0.2.1:5555"}
		var pending []func(int)
		for i := range tc.limit {
			identity := "email:dummy"
			if tc.limit == 50 {
				identity = fmt.Sprintf("email:other%d", i)
			}
			finish, _, _ := h.passwords.Begin(identity, "192.0.2.1")
			pending = append(pending, finish)
		}
		check := func(status int, retry string, events int) {
			t.Helper()
			w := httptest.NewRecorder()
			h.checkPassword(w, r, "dummy", func() error { return nil })
			if w.Code != status || w.Header().Get("Retry-After") != retry || locks != events {
				t.Fatalf("limit %d result %d, got status=%d retry=%s events=%d", tc.limit, tc.result, w.Code, w.Header().Get("Retry-After"), locks)
			}
		}
		check(429, "1", 0)
		for _, finish := range pending {
			finish(tc.result)
		}
		if tc.result == 200 {
			check(200, "", 0)
		} else {
			check(429, "900", 1)
			check(429, "900", 1)
		}
	}
}

type auditBoolRow struct {
	value bool
	err   error
}

func (row auditBoolRow) Scan(dst ...any) error {
	*dst[0].(*bool) = row.value
	return row.err
}

func TestNativePasswordAuditPermissions(t *testing.T) {
	for _, outcome := range []string{"stored", "denied", "permission_error", "write_error"} {
		t.Run(outcome, func(t *testing.T) {
			var out strings.Builder
			defer log.SetOutput(log.Writer())
			log.SetOutput(&out)
			const name = "email:dummy@example.invalid"
			const ip = "192.0.2.4"
			calls := 0
			query := func(ctx context.Context, sql string, args ...any) pgx.Row {
				calls++
				if _, bounded := ctx.Deadline(); !bounded {
					t.Fatal("audit query must have a deadline")
				}
				if calls == 1 {
					if !strings.Contains(sql, "has_function_privilege") || len(args) != 0 {
						t.Fatal("lookup data sent before permission check")
					}
					return auditBoolRow{value: outcome != "denied", err: mockAuditError(outcome == "permission_error")}
				}
				if sql != "select public.record_login_event($1,$2,$3,$4,null) is not null" || len(args) != 4 ||
					args[0] != "lockout" || args[1] != name || args[2] != "account" || args[3] != ip {
					t.Fatal("unexpected audit statement or parameters")
				}
				return auditBoolRow{value: true, err: mockAuditError(outcome == "write_error")}
			}
			loginRecorder(query)("lockout", name, "account", ip)
			want := 2
			if outcome == "denied" || outcome == "permission_error" {
				want = 1
			}
			if calls != want || strings.Contains(out.String(), "dummy") || strings.Contains(out.String(), ip) ||
				strings.Contains(out.String(), "event=lockout scope=account audit=log_only") != (outcome != "stored") {
				t.Fatalf("unexpected audit or unsafe fallback (%d queries)", calls)
			}
		})
	}
}

func mockAuditError(fail bool) error {
	if fail {
		return errors.New("dummy details must not be logged")
	}
	return nil
}

func TestNativePasswordAuditFallback(t *testing.T) {
	var out strings.Builder
	defer log.SetOutput(log.Writer())
	log.SetOutput(&out)
	loginRecorder(nil)("sign_in_failed", "email:dummy@example.invalid", "account", "192.0.2.6")
	if got := out.String(); !strings.Contains(got, "event=sign_in_failed scope=account audit=log_only") ||
		strings.Contains(got, "dummy") || strings.Contains(got, "192.0.2") {
		t.Fatal("fallback must retain the event without the identifier or address")
	}
}

func TestMobileLinkRateLimit(t *testing.T) {
	for _, header := range []string{"72", ""} {
		resp := &http.Response{StatusCode: 429, Header: http.Header{}}
		resp.Header.Set("Retry-After", header)
		resp.Header.Set("X-Internal", "ignored")
		w := httptest.NewRecorder()
		if !mobileLinkRateLimited(w, resp, map[string]any{"retry_after": float64(72), "detail": "ignored"}) ||
			w.Code != 429 || w.Header().Get("Retry-After") != "72" || w.Header().Get("X-Internal") != "" ||
			w.Body.String() != "{\"error\":\"too_many_attempts\",\"retry_after\":72}\n" {
			t.Fatalf("bad retry response %v %s", w.Header(), w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	if mobileLinkRateLimited(w, &http.Response{StatusCode: 401}, nil) {
		t.Fatal("ordinary failure treated as a lockout")
	}
	resp := &http.Response{StatusCode: 429, Header: http.Header{}}
	resp.Header.Set("Retry-After", "9999999999999999999999999")
	if !mobileLinkRateLimited(w, resp, nil) || w.Code != 429 || w.Header().Get("Retry-After") != "" {
		t.Fatal("invalid delay must leave a generic cooldown")
	}
}
