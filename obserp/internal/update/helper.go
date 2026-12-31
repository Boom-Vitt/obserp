package update

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

// ErrDeferred means this operating system or install does not replace the app in place.
var ErrDeferred = errors.New("automatic replace is not available on this operating system")

// Helper is a loopback service the ERP server calls after it has staged a
// disk image. The browser never receives the token.
type Helper struct {
	transport http.RoundTripper
	BaseURL   string
	Token     string
	dir       string
	sums      func(version, file string) (string, error)
	apply     func(ctx context.Context, dmgPath, updatesDir, version string) error
	mu        sync.Mutex
	quit      func()
	window    Window
	quitDelay time.Duration
	busy      sync.Mutex
	server    *http.Server
}

// Dir is the staging folder beside the Postgres data directory.
func Dir() (string, error) {
	data, err := bundle.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(data), "updates"), nil
}

// Start listens on 127.0.0.1 and a random port. The token is 32 random bytes.
func Start(dir string) (*Helper, error) {
	if err := bundle.PrepareUpdateDirectory(dir); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	token, err := newToken()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	helper := &Helper{
		BaseURL:   "http://" + listener.Addr().String(),
		Token:     token,
		dir:       dir,
		quitDelay: 500 * time.Millisecond,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/status", helper.status)
	mux.HandleFunc("/v1/apply", helper.applyRequest)
	mux.HandleFunc("/v1/fullscreen", helper.fullscreen)
	mux.HandleFunc("/v1/auth", helper.browserAuth)
	helper.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = helper.server.Serve(listener) }()
	return helper, nil
}

// SetQuit runs after a verified replace has been handed to the relaunch script.
func (h *Helper) SetQuit(fn func()) {
	h.mu.Lock()
	h.quit = fn
	h.mu.Unlock()
}

// Window is the desktop window the version strip toggles. The ERP page cannot
// reach the Wails runtime from a loopback origin, so it asks through the ERP server.
type Window struct {
	IsFullscreen  func() bool
	SetFullscreen func(on bool)
	OpenAuth      func(challenge, state string) error
}

// SetWindow wires the fullscreen route. Without it the route answers 404 and the page falls back to the browser API.
func (h *Helper) SetWindow(w Window) {
	h.mu.Lock()
	h.window = w
	h.mu.Unlock()
}

// fullscreen: GET reports {"fullscreen":bool}. POST {"fullscreen":bool} sets it, then reports.
func (h *Helper) fullscreen(w http.ResponseWriter, r *http.Request) {
	if (r.Method != http.MethodGet && r.Method != http.MethodPost) || !h.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	h.mu.Lock()
	win := h.window
	h.mu.Unlock()
	if win.IsFullscreen == nil || win.SetFullscreen == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no window"})
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Fullscreen *bool `json:"fullscreen"`
		}
		if err := decodeRequest(w, r, &body, 1<<10); err != nil || body.Fullscreen == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
			return
		}
		win.SetFullscreen(*body.Fullscreen)
	}
	_ = json.NewEncoder(w).Encode(map[string]bool{"fullscreen": win.IsFullscreen()})
}

func newToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func isLoopbackHost(raw string) bool {
	if raw == "" {
		return false
	}
	host := raw
	if h, _, err := net.SplitHostPort(raw); err == nil {
		host = h
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

func (h *Helper) authorized(r *http.Request) bool {
	if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || !isLoopbackHost(r.Host) {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(got) != len(h.Token) || h.Token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(h.Token)) == 1
}

func (h *Helper) status(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"apply": canApply(),
		"file":  AssetFor(runtime.GOOS, runtime.GOARCH, runningAppImage()),
	})
}

type applyBody struct {
	Version string `json:"version"`
	File    string `json:"file"`
}

func (h *Helper) applyRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !h.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !h.busy.TryLock() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "busy"})
		return
	}
	release := true
	defer func() {
		if release {
			h.busy.Unlock()
		}
	}()
	var body applyBody
	if err := decodeRequest(w, r, &body, 4096); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request"})
		return
	}
	if !AssetAllowed(runtime.GOOS, runtime.GOARCH, body.File) || !Newer(body.Version, AppVersion) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request"})
		return
	}
	full, err := stagedFile(h.dir, body.File)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request"})
		return
	}
	if body.File == MacOSAsset {
		src, err := openAsset(full)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "checksum"})
			return
		}
		defer src.Close()
		full, err = h.saveDiskImage(src)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "checksum"})
			return
		}
		defer os.Remove(full)
	}
	if err := h.applyVerified(r.Context(), full, body.Version, body.File); err != nil {
		switch {
		case errors.Is(err, ErrDeferred):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "deferred"})
		case errors.Is(err, errChecksum):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "checksum"})
		default:
			fmt.Fprintln(os.Stderr, "obserp: update apply failed")
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "apply"})
		}
		return
	}
	release = false
	writeJSON(w, http.StatusOK, map[string]string{"ok": "restart"})
}

var errChecksum = errors.New("could not verify the update checksum")

// Both native and loopback entry points hold busy until failure or process exit.
func (h *Helper) applyVerified(ctx context.Context, full, version, file string) error {
	h.mu.Lock()
	quit, delay := h.quit, h.quitDelay
	h.mu.Unlock()
	if quit == nil {
		return ErrDeferred
	}
	expected, err := h.checksum(ctx, version, file)
	if err != nil {
		return errChecksum
	}
	actual, err := hashFile(full)
	if err != nil || !sameHash(actual, expected) {
		return errChecksum
	}
	apply := h.apply
	if apply == nil {
		apply = defaultApply
	}
	if err := apply(ctx, full, h.dir, version); err != nil {
		return err
	}
	if delay < 0 {
		quit()
	} else {
		time.AfterFunc(delay, quit)
	}
	return nil
}

func (h *Helper) checksum(ctx context.Context, version, file string) (string, error) {
	if h.sums != nil {
		return h.sums(version, file)
	}
	feed, err := FeedFromEnv()
	if err != nil {
		return "", err
	}
	raw, err := feed.FileURL(version, SumsName)
	if err != nil {
		return "", err
	}
	body, err := h.getReleaseFile(ctx, feed, raw, 20*time.Second)
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, 100_001))
	if err != nil {
		return "", err
	}
	return ParseSums(string(data), file)
}

func stagedFile(dir, name string) (string, error) {
	if err := bundle.PrepareUpdateDirectory(dir); err != nil {
		return "", err
	}
	if name != filepath.Base(name) || strings.Contains(name, "..") {
		return "", errors.New("refusing update file")
	}
	full := filepath.Join(dir, name)
	rel, err := filepath.Rel(filepath.Clean(dir), full)
	if err != nil || rel != name || strings.HasPrefix(rel, "..") {
		return "", errors.New("refusing update file")
	}
	return full, nil
}

func openAsset(path string) (*os.File, error) {
	file, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxExtractBytes {
		file.Close()
		return nil, errors.New("refusing update file")
	}
	return file, nil
}

func hashFile(path string) (string, error) {
	file, err := openAsset(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	sum := sha256.New()
	if size, err := io.Copy(sum, io.LimitReader(file, maxExtractBytes+1)); err != nil || size > maxExtractBytes {
		return "", errors.New("refusing update file")
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func sameHash(actual, expected string) bool {
	if len(actual) != 64 || len(expected) != 64 {
		return false
	}
	a, errA := hex.DecodeString(actual)
	b, errB := hex.DecodeString(expected)
	if errA != nil || errB != nil || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare(a, b) == 1
}

func (h *Helper) getReleaseFile(ctx context.Context, feed Feed, raw string, timeout time.Duration) (io.ReadCloser, error) {
	parsed, err := url.Parse(raw)
	if err != nil || !feed.DownloadAllowed(parsed) {
		return nil, errors.New("refusing update address")
	}
	client := &http.Client{
		Transport: h.transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !feed.DownloadAllowed(req.URL) {
				return errors.New("refusing update address")
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "obserp")
	req.Header.Set("Accept", "*/*")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, errors.New("update download request failed")
	}
	return res.Body, nil
}

func writeJSON(w http.ResponseWriter, status int, body map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// Consume the complete bounded document before invoking any side effect.
func decodeRequest(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dst)
}
