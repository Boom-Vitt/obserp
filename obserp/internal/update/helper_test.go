package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testHelper(t *testing.T) *Helper {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "updates")
	helper, err := Start(dir)
	if err != nil {
		t.Fatal(err)
	}
	helper.quitDelay = -1
	t.Cleanup(func() { _ = helper.server.Close() })
	return helper
}

func postApply(t *testing.T, helper *Helper, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, helper.BaseURL+"/v1/apply", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// hostAsset is the file name that applies on the machine running the tests.
func hostAsset(t *testing.T) string {
	t.Helper()
	name := AssetFor(runtime.GOOS, runtime.GOARCH, "")
	if name == "" {
		t.Skip("no in-place update for this platform")
	}
	return name
}

func writeAsset(t *testing.T, dir string, body []byte) string {
	t.Helper()
	path := filepath.Join(dir, hostAsset(t))
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func futureUpdateVersion(t *testing.T) string {
	t.Helper()
	var major, minor, patch uint
	if n, err := fmt.Sscanf(AppVersion, "%d.%d.%d", &major, &minor, &patch); err != nil || n != 3 {
		t.Fatalf("invalid installed version %q: %v", AppVersion, err)
	}
	return fmt.Sprintf("%d.0.0", major+1)
}

func TestApplyRequiresTheTokenAndAMatchingChecksum(t *testing.T) {
	helper := testHelper(t)
	version := futureUpdateVersion(t)
	requestBody := fmt.Sprintf(`{"version":%q,"file":%q}`, version, hostAsset(t))
	body := []byte("disk-image")
	hash := writeAsset(t, helper.dir, body)
	helper.sums = func(version, file string) (string, error) {
		if version != futureUpdateVersion(t) || file != hostAsset(t) {
			t.Fatalf("sums lookup %s %s", version, file)
		}
		return hash, nil
	}
	called := false
	helper.apply = func(context.Context, string, string, string) error {
		called = true
		return nil
	}
	quit := false
	helper.SetQuit(func() { quit = true })

	denied := postApply(t, helper, "", requestBody)
	if denied.StatusCode != http.StatusUnauthorized || called {
		t.Fatalf("unauthorized: %d called=%v", denied.StatusCode, called)
	}

	wrong := postApply(t, helper, strings.Repeat("ab", 32), requestBody)
	if wrong.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", wrong.StatusCode)
	}

	helper.sums = func(string, string) (string, error) { return strings.Repeat("c", 64), nil }
	mismatch := postApply(t, helper, helper.Token, requestBody)
	payload, _ := io.ReadAll(mismatch.Body)
	if mismatch.StatusCode != http.StatusBadRequest || !bytes.Contains(payload, []byte("checksum")) || called {
		t.Fatalf("mismatch: %d %s called=%v", mismatch.StatusCode, payload, called)
	}

	helper.sums = func(string, string) (string, error) { return hash, nil }
	ok := postApply(t, helper, helper.Token, requestBody)
	if ok.StatusCode != http.StatusOK || !called || !quit {
		raw, _ := io.ReadAll(ok.Body)
		t.Fatalf("apply: %d %s called=%v quit=%v", ok.StatusCode, raw, called, quit)
	}
	if strings.Contains(helper.BaseURL, "0.0.0.0") || !strings.HasPrefix(helper.BaseURL, "http://127.0.0.1:") {
		t.Fatalf("listener: %s", helper.BaseURL)
	}
}

func TestApplyRefusesDowngradeTraversalAndDeferredReplace(t *testing.T) {
	helper := testHelper(t)
	version := futureUpdateVersion(t)
	requestBody := fmt.Sprintf(`{"version":%q,"file":%q}`, version, hostAsset(t))
	hash := writeAsset(t, helper.dir, []byte("disk-image"))
	helper.sums = func(string, string) (string, error) { return hash, nil }
	helper.apply = func(context.Context, string, string, string) error {
		t.Fatal("apply should not run")
		return nil
	}
	old := postApply(t, helper, helper.Token, fmt.Sprintf(`{"version":"1.3.0","file":%q}`, hostAsset(t)))
	if old.StatusCode != http.StatusBadRequest {
		t.Fatalf("downgrade: %d", old.StatusCode)
	}
	escape := postApply(t, helper, helper.Token, fmt.Sprintf(`{"version":%q,"file":%q}`, version, "../"+hostAsset(t)))
	if escape.StatusCode != http.StatusBadRequest {
		t.Fatalf("traversal: %d", escape.StatusCode)
	}
	helper.SetQuit(func() { t.Error("deferred update requested quit") })
	helper.apply = func(context.Context, string, string, string) error { return ErrDeferred }
	deferred := postApply(t, helper, helper.Token, requestBody)
	var decoded map[string]string
	if err := json.NewDecoder(deferred.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	if deferred.StatusCode != http.StatusConflict || decoded["error"] != "deferred" {
		t.Fatalf("deferred: %d %+v", deferred.StatusCode, decoded)
	}
}

func TestListenerStaysOnLoopback(t *testing.T) {
	helper := testHelper(t)
	if !strings.Contains(helper.Token, "") || len(helper.Token) != 64 {
		t.Fatalf("token length %d", len(helper.Token))
	}
	req, err := http.NewRequest(http.MethodGet, helper.BaseURL+"/v1/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+helper.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	if _, ok := body["apply"].(bool); !ok {
		t.Fatalf("status body %#v", body)
	}
	if file, _ := body["file"].(string); file != AssetFor(runtime.GOOS, runtime.GOARCH, runningAppImage()) {
		t.Fatalf("status file %#v", body["file"])
	}
	if strings.Contains(string(mustJSON(body)), helper.Token) {
		t.Fatal("status leaked the token")
	}
	rebind, _ := http.NewRequest(http.MethodGet, helper.BaseURL+"/v1/status", nil)
	rebind.Header.Set("Authorization", "Bearer "+helper.Token)
	rebind.Host = "untrusted.example:8080"
	rebindRes, err := http.DefaultClient.Do(rebind)
	if err != nil {
		t.Fatal(err)
	}
	_ = rebindRes.Body.Close()
	if rebindRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for non-loopback Host, got %d", rebindRes.StatusCode)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestFullscreenRouteNeedsTheTokenAndAWindow(t *testing.T) {
	helper := testHelper(t)
	call := func(method, token, body string) (*http.Response, string) {
		req, _ := http.NewRequest(method, helper.BaseURL+"/v1/fullscreen", strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res, strings.TrimSpace(string(out))
	}
	if res, _ := call(http.MethodGet, "", ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d", res.StatusCode)
	}
	if res, _ := call(http.MethodGet, helper.Token, ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("no window: %d", res.StatusCode)
	}
	on := false
	helper.SetWindow(Window{IsFullscreen: func() bool { return on }, SetFullscreen: func(v bool) { on = v }})
	if _, out := call(http.MethodPost, helper.Token, `{"fullscreen":true}`); out != `{"fullscreen":true}` || !on {
		t.Fatalf("set: %s on=%v", out, on)
	}
	if res, _ := call(http.MethodPost, helper.Token, `nope`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad body: %d", res.StatusCode)
	}
}

func TestStatusReportsAppImageOnlyForAnExistingRegularFile(t *testing.T) {
	helper := testHelper(t)
	get := func() map[string]any {
		req, _ := http.NewRequest(http.MethodGet, helper.BaseURL+"/v1/status", nil)
		req.Header.Set("Authorization", "Bearer "+helper.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	image := filepath.Join(t.TempDir(), "obserp.AppImage")
	if err := os.WriteFile(image, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPIMAGE", image)
	want := AssetFor(runtime.GOOS, runtime.GOARCH, image)
	if got := get()["file"]; got != want {
		t.Fatalf("with APPIMAGE: %v want %v", got, want)
	}
	t.Setenv("APPIMAGE", filepath.Join(t.TempDir(), "missing.AppImage"))
	if got, want := get()["file"], AssetFor(runtime.GOOS, runtime.GOARCH, ""); got != want {
		t.Fatalf("missing APPIMAGE: %v want %v", got, want)
	}
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		t.Setenv("APPIMAGE", image)
		if got := get()["file"]; got != LinuxAppImageAsset {
			t.Fatalf("linux: %v", got)
		}
	}
}

func TestApplyRefusesAFileThatBelongsToAnotherPlatform(t *testing.T) {
	helper := testHelper(t)
	helper.apply = func(context.Context, string, string, string) error {
		t.Fatal("apply should not run")
		return nil
	}
	version := futureUpdateVersion(t)
	for _, name := range []string{MacOSAsset, WindowsAsset, LinuxAppImageAsset, LinuxTarAsset, "SHA256SUMS", "", "other.exe"} {
		if AssetAllowed(runtime.GOOS, runtime.GOARCH, name) {
			continue
		}
		res := postApply(t, helper, helper.Token, fmt.Sprintf(`{"version":%q,"file":%q}`, version, name))
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusBadRequest || !bytes.Contains(raw, []byte(`"request"`)) {
			t.Fatalf("%q: %d %s", name, res.StatusCode, raw)
		}
	}
}

func TestUpdateStagingRejectsSymlinksAndBroadPermissions(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "private")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlink fixture unavailable")
	}
	if helper, err := Start(link); err == nil {
		helper.server.Close()
		t.Fatal("symlink staging accepted")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if helper, err := Start(target); err == nil {
			helper.server.Close()
			t.Fatal("nonprivate staging accepted")
		}
	}
	if _, err := hashFile(root); err == nil {
		t.Fatal("nonregular update accepted")
	}
}

func TestFullscreenConsumesCompleteBoundedJSONBeforeChangingWindow(t *testing.T) {
	helper := testHelper(t)
	calls := 0
	helper.SetWindow(Window{IsFullscreen: func() bool { return false }, SetFullscreen: func(bool) { calls++ }})
	for _, body := range []string{
		`{"fullscreen":true} {}`, `{"fullscreen":true}` + strings.Repeat(" ", 1024),
		`{"fullscreen":"true"}`, `[]`, `null`, `{}`,
	} {
		req, _ := http.NewRequest("POST", helper.BaseURL+"/v1/fullscreen", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+helper.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatalf("malformed fullscreen body returned %d", res.StatusCode)
		}
	}
	if calls != 0 {
		t.Fatal("invalid JSON changed the window")
	}
}
