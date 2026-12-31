package kernel

import (
	"log"
	"net/http"
	"time"
)

// A Mac can sleep between vault admission and a handler's independent authorization
// check. A read can re-enter through the front door with the browser's current cookie.
// Mutations must never be replayed. Neither path grants access to the failed request.
type sessionExpiryWriter struct {
	http.ResponseWriter
	request          *http.Request
	session          SessionTokens
	now              func() time.Time
	admissionCookies []string
	committed        bool
	replaced         bool
}

func (w *sessionExpiryWriter) WriteHeader(status int) {
	if w.committed {
		return
	}
	if status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.committed = true
	if status == http.StatusUnauthorized {
		now := w.now()
		if !now.Before(w.session.ExpiresAt) && w.session.refreshable(now) {
			w.replaced = true
			h := w.Header()
			// Discard the failed handler's deletion and retain any cookie already rotated at admission.
			h.Del("Set-Cookie")
			for _, c := range w.admissionCookies {
				h.Add("Set-Cookie", c)
			}
			h.Del("Content-Length")
			h.Del("WWW-Authenticate")
			h.Set("Cache-Control", "no-store")
			if w.request.Method == http.MethodGet || w.request.Method == http.MethodHead {
				h.Set("Location", w.request.URL.RequestURI())
				status = http.StatusTemporaryRedirect
			} else {
				log.Printf("kernel: %s %s: 503 (access token expired during request)", w.request.Method, w.request.URL.Path)
				status = http.StatusServiceUnavailable
			}
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *sessionExpiryWriter) Write(p []byte) (int, error) {
	if !w.committed {
		w.WriteHeader(http.StatusOK)
	}
	if w.replaced {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

func (w *sessionExpiryWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *sessionExpiryWriter) Flush() {
	if !w.committed {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}
