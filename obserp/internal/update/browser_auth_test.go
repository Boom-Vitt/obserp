package update

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBrowserAuthConstructsOnlyTheConfiguredStartRoute(t *testing.T) {
	proof := strings.Repeat("a", 43)
	for _, origin := range []string{"https://erp.example.test", "http://localhost:3100", "http://127.0.0.1:3100"} {
		raw, err := AuthURL(origin, proof, proof)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(raw)
		if err != nil || u.Path != "/auth/desktop/start" || u.Query().Get("challenge") != proof || u.Query().Get("state") != proof || len(u.Query()) != 2 {
			t.Fatal("wrong browser authentication route")
		}
	}
	for _, origin := range []string{"http://remote.example.test", "file:///tmp/erp", "https://erp.example.test/other", "https://user@erp.example.test", "https://erp.example.test?next=other"} {
		if _, err := AuthURL(origin, proof, proof); err == nil {
			t.Fatal("untrusted browser origin accepted")
		}
	}
	if _, err := AuthURL("https://erp.example.test", "short", proof); err == nil {
		t.Fatal("invalid proof accepted")
	}
}

func TestBrowserAuthHelperRequiresLocalCapabilityAndBoundedProofs(t *testing.T) {
	proof := strings.Repeat("a", 43)
	token := strings.Repeat("b", 64)
	valid := `{"challenge":"` + proof + `","state":"` + proof + `"}`
	for _, item := range []struct {
		name, method, peer, capability, body string
		status                               int
	}{
		{"valid", "POST", "127.0.0.1:1", token, valid, 200},
		{"wrong-method", "GET", "127.0.0.1:1", token, valid, 401},
		{"missing-token", "POST", "127.0.0.1:1", "", valid, 401},
		{"remote", "POST", "203.0.113.7:1", token, valid, 401},
		{"short-proof", "POST", "127.0.0.1:1", token, `{"challenge":"short","state":"short"}`, 400},
		{"arbitrary-url", "POST", "127.0.0.1:1", token, strings.TrimSuffix(valid, "}") + `,"url":"https://other.example.test"}`, 400},
		{"extra-json", "POST", "127.0.0.1:1", token, valid + `{}`, 400},
		{"oversized", "POST", "127.0.0.1:1", token, strings.Repeat("x", 2000), 400},
	} {
		t.Run(item.name, func(t *testing.T) {
			called := false
			h := &Helper{Token: token}
			h.SetWindow(Window{OpenAuth: func(challenge, state string) error {
				called = true
				if challenge != proof || state != proof {
					t.Fatal("helper changed proof")
				}
				return nil
			}})
			r := httptest.NewRequest(item.method, "http://127.0.0.1/v1/auth", strings.NewReader(item.body))
			r.RemoteAddr = item.peer
			r.Header.Set("Authorization", "Bearer "+item.capability)
			w := httptest.NewRecorder()
			h.browserAuth(w, r)
			if w.Code != item.status || called != (item.status == 200) || strings.Contains(w.Body.String(), token) {
				t.Fatalf("status=%d called=%v", w.Code, called)
			}
		})
	}
}

func TestBrowserAuthHelperDoesNotExposeOpenerFailure(t *testing.T) {
	h := &Helper{Token: strings.Repeat("b", 64)}
	h.SetWindow(Window{OpenAuth: func(string, string) error { return errors.New("private details") }})
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/v1/auth", strings.NewReader(`{"challenge":"`+strings.Repeat("a", 43)+`","state":"`+strings.Repeat("a", 43)+`"}`))
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("Authorization", "Bearer "+h.Token)
	w := httptest.NewRecorder()
	h.browserAuth(w, r)
	if w.Code != 503 || strings.Contains(w.Body.String(), "private details") {
		t.Fatal("opener failure exposed details")
	}
}
