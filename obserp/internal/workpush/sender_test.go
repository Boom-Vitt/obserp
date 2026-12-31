package workpush

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func newTestSender(t *testing.T, environment string) (*Sender, *ecdsa.PublicKey) {
	t.Helper()
	key := configureTestSender(t)
	t.Setenv("APNS_ENVIRONMENT", environment)
	t.Setenv("APNS_ENDPOINT", "https://custom.invalid")
	s, err := FromEnv()
	if err != nil || s == nil {
		t.Fatal("failed to construct sender")
	}
	return s, &key.PublicKey
}

func checkJWT(t *testing.T, auth string, key *ecdsa.PublicKey, now time.Time) {
	t.Helper()
	raw, ok := strings.CutPrefix(auth, "bearer ")
	parts := strings.Split(raw, ".")
	if !ok || len(parts) != 3 {
		t.Fatal("expected bearer JWT")
	}
	decode := func(part string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(part)
		if err != nil {
			t.Fatal("bad JWT encoding")
		}
		return b
	}
	var header struct{ Alg, Kid string }
	var claims struct {
		Iss string
		Iat int64
	}
	if json.Unmarshal(decode(parts[0]), &header) != nil || header.Alg != "ES256" || header.Kid != "ABCDE12345" ||
		json.Unmarshal(decode(parts[1]), &claims) != nil || claims.Iss != "TEAM123456" || claims.Iat != now.Unix() {
		t.Fatal("incorrect provider token header or claims")
	}
	sig := decode(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("invalid ES256 provider signature")
	}
}

func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, ProtoMajor: 2, Body: io.NopCloser(strings.NewReader(body))}
}

func TestNotificationRequests(t *testing.T) {
	for env, host := range map[string]string{
		"sandbox": "api.sandbox.push.apple.com", "production": "api.push.apple.com",
	} {
		t.Run(env, func(t *testing.T) {
			s, pub := newTestSender(t, env)
			if s.Environment() != env {
				t.Fatal("registration environment must match the selected endpoint")
			}
			tr, ok := s.client.Transport.(*http.Transport)
			if !ok || tr.Proxy != nil || tr.Protocols == nil || !tr.Protocols.HTTP2() || tr.Protocols.HTTP1() ||
				tr.Protocols.UnencryptedHTTP2() || tr.TLSClientConfig != nil && tr.TLSClientConfig.InsecureSkipVerify {
				t.Fatal("expected verified HTTP/2 over TLS without an environment proxy")
			}
			if s.client.Timeout <= 0 || s.client.Timeout > 10*time.Second {
				t.Fatal("missing bounded timeout")
			}
			now := time.Unix(1800000000, 0)
			s.now = func() time.Time { return now }
			got := 0
			var auth, device, message string
			s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				got++
				defer r.Body.Close()
				if r.Method != http.MethodPost || r.URL.String() != "https://"+host+"/3/device/"+device {
					t.Fatal("unexpected APNs destination")
				}
				for k, want := range map[string]string{
					"apns-topic": "org.boombignose.bbnMobile.app", "apns-push-type": "alert",
					"apns-expiration": "0", "apns-priority": "10", "Content-Type": "application/json",
				} {
					if r.Header.Get(k) != want {
						t.Error("unexpected notification header")
					}
				}
				if auth == "" {
					auth = r.Header.Get("Authorization")
					checkJWT(t, auth, pub, now)
				} else if r.Header.Get("Authorization") != auth {
					t.Error("provider token was not reused")
				}
				b, err := io.ReadAll(r.Body)
				var payload map[string]map[string]string
				if err != nil || len(b) > 4096 || json.Unmarshal(b, &payload) != nil || len(payload) != 1 ||
					len(payload["aps"]) != 2 || payload["aps"]["alert"] != message || payload["aps"]["sound"] != "default" {
					t.Fatal("payload must contain only the expected generic alert and sound")
				}
				return response(200, ""), nil
			})
			for _, tc := range []struct{ event, th, en string }{
				{"work_queued", "มีงานใหม่ในคิว", "New work is in the queue."},
				{"work_assigned", "มีงานใหม่มอบหมายให้คุณ", "You have a new assignment."},
				{"work_late", "มีงานเกินกำหนด", "A task is overdue."},
				{"work_moved", "มีการส่งต่องาน", "A task has been handed off."},
				{"work_cancelled", "มีการยกเลิกงาน", "A task was cancelled."},
				{"work_approval_requested", "มีงานรออนุมัติ", "A task needs approval."},
			} {
				for lang, text := range map[string]string{"th": tc.th, "en": tc.en} {
					message = text
					device = strings.Repeat("af", 32)
					if lang == "en" {
						device = strings.Repeat("d3", 100)
					}
					if outcome, err := s.Send(t.Context(), device, lang, tc.event); outcome != "delivered" || err != nil {
						t.Fatal("expected successful delivery")
					}
				}
			}
			if got != 12 {
				t.Fatal("expected one request per event and language")
			}
		})
	}
}

func TestAPNsRequiresNegotiatedHTTP2(t *testing.T) {
	s, _ := newTestSender(t, "production")
	config := s.client.Transport.(*http.Transport).TLSClientConfig
	if config == nil || config.VerifyConnection == nil {
		t.Fatal("missing ALPN check before transmitting a notification")
	}
	for _, alpn := range []string{"", "http/1.1", "h2"} {
		err := config.VerifyConnection(tls.ConnectionState{NegotiatedProtocol: alpn})
		if (err == nil) != (alpn == "h2") {
			t.Fatal("expected the connection to require h2")
		}
	}
}

func TestLocalRejection(t *testing.T) {
	s, _ := newTestSender(t, "sandbox")
	s.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("rejected input must not reach the network")
		return nil, nil
	})
	valid := strings.Repeat("b", 64)
	for _, tc := range []struct{ token, lang, event string }{
		{valid, "th", "work_queued-private-data"}, {valid, "en", "chat_message"}, {valid, "th", "approval_requested"},
		{valid, "fr", "work_queued"}, {valid, "", "work_queued"}, {"", "en", "work_queued"},
		{valid[:62], "th", "work_late"}, {valid + "a", "th", "work_late"}, {valid + "/a", "th", "work_late"},
		{strings.ToUpper(valid), "th", "work_late"}, {strings.Repeat("a", 202), "th", "work_late"},
	} {
		out, err := s.Send(t.Context(), tc.token, tc.lang, tc.event)
		if out != "retry" || err == nil || strings.Contains(err.Error(), "private-data") || strings.Contains(err.Error(), valid) {
			t.Fatal("expected a redacted rejection")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, err := s.Send(ctx, valid, "th", "work_moved"); out != "retry" || err == nil {
		t.Fatal("cancelled before send")
	}
}

func TestTokenRotation(t *testing.T) {
	s, pub := newTestSender(t, "sandbox")
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	token := strings.Repeat("ab", 32)
	var auth string
	reject := false
	s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		auth = r.Header.Get("Authorization")
		if reject {
			return response(403, `{"reason":"ExpiredProviderToken"}`), nil
		}
		return response(200, ""), nil
	})
	send := func() string {
		t.Helper()
		out, err := s.Send(t.Context(), token, "en", "work_moved")
		if (!reject && (out != "delivered" || err != nil)) || (reject && (out != "retry" || err == nil)) {
			t.Fatal("unexpected delivery outcome")
		}
		return auth
	}
	initial := send()
	now = now.Add(49 * time.Minute)
	if send() != initial {
		t.Fatal("premature token rotation")
	}
	now = now.Add(time.Minute)
	rotated := send()
	if rotated == initial {
		t.Fatal("provider token did not rotate")
	}
	checkJWT(t, rotated, pub, now)
	reject = true
	send()
	reject = false
	now = now.Add(time.Second)
	renewed := send()
	if renewed == rotated {
		t.Fatal("server-expired token was reused")
	}
	checkJWT(t, renewed, pub, now)
	now = now.Add(-time.Hour)
	checkJWT(t, send(), pub, now)
}

func TestLateRejectionKeepsFreshJWT(t *testing.T) {
	s, _ := newTestSender(t, "sandbox")
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	var fresh string
	s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		// Another worker rotated the JWT while this notification was in flight.
		now = now.Add(time.Hour)
		var err error
		fresh, err = s.providerToken()
		if err != nil || r.Header.Get("Authorization") == "bearer "+fresh {
			t.Fatal("expected rotation while the previous request was in flight")
		}
		return response(403, `{"reason":"ExpiredProviderToken"}`), nil
	})
	if out, err := s.Send(t.Context(), strings.Repeat("a", 64), "en", "work_late"); out != "retry" || err == nil {
		t.Fatal("expected a single retry outcome")
	}
	if jwt, err := s.providerToken(); err != nil || jwt != fresh {
		t.Fatal("stale rejection evicted the current JWT")
	}
}

func TestConcurrentSends(t *testing.T) {
	s, pub := newTestSender(t, "production")
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	const n = 32
	sent := make(chan string, n)
	s.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		sent <- r.Header.Get("Authorization")
		return response(200, ""), nil
	})
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if out, err := s.Send(t.Context(), strings.Repeat("a", 64), "th", "work_queued"); out != "delivered" || err != nil {
				t.Error("concurrent send failed")
			}
		})
	}
	wg.Wait()
	close(sent)
	if len(sent) != n {
		t.Fatal("unexpected number of requests")
	}
	first := <-sent
	checkJWT(t, first, pub, now)
	for value := range sent {
		if value != first {
			t.Fatal("multiple provider tokens issued concurrently")
		}
	}
}
