package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestRemoteScreenAuthRoleCSRFAndVirtualClick(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Unauthenticated requests fail closed with 401.
	unauthStatus := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/remote/status", nil, nil)
	readAllClose(t, unauthStatus)
	if unauthStatus.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /status = %d, want 401", unauthStatus.StatusCode)
	}

	unauthFrame := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/remote/frame", nil, nil)
	readAllClose(t, unauthFrame)
	if unauthFrame.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /frame = %d, want 401", unauthFrame.StatusCode)
	}

	ownerCookie := loginFixtureDaemon(t, ts, client)

	// 2. Accountant / staff role rejected with 403.
	acctHash, err := nativeauth.HashPasswordArgon2id("Acct-Remote-2026!")
	if err != nil {
		t.Fatal(err)
	}
	acctID := uuid.NewString()
	rt.memAuth.AddUser(
		nativeauth.UserRecord{ID: acctID, Email: "accountant-remote@creamledger.local", EncryptedPass: acctHash},
		fixtureMembership{UserID: acctID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Accountant},
		nil,
		nil,
	)
	acctLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email":    "accountant-remote@creamledger.local",
		"password": "Acct-Remote-2026!",
	}, nil)
	acctLoginBody := readAllClose(t, acctLogin)
	if acctLogin.StatusCode != http.StatusOK || len(acctLogin.Cookies()) == 0 {
		t.Fatalf("accountant login failed: %d %s", acctLogin.StatusCode, acctLoginBody)
	}
	acctCookie := findSessionCookie(acctLogin, "obserp_session")
	if acctCookie == nil {
		acctCookie = acctLogin.Cookies()[0]
	}
	acctRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/remote/status", nil, acctCookie)
	readAllClose(t, acctRes)
	if acctRes.StatusCode != http.StatusForbidden {
		t.Fatalf("accountant GET /status = %d, want 403", acctRes.StatusCode)
	}

	// 3. Cross-origin POST rejected with 403 CSRF guard.
	csrfReq, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/remote/action", bytes.NewBufferString(`{"action":"click","x":0.5,"y":0.5}`))
	if err != nil {
		t.Fatal(err)
	}
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfReq.AddCookie(ownerCookie)
	csrfRes, err := client.Do(csrfReq)
	if err != nil {
		t.Fatal(err)
	}
	readAllClose(t, csrfRes)
	if csrfRes.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin POST /action = %d, want 403", csrfRes.StatusCode)
	}

	// 4. Owner gets valid status + decodable JPEG frame within performance budget.
	stRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/remote/status", nil, ownerCookie)
	stBody := readAllClose(t, stRes)
	if stRes.StatusCode != http.StatusOK {
		t.Fatalf("owner GET /status = (%d, %s)", stRes.StatusCode, stBody)
	}
	var st remoteHostStatus
	if err := json.Unmarshal(stBody, &st); err != nil {
		t.Fatal(err)
	}
	if !st.Supported || st.DisplayWidth != 1280 || st.DisplayHeight != 800 {
		t.Fatalf("unexpected remote status: %+v", st)
	}

	frRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/remote/frame?w=960&q=68", nil, ownerCookie)
	frBytes := readAllClose(t, frRes)
	if frRes.StatusCode != http.StatusOK || frRes.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("GET /frame = (%d, %s)", frRes.StatusCode, frRes.Header.Get("Content-Type"))
	}
	if len(frBytes) < 2048 {
		t.Fatalf("expected JPEG > 2 KB, got %d bytes", len(frBytes))
	}
	img, err := jpeg.Decode(bytes.NewReader(frBytes))
	if err != nil || img.Bounds().Dx() != 960 {
		t.Fatalf("invalid JPEG frame bounds=%v err=%v", img.Bounds(), err)
	}
	if dispW, _ := strconv.Atoi(frRes.Header.Get("X-Remote-Width")); dispW != 1280 {
		t.Fatalf("X-Remote-Width = %q, want 1280", frRes.Header.Get("X-Remote-Width"))
	}

	// 5. Actions validate keys, clamp out-of-range coords, and handle Thai + English text.
	badKeyRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/remote/action", map[string]any{
		"action": "key",
		"key":    "rm -rf",
	}, ownerCookie)
	readAllClose(t, badKeyRes)
	if badKeyRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid key returned %d, want 400", badKeyRes.StatusCode)
	}

	clkRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/remote/action", map[string]any{
		"action": "click",
		"x":      1.4,
		"y":      0.25,
	}, ownerCookie)
	clkBody := readAllClose(t, clkRes)
	if clkRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /action click = (%d, %s)", clkRes.StatusCode, clkBody)
	}
	var clkOut remoteActionResult
	if err := json.Unmarshal(clkBody, &clkOut); err != nil {
		t.Fatal(err)
	}
	if clkOut.PX != 1279 || clkOut.PY != 200 {
		t.Fatalf("clamped coords = (%d,%d), want (1279,200)", clkOut.PX, clkOut.PY)
	}

	for _, tc := range []map[string]any{
		{"action": "double_click", "x": 0.5, "y": 0.5},
		{"action": "right_click", "x": 0.2, "y": 0.8},
		{"action": "scroll", "x": 0.5, "y": 0.5, "delta_y": -240},
		{"action": "type", "text": "สวัสดี obserp Server"},
		{"action": "key", "key": "enter"},
		{"action": "quick_action", "target": "wake_display"},
	} {
		actRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/remote/action", tc, ownerCookie)
		actBody := readAllClose(t, actRes)
		if actRes.StatusCode != http.StatusOK {
			t.Fatalf("action %v failed: %d %s", tc["action"], actRes.StatusCode, actBody)
		}
	}

	// 6. Real darwin host smoke (non-fatal if TCC Screen Recording isn't granted in headless CI).
	if runtime.GOOS == "darwin" {
		realHost := newPlatformRemoteHost()
		realSt := realHost.Status()
		if !realSt.Supported || realSt.DisplayWidth <= 0 {
			t.Fatalf("expected supported darwin host with display size > 0, got %+v", realSt)
		}
		if realSt.ScreenRecordingGranted {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			jpg, rw, rh, capErr := realHost.CaptureJPEG(ctx, 960, 65)
			if capErr != nil || len(jpg) < 2048 || rw <= 0 || rh <= 0 {
				t.Fatalf("real darwin CaptureJPEG failed: len=%d w=%d h=%d err=%v", len(jpg), rw, rh, capErr)
			}
		}
	}
}

func TestMacOSBundleEnablesCgoForRemoteHost(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "..")
	checks := []struct {
		rel       string
		want      string
		forbidden string
	}{
		{
			rel:       filepath.Join("packaging", "macos", "assemble-slim-bundle.sh"),
			want:      `CGO_ENABLED=1 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$dist/obserpd" ./cmd/obserpd`,
			forbidden: `CGO_ENABLED=0 go build -trimpath -buildvcs=false`,
		},
		{
			rel:       filepath.Join(".github", "workflows", "obserp-installers.yml"),
			want:      `CGO_ENABLED=1 go build -trimpath -buildvcs=false -o ../dist/bundle/obserpd ./cmd/obserpd`,
			forbidden: `CGO_ENABLED=0 go build -trimpath -buildvcs=false -o ../dist/bundle/obserpd ./cmd/obserpd`,
		},
	}
	for _, tc := range checks {
		raw, err := os.ReadFile(filepath.Join(root, tc.rel))
		if err != nil {
			t.Fatalf("read %s: %v", tc.rel, err)
		}
		text := string(raw)
		if strings.Contains(text, tc.forbidden) {
			t.Fatalf("%s still disables cgo for macOS obserpd: %s", tc.rel, tc.forbidden)
		}
		if !strings.Contains(text, tc.want) {
			t.Fatalf("%s missing cgo build command %q", tc.rel, tc.want)
		}
	}

	if runtime.GOOS == "darwin" {
		host := newPlatformRemoteHost()
		st := host.Status()
		if !st.Supported || st.Simulated || st.Platform != "darwin" {
			t.Fatalf("expected non-simulated supported darwin remote host, got %+v", st)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, _, err := host.CaptureJPEG(ctx, 640, 65)
		if err != nil {
			if strings.Contains(err.Error(), "remote_host_unsupported_platform") {
				t.Fatalf("darwin CaptureJPEG returned unsupported platform error: %v", err)
			}
			if !st.ScreenRecordingGranted && !strings.Contains(err.Error(), "screen_recording_required") {
				t.Fatalf("expected screen_recording_required when permission is unset, got %v", err)
			}
		}
	}
}
