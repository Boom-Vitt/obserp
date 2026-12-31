package workpush

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSendHTTPOutcomes(t *testing.T) {
	configureTestSender(t)
	s, err := FromEnv()
	if err != nil || s == nil {
		t.Fatal("expected enabled test sender")
	}
	token := strings.Repeat("a", 64)
	const badDevice = `{"reason":"BadDeviceToken"}`
	for _, tc := range []struct {
		name       string
		status     int
		body, want string
	}{
		{"accepted", 200, "", "delivered"},
		{"unregistered", 410, `{"reason":"Unregistered","timestamp":1234}`, "invalid_device"},
		{"expired device", 410, `{"reason":"ExpiredToken"}`, "invalid_device"},
		{"gone without body", 410, "", "invalid_device"},
		{"bad token", 400, badDevice, "invalid_device"},
		{"wrong device topic", 400, `{"reason":"DeviceTokenNotForTopic"}`, "invalid_device"},
		{"permanent redirect", 301, "", "retry"},
		{"temporary redirect", 307, "", "retry"},
		{"bad topic", 400, `{"reason":"BadTopic","detail":"private-body"}`, "retry"},
		{"unknown reason", 400, `{"reason":"private-body"}`, "retry"},
		{"malformed", 400, badDevice + "private-body", "retry"},
		{"oversized", 400, `{"reason":"BadDeviceToken","detail":"` + strings.Repeat("x", 8192) + `"}`, "retry"},
		{"provider token", 403, `{"reason":"ExpiredProviderToken"}`, "retry"},
		{"invalid provider", 403, `{"reason":"InvalidProviderToken"}`, "retry"},
		{"provider rate limit", 429, `{"reason":"TooManyProviderTokenUpdates"}`, "retry"},
		{"throttled", 429, `{"reason":"TooManyRequests"}`, "retry"},
		{"internal error", 500, badDevice, "retry"},
		{"unavailable", 503, `{"reason":"ServiceUnavailable"}`, "retry"},
		{"transport failure", 0, "", "retry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			body := strings.NewReader(tc.body)
			s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("unexpected redirect or automatic retry")
				}
				defer r.Body.Close()
				if tc.status == 0 {
					return nil, errors.New("private-transport " + r.URL.String() + " " + r.Header.Get("Authorization"))
				}
				header := http.Header{"Apns-Id": {"private-header"}}
				if tc.status == 301 || tc.status == 307 {
					header.Set("Location", "https://redirect.invalid/private-location")
				}
				return &http.Response{
					StatusCode: tc.status, ProtoMajor: 2, Header: header,
					Body: io.NopCloser(body), ContentLength: -1, Request: r,
				}, nil
			})
			got, err := s.Send(t.Context(), token, "th", "work_assigned")
			if calls != 1 || got != tc.want || (err != nil) != (tc.want == "retry") {
				t.Fatalf("got %d calls, outcome %q, error present %t, want one call and %q", calls, got, err != nil, tc.want)
			}
			if n := len(tc.body) - body.Len(); n > 4096 {
				t.Errorf("read %d response bytes, limit 4096", n)
			}
			if err != nil {
				for _, secret := range []string{token, "private-", "bearer ", "eyJ", "ABCDE12345", "TEAM123456"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatal("error leaked request or provider details")
					}
				}
			}
		})
	}
}

func TestSendTimeout(t *testing.T) {
	s, _ := newTestSender(t, "sandbox")
	s.client.Timeout = 50 * time.Millisecond
	s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("missing request deadline")
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	token := strings.Repeat("a", 64)
	out, err := s.Send(t.Context(), token, "th", "work_late")
	if out != "retry" || err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("expected a redacted timeout")
	}
}

func TestSendCancellation(t *testing.T) {
	configureTestSender(t)
	s, err := FromEnv()
	if err != nil || s == nil {
		t.Fatal("expected enabled test sender")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		calls++
		cancel()
		if !errors.Is(r.Context().Err(), context.Canceled) {
			t.Fatal("request ignored caller cancellation")
		}
		return nil, r.Context().Err()
	})
	token := strings.Repeat("a", 64)
	got, err := s.Send(ctx, token, "th", "work_assigned")
	if calls != 1 || got != "retry" || err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("expected a single canceled request and a redacted retry error")
	}
}
