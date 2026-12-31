package update

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
)

var authProofPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// AuthURL validates the origin and constructs one fixed authentication route.
func AuthURL(origin, challenge, state string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") || !authProofPattern.MatchString(challenge) || !authProofPattern.MatchString(state) {
		return "", errors.New("invalid browser authentication request")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || (u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())) {
			return "", errors.New("browser authentication requires a private application origin")
		}
	}
	u.Path = "/auth/desktop/start"
	u.RawQuery = url.Values{"challenge": {challenge}, "state": {state}}.Encode()
	return u.String(), nil
}

func (h *Helper) browserAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !h.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	var input struct{ Challenge, State string }
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		!authProofPattern.MatchString(input.Challenge) || !authProofPattern.MatchString(input.State) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid authentication proof"})
		return
	}
	h.mu.Lock()
	open := h.window.OpenAuth
	h.mu.Unlock()
	if open == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no window"})
		return
	}
	if err := open(input.Challenge, input.State); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "browser authentication unavailable"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"opened": true})
}
