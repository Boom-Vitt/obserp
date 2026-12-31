package update

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"time"
)

var ErrBusy = errors.New("another update is already in progress")

// CheckMacUpdate is invoked by the native menu. Confirm runs only for a newer
// release. A successful handoff keeps the helper busy until the old process exits.
func (h *Helper) CheckMacUpdate(ctx context.Context, confirm func(Release) bool) (Release, error) {
	if runtime.GOOS != "darwin" || !canApply() {
		return Release{}, ErrDeferred
	}
	if !h.busy.TryLock() {
		return Release{}, ErrBusy
	}
	handedOff := false
	defer func() {
		if !handedOff {
			h.busy.Unlock()
		}
	}()
	feed, err := FeedFromEnv()
	if err != nil {
		return Release{}, err
	}
	release := CheckRelease(ctx, h.transport, feed, AppVersion)
	if release.State != "available" || !confirm(release) {
		return release, nil
	}
	raw, err := feed.FileURL(release.Version, MacOSAsset)
	if err != nil {
		return release, err
	}
	body, err := h.getReleaseFile(ctx, feed, raw, 30*time.Minute)
	if err != nil {
		return release, err
	}
	defer body.Close()
	dmg, err := h.saveDiskImage(body)
	if err != nil {
		return release, err
	}
	defer os.Remove(dmg)
	if err := h.applyVerified(ctx, dmg, release.Version, MacOSAsset); err != nil {
		return release, err
	}
	handedOff = true
	release.State = "restarting"
	return release, nil
}

// Use a private snapshot so a second download to the legacy fixed asset name
// cannot change the image between the checksum check and hdiutil attach.
func (h *Helper) saveDiskImage(body io.Reader) (string, error) {
	dmg, err := os.CreateTemp(h.dir, "download-*.dmg")
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(dmg, io.LimitReader(body, maxExtractBytes+1))
	closeErr := dmg.Close()
	if copyErr != nil || closeErr != nil || n > maxExtractBytes {
		os.Remove(dmg.Name())
		return "", errors.New("could not save the complete disk image")
	}
	return dmg.Name(), nil
}
