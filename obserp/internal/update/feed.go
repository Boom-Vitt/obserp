package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

// FeedEnv names the optional public HTTPS release feed. Without it, updates read this repository's
// GitHub releases, which answer 404 to an anonymous request while the repository is private.
//
// A feed serves, under its base URL:
//
//	latest.json                       {"tag_name":"boombignose-vX.Y.Z","body":"notes"} (GitHub release shape)
//	boombignose-vX.Y.Z/SHA256SUMS     the release checksum file
//	boombignose-vX.Y.Z/<installer>    obserp-macos-arm64.dmg and the other installers
//
// The SHA-256, tag and code-signature checks are the same for a feed and for GitHub.
const FeedEnv = "OBSERP_UPDATE_FEED_URL"

// StateManualUpgrade means this install cannot see published releases, so the owner upgrades by hand.
const StateManualUpgrade = "manual_upgrade_required"

// ManualUpgradeURL is the release list an owner with repository access opens to download an installer.
const ManualUpgradeURL = "https://github.com/" + releaseRepo + "/releases/latest"

// ManualUpgradeMessage is shown instead of a raw 404 from the private repository.
const ManualUpgradeMessage = "การอัปเดตในแอปมองไม่เห็นรุ่นใหม่ เพราะที่เก็บ release เป็นแบบส่วนตัว ให้อัปเกรดด้วยตัวติดตั้งเอง / In-app updates cannot see new releases because the release repository is private. Upgrade with the installer by hand."

const (
	msgUnreachable = "The release page could not be reached."
	msgNoResponse  = "The release page did not respond."
	msgUnreadable  = "The release page could not be read."
	maxNotes       = 50_000
)

var releaseTagRE = regexp.MustCompile(`^(?:boombignose-v|v)(\d+\.\d+\.\d+)$`)

// Feed is where release metadata, SHA256SUMS and installers are read. The zero Feed is GitHub.
type Feed struct{ base *url.URL }

// ParseFeed validates a OBSERP_UPDATE_FEED_URL value. "" is the default GitHub endpoint.
func ParseFeed(raw string) (Feed, error) {
	normalized, err := bundle.UpdateFeedURL(raw)
	if err != nil || normalized == "" {
		return Feed{}, err
	}
	base, err := url.Parse(normalized)
	if err != nil {
		return Feed{}, err
	}
	return Feed{base: base}, nil
}

// FeedFromEnv reads OBSERP_UPDATE_FEED_URL from this process.
func FeedFromEnv() (Feed, error) { return ParseFeed(os.Getenv(FeedEnv)) }

// Custom reports whether a public feed replaces the GitHub endpoint.
func (f Feed) Custom() bool { return f.base != nil }

// LatestURL is GitHub's latest-release API, or <feed>latest.json in the same shape.
func (f Feed) LatestURL() string {
	if f.base == nil {
		return "https://api.github.com/repos/" + releaseRepo + "/releases/latest"
	}
	return f.base.String() + "latest.json"
}

// ReleasePage is the page shown for one version.
func (f Feed) ReleasePage(version string) string {
	if f.base == nil {
		return "https://github.com/" + releaseRepo + "/releases/tag/boombignose-v" + version
	}
	return f.base.String() + "boombignose-v" + version + "/"
}

// FileURL is SHA256SUMS or one installer of a semver release.
func (f Feed) FileURL(version, file string) (string, error) {
	if !semverRE.MatchString(version) {
		return "", errVersion
	}
	if file != SumsName && !installer(file) {
		return "", errors.New("refusing update file")
	}
	if f.base == nil {
		return "https://github.com/" + releaseRepo + "/releases/download/boombignose-v" + version + "/" + file, nil
	}
	return f.base.String() + "boombignose-v" + version + "/" + file, nil
}

// DownloadAllowed checks a release-file address or a redirect from one. GitHub keeps its asset
// hosts; a custom feed stays on its own HTTPS host.
func (f Feed) DownloadAllowed(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	if f.base == nil {
		return DownloadHostAllowed(u.Hostname())
	}
	return strings.EqualFold(u.Host, f.base.Host)
}

func installer(file string) bool {
	return file == MacOSAsset || file == WindowsAsset || file == LinuxAppImageAsset || file == LinuxTarAsset
}

// Release is one update check. State is "current", "available", "unavailable" or StateManualUpgrade.
type Release struct {
	State   string
	Version string
	URL     string
	Notes   string
	Message string
}

func unavailableRelease(message string) Release {
	return Release{State: "unavailable", Message: message}
}

// CheckRelease asks the feed for its latest release without credentials or redirects. On the default
// GitHub endpoint a 401 or 404 means the private releases are not visible to this install: the
// result is StateManualUpgrade, not an error. A configured feed that fails stays "unavailable".
func CheckRelease(ctx context.Context, transport http.RoundTripper, feed Feed, current string) Release {
	client := &http.Client{
		Transport:     transport,
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feed.LatestURL(), nil)
	if err != nil {
		return unavailableRelease(msgUnreachable)
	}
	accept := "application/json"
	if !feed.Custom() {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "obserp")
	res, err := client.Do(req)
	if err != nil {
		return unavailableRelease(msgUnreachable)
	}
	defer res.Body.Close()
	if !feed.Custom() && (res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusUnauthorized) {
		return Release{State: StateManualUpgrade, URL: ManualUpgradeURL, Message: ManualUpgradeMessage}
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return unavailableRelease(msgNoResponse)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil || len(body) > 1<<20 {
		return unavailableRelease(msgUnreachable)
	}
	return InterpretRelease(body, feed, current)
}

// InterpretRelease reads a GitHub-shaped release object. Asset URLs in it are ignored; files are
// always built from the feed. GitHub's html_url must be the canonical tag page. A custom feed's page
// is derived from the feed, never taken from the document.
func InterpretRelease(body []byte, feed Feed, current string) Release {
	var record struct {
		Tag   string `json:"tag_name"`
		Page  string `json:"html_url"`
		Notes string `json:"body"`
	}
	if !semverRE.MatchString(current) || json.Unmarshal(body, &record) != nil {
		return unavailableRelease(msgUnreadable)
	}
	match := releaseTagRE.FindStringSubmatch(record.Tag)
	if match == nil {
		return unavailableRelease(msgUnreadable)
	}
	version, page := match[1], feed.ReleasePage(match[1])
	if !feed.Custom() && record.Page != page {
		return unavailableRelease(msgUnreadable)
	}
	if !Newer(version, current) {
		return Release{State: "current", Version: current, URL: page}
	}
	notes := record.Notes
	if len(notes) > maxNotes {
		notes = notes[:maxNotes]
		for !utf8.ValidString(notes) {
			notes = notes[:len(notes)-1]
		}
	}
	return Release{State: "available", Version: version, URL: page, Notes: notes}
}
