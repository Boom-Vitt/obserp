package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNativeMenuCancelRetryAndSingleHandoff(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon update")
	}
	h := testHelper(t)
	t.Setenv(FeedEnv, "https://feed.invalid")
	version := AppVersion
	offline, badSum := true, false
	downloads, installs, quits := 0, 0, 0
	h.SetQuit(func() { quits++ })
	const image = "fixture dmg"
	h.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch filepath.Base(r.URL.Path) {
		case "latest.json":
			if offline {
				return nil, errors.New("offline")
			}
			return reply(200, fmt.Sprintf(`{"tag_name":"v%s"}`, version)), nil
		case MacOSAsset:
			downloads++
			return reply(200, image), nil
		case SumsName:
			body := image
			if badSum {
				body = "other"
			}
			return reply(200, fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(body)), MacOSAsset)), nil
		default:
			return nil, fmt.Errorf("unexpected URL")
		}
	})
	h.apply = func(_ context.Context, path, dir, v string) error {
		buf, err := os.ReadFile(path)
		if err != nil || string(buf) != image || filepath.Dir(path) != dir || v != version {
			t.Fatal("wrong staged artifact")
		}
		installs++
		return nil
	}
	denyPrompt := func(Release) bool { t.Fatal("unexpected installation prompt"); return false }
	check := func(confirm func(Release) bool) (Release, error) { return h.CheckMacUpdate(t.Context(), confirm) }
	if release, err := check(denyPrompt); err != nil || release.State != "unavailable" {
		t.Fatalf("offline: %+v %v", release, err)
	}
	offline = false
	if release, err := check(denyPrompt); err != nil || release.State != "current" {
		t.Fatalf("current: %+v %v", release, err)
	}
	version = futureUpdateVersion(t)
	if release, err := check(func(Release) bool { return false }); err != nil || release.State != "available" || downloads != 0 {
		t.Fatalf("declined: %+v %v downloads=%d", release, err, downloads)
	}
	accept := func(Release) bool { return true }
	badSum = true
	if _, err := check(accept); !errors.Is(err, errChecksum) || installs != 0 || quits != 0 {
		t.Fatal("checksum failure handed off the installer")
	}
	badSum = false
	conflict := func() {
		t.Helper()
		if _, err := check(denyPrompt); !errors.Is(err, ErrBusy) {
			t.Fatalf("duplicate native check: %v", err)
		}
		body := fmt.Sprintf(`{"version":%q,"file":%q}`, version, MacOSAsset)
		if res := postApply(t, h, h.Token, body); res.StatusCode != http.StatusConflict {
			t.Fatalf("concurrent loopback apply: %d", res.StatusCode)
		}
	}
	if _, err := check(func(Release) bool { conflict(); return true }); err != nil {
		t.Fatal(err)
	}
	conflict()
	if quits != 1 || installs != 1 || downloads != 2 {
		t.Fatalf("quits=%d installs=%d downloads=%d", quits, installs, downloads)
	}
	if entries, err := os.ReadDir(h.dir); err != nil || len(entries) != 0 {
		t.Fatal("temporary download survived")
	}
}

func TestLoopbackMacApplyUsesTheSameImageForHashAndMount(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("Apple Silicon update")
	}
	h := testHelper(t)
	hash := writeAsset(t, h.dir, []byte("first image"))
	h.SetQuit(func() {})
	h.sums = func(_, _ string) (string, error) {
		return hash, os.WriteFile(filepath.Join(h.dir, MacOSAsset), []byte("another request"), 0o600)
	}
	h.apply = func(_ context.Context, image, _, _ string) error {
		content, err := os.ReadFile(image)
		if err != nil || string(content) != "first image" {
			return errors.New("staged image changed")
		}
		return nil
	}
	body := fmt.Sprintf(`{"version":%q,"file":%q}`, futureUpdateVersion(t), MacOSAsset)
	if res := postApply(t, h, h.Token, body); res.StatusCode != http.StatusOK {
		t.Fatalf("switching the shared staging path broke the pending handoff: %d", res.StatusCode)
	}
}
