package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type remoteHostController interface {
	Status() remoteHostStatus
	CaptureJPEG(ctx context.Context, maxWidth, quality int) ([]byte, int, int, error)
	PerformAction(ctx context.Context, req remoteActionRequest) (remoteActionResult, error)
}

type remoteHostStatus struct {
	Supported              bool     `json:"supported"`
	Simulated              bool     `json:"simulated"`
	Platform               string   `json:"platform"`
	Arch                   string   `json:"arch"`
	Hostname               string   `json:"hostname"`
	DisplayWidth           int      `json:"display_width"`
	DisplayHeight          int      `json:"display_height"`
	ScreenRecordingGranted bool     `json:"screen_recording_granted"`
	AccessibilityGranted   bool     `json:"accessibility_granted"`
	QuickActions           []string `json:"quick_actions"`
}

type remoteActionRequest struct {
	Action string  `json:"action"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Text   string  `json:"text"`
	Key    string  `json:"key"`
	Target string  `json:"target"`
	DeltaX int     `json:"delta_x"`
	DeltaY int     `json:"delta_y"`
}

type remoteActionResult struct {
	OK        bool   `json:"ok"`
	Action    string `json:"action"`
	PX        int    `json:"px"`
	PY        int    `json:"py"`
	LatencyMS int64  `json:"latency_ms"`
	Message   string `json:"message,omitempty"`
}

var allowedRemoteKeys = map[string]bool{
	"enter":     true,
	"escape":    true,
	"tab":       true,
	"backspace": true,
	"space":     true,
	"up":        true,
	"down":      true,
	"left":      true,
	"right":     true,
	"home":      true,
	"end":       true,
	"pageup":    true,
	"pagedown":  true,
	"cmd+c":     true,
	"cmd+v":     true,
	"cmd+r":     true,
	"cmd+w":     true,
	"cmd+l":     true,
	"cmd+a":     true,
	"cmd+z":     true,
	"cmd+space": true,
}

func mapNormalizedPoint(nx, ny float64, width, height int) (int, int) {
	if math.IsNaN(nx) || math.IsInf(nx, 0) {
		nx = 0
	}
	if math.IsNaN(ny) || math.IsInf(ny, 0) {
		ny = 0
	}
	if nx < 0 {
		nx = 0
	} else if nx > 1 {
		nx = 1
	}
	if ny < 0 {
		ny = 0
	} else if ny > 1 {
		ny = 1
	}
	maxX := max(0, width-1)
	maxY := max(0, height-1)
	px := int(math.Round(nx * float64(maxX)))
	py := int(math.Round(ny * float64(maxY)))
	return px, py
}

// simulatedRemoteHost provides a crisp, deterministic virtual macOS server display
// for test fixtures and headless verification without touching host mouse/keyboard.
type simulatedRemoteHost struct {
	mu         sync.Mutex
	hostname   string
	width      int
	height     int
	frameSeq   uint64
	lastPX     int
	lastPY     int
	lastAction string
	lastText   string
	scrollY    int
}

func newSimulatedRemoteHost() remoteHostController {
	host, _ := os.Hostname()
	if strings.TrimSpace(host) == "" {
		host = "obserp-sim-host"
	}
	return &simulatedRemoteHost{
		hostname: host,
		width:    1280,
		height:   800,
		lastPX:   640,
		lastPY:   400,
	}
}

func (s *simulatedRemoteHost) Status() remoteHostStatus {
	return remoteHostStatus{
		Supported:              true,
		Simulated:              true,
		Platform:               runtime.GOOS,
		Arch:                   runtime.GOARCH,
		Hostname:               s.hostname,
		DisplayWidth:           s.width,
		DisplayHeight:          s.height,
		ScreenRecordingGranted: true,
		AccessibilityGranted:   true,
		QuickActions:           []string{"wake_display", "open_obserp"},
	}
}

func drawSolidRect(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	draw.Draw(img, r, &image.Uniform{C: c}, image.Point{}, draw.Src)
}

func drawBitmapLabel(img *image.RGBA, x, y int, c color.RGBA, label string) {
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(label)
}

func (s *simulatedRemoteHost) CaptureJPEG(_ context.Context, maxWidth, quality int) ([]byte, int, int, error) {
	s.mu.Lock()
	s.frameSeq++
	seq := s.frameSeq
	px, py := s.lastPX, s.lastPY
	act := s.lastAction
	txt := s.lastText
	scroll := s.scrollY
	s.mu.Unlock()

	scale := float64(maxWidth) / float64(s.width)
	if scale > 1 || scale <= 0 {
		scale = 1
	}
	w := max(320, int(math.Round(float64(s.width)*scale)))
	h := max(200, int(math.Round(float64(s.height)*scale)))

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 0x0B, G: 0x12, B: 0x22, A: 0xFF}
	card := color.RGBA{R: 0x14, G: 0x1F, B: 0x35, A: 0xFF}
	accent := color.RGBA{R: 0xF2, G: 0x8A, B: 0x3C, A: 0xFF}
	emerald := color.RGBA{R: 0x4A, G: 0xD4, B: 0x8B, A: 0xFF}
	cream := color.RGBA{R: 0xF4, G: 0xEF, B: 0xE4, A: 0xFF}
	muted := color.RGBA{R: 0xB2, G: 0xBD, B: 0xD2, A: 0xFF}

	drawSolidRect(img, img.Bounds(), bg)
	drawSolidRect(img, image.Rect(0, 0, w, 34), card)
	drawSolidRect(img, image.Rect(24, 54, w-24, h-24), card)
	drawSolidRect(img, image.Rect(42, 74, 240, 122), accent)

	drawBitmapLabel(img, 18, 22, cream, fmt.Sprintf("obserp Remote Server (%s)  Frame #%d", s.hostname, seq))
	drawBitmapLabel(img, 58, 102, bg, "obserp LIVE WORKSPACE")
	drawBitmapLabel(img, 42, 152, emerald, fmt.Sprintf("Display: %dx%d  |  Last Action: %s  |  Scroll: %d", s.width, s.height, nonEmptyOr(act, "idle"), scroll))
	drawBitmapLabel(img, 42, 176, cream, fmt.Sprintf("Pointer: (%d, %d)  |  Last Text: %s", px, py, nonEmptyOr(txt, "-")))
	drawBitmapLabel(img, 42, 200, muted, "Interactive virtual Mac screen — tap to click or send keyboard commands")

	// Paint crosshair at last interacted coordinate scaled onto captured frame.
	cx := int(math.Round(float64(px) * float64(w-1) / float64(s.width-1)))
	cy := int(math.Round(float64(py) * float64(h-1) / float64(s.height-1)))
	drawSolidRect(img, image.Rect(max(0, cx-14), max(0, cy-2), min(w, cx+15), min(h, cy+3)), accent)
	drawSolidRect(img, image.Rect(max(0, cx-2), max(0, cy-14), min(w, cx+3), min(h, cy+15)), accent)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), s.width, s.height, nil
}

func (s *simulatedRemoteHost) PerformAction(_ context.Context, req remoteActionRequest) (remoteActionResult, error) {
	px, py := mapNormalizedPoint(req.X, req.Y, s.width, s.height)
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.Action == "move" || req.Action == "click" || req.Action == "double_click" || req.Action == "right_click" || req.Action == "scroll" {
		s.lastPX = px
		s.lastPY = py
	}
	s.lastAction = req.Action
	switch req.Action {
	case "type":
		s.lastText = req.Text
	case "key":
		s.lastText = "[key:" + req.Key + "]"
	case "scroll":
		dy := req.DeltaY
		if dy == 0 {
			dy = -180
		}
		s.scrollY += dy
	case "quick_action":
		if req.Target != "wake_display" && req.Target != "open_obserp" {
			return remoteActionResult{OK: false, Action: req.Action}, fmt.Errorf("unknown quick_action %q", req.Target)
		}
		s.lastText = "[quick:" + req.Target + "]"
	}
	return remoteActionResult{
		OK:      true,
		Action:  req.Action,
		PX:      px,
		PY:      py,
		Message: "ok",
	}, nil
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return val
}

func clampIntRange(raw string, defVal, minVal, maxVal int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return defVal
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}

func (rt *daemonRuntime) requireRemoteAdmin(w http.ResponseWriter, r *http.Request, now time.Time) (context.Context, erpwire.Actor, bool) {
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return nil, erpwire.Actor{}, false
	}
	if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Remote server control requires an owner or admin.",
		})
		return nil, erpwire.Actor{}, false
	}
	return ctx, actor, true
}

func (rt *daemonRuntime) handleRemoteStatus(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		if _, _, ok := rt.requireRemoteAdmin(w, r, nowFn()); !ok {
			return
		}
		if rt.remoteHost == nil {
			rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error":   "remote_host_unavailable",
				"message": "Remote server control host is not initialized.",
			})
			return
		}
		st := rt.remoteHost.Status()
		if len(st.QuickActions) == 0 && st.Supported {
			st.QuickActions = []string{"wake_display", "open_obserp"}
		}
		rpcutil.WriteJSON(w, http.StatusOK, st)
	}
}

func (rt *daemonRuntime) handleRemoteFrame(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		if _, _, ok := rt.requireRemoteAdmin(w, r, nowFn()); !ok {
			return
		}
		if rt.remoteHost == nil {
			rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "remote_host_unavailable"})
			return
		}
		maxW := clampIntRange(r.URL.Query().Get("w"), 1080, 320, 1920)
		qual := clampIntRange(r.URL.Query().Get("q"), 68, 35, 88)
		cacheKey := fmt.Sprintf("%d:%d", maxW, qual)

		rt.remoteCacheMu.Lock()
		defer rt.remoteCacheMu.Unlock()
		if len(rt.remoteCacheJPG) > 0 && rt.remoteCacheKey == cacheKey && time.Since(rt.remoteCacheAt) < 120*time.Millisecond {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Remote-Width", strconv.Itoa(rt.remoteCacheW))
			w.Header().Set("X-Remote-Height", strconv.Itoa(rt.remoteCacheH))
			w.Header().Set("X-Remote-Capture-Ms", strconv.FormatInt(rt.remoteCacheMs, 10))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(rt.remoteCacheJPG)
			return
		}

		t0 := time.Now()
		jpg, dispW, dispH, err := rt.remoteHost.CaptureJPEG(r.Context(), maxW, qual)
		if err != nil {
			code := http.StatusServiceUnavailable
			errSlug := "capture_failed"
			msg := err.Error()
			if strings.HasPrefix(msg, "screen_recording_required") {
				code = http.StatusForbidden
				errSlug = "screen_recording_required"
			} else if strings.Contains(msg, "remote_host_unsupported_platform") {
				code = http.StatusNotImplemented
				errSlug = "remote_host_unsupported_platform"
			}
			rpcutil.WriteJSON(w, code, map[string]string{"error": errSlug, "message": msg})
			return
		}
		ms := time.Since(t0).Milliseconds()
		rt.remoteCacheAt = time.Now()
		rt.remoteCacheKey = cacheKey
		rt.remoteCacheJPG = jpg
		rt.remoteCacheW = dispW
		rt.remoteCacheH = dispH
		rt.remoteCacheMs = ms

		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Remote-Width", strconv.Itoa(dispW))
		w.Header().Set("X-Remote-Height", strconv.Itoa(dispH))
		w.Header().Set("X-Remote-Capture-Ms", strconv.FormatInt(ms, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(jpg)
	}
}

func (rt *daemonRuntime) handleRemoteAction(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		_, actor, ok := rt.requireRemoteAdmin(w, r, nowFn())
		if !ok {
			return
		}
		if rt.remoteHost == nil {
			rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "remote_host_unavailable"})
			return
		}

		var req remoteActionRequest
		if err := rpcutil.DecodeJSON(r, 8192, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		req.Action = strings.ToLower(strings.TrimSpace(req.Action))
		req.Key = strings.ToLower(strings.TrimSpace(req.Key))
		req.Target = strings.ToLower(strings.TrimSpace(req.Target))

		switch req.Action {
		case "move", "click", "double_click", "right_click", "scroll":
		case "type":
			if strings.TrimSpace(req.Text) == "" {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "empty_text", "message": "Text is required for type action."})
				return
			}
			if utf8.RuneCountInString(req.Text) > 500 {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "text_too_long", "message": "Text must be 500 characters or fewer."})
				return
			}
		case "key":
			if !allowedRemoteKeys[req.Key] {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_key", "message": fmt.Sprintf("Unsupported remote key %q.", req.Key)})
				return
			}
		case "quick_action":
			if req.Target != "wake_display" && req.Target != "open_obserp" {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_quick_action", "message": "Unsupported remote quick action."})
				return
			}
		default:
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_action", "message": fmt.Sprintf("Unsupported remote action %q.", req.Action)})
			return
		}

		t0 := time.Now()
		res, err := rt.remoteHost.PerformAction(r.Context(), req)
		res.LatencyMS = time.Since(t0).Milliseconds()
		if err != nil {
			code := http.StatusServiceUnavailable
			if strings.HasPrefix(err.Error(), "accessibility_required") {
				code = http.StatusForbidden
			}
			rpcutil.WriteJSON(w, code, map[string]string{"error": "remote_action_failed", "message": err.Error()})
			return
		}

		// Bust short frame cache so the next frame immediately reflects this action.
		rt.remoteCacheMu.Lock()
		rt.remoteCacheAt = time.Time{}
		rt.remoteCacheMu.Unlock()

		_ = actor // actor validated Owner/Admin above
		rpcutil.WriteJSON(w, http.StatusOK, res)
	}
}
