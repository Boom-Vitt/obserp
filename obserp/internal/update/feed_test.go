package update

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func mustFeed(t *testing.T, raw string) Feed {
	t.Helper()
	feed, err := ParseFeed(raw)
	if err != nil {
		t.Fatal(err)
	}
	return feed
}

func TestParseFeedKeepsGitHubByDefaultAndNormalizesAFeed(t *testing.T) {
	github := mustFeed(t, "")
	if github.Custom() || github.LatestURL() != "https://api.github.com/repos/Boom-Vitt/obserp/releases/latest" {
		t.Fatal("blank feed must keep the GitHub endpoint")
	}
	if got, _ := github.FileURL("1.5.18", MacOSAsset); got != "https://github.com/Boom-Vitt/obserp/releases/download/boombignose-v1.5.18/"+MacOSAsset {
		t.Fatal(got)
	}
	feed := mustFeed(t, "  https://updates.example.invalid/obserp  ")
	if !feed.Custom() || feed.LatestURL() != "https://updates.example.invalid/obserp/latest.json" {
		t.Fatal(feed.LatestURL())
	}
	if got, _ := feed.FileURL("1.5.18", SumsName); got != "https://updates.example.invalid/obserp/boombignose-v1.5.18/SHA256SUMS" {
		t.Fatal(got)
	}
	if feed.ReleasePage("1.5.18") != "https://updates.example.invalid/obserp/boombignose-v1.5.18/" {
		t.Fatal(feed.ReleasePage("1.5.18"))
	}
	for _, file := range []string{"../SHA256SUMS", "notes.txt", ""} {
		if _, err := feed.FileURL("1.5.18", file); err == nil {
			t.Fatalf("feed served unknown file %q", file)
		}
	}
	if _, err := feed.FileURL("1.5.18/../x", MacOSAsset); err == nil {
		t.Fatal("feed accepted a non-semver version")
	}
}

func TestParseFeedRefusesUnsafeAddressesWithoutEchoingThem(t *testing.T) {
	for _, raw := range []string{
		"http://updates.example.invalid/feed-secret",
		"https://user:pass-secret@updates.example.invalid/",
		"https://updates.example.invalid/?token=feed-secret",
		"https://updates.example.invalid/#feed-secret",
		"https://updates.example.invalid/a/../feed-secret",
		"https://updates.example.invalid/a%2Ffeed-secret/",
		"ftp://updates.example.invalid/feed-secret",
		"https:///feed-secret",
	} {
		_, err := ParseFeed(raw)
		if err == nil || strings.Contains(err.Error(), "feed-secret") {
			t.Fatalf("feed %q accepted or echoed: %v", raw, err)
		}
	}
}

func TestFeedDownloadsStayOnTheirOwnHosts(t *testing.T) {
	parse := func(raw string) *url.URL { u, _ := url.Parse(raw); return u }
	github, feed := mustFeed(t, ""), mustFeed(t, "https://updates.example.invalid/obserp/")
	if !github.DownloadAllowed(parse("https://objects.githubusercontent.com/asset")) || github.DownloadAllowed(parse("https://updates.example.invalid/x")) {
		t.Fatal("GitHub feed must keep its asset host list")
	}
	if !feed.DownloadAllowed(parse("https://updates.example.invalid/cdn/x")) {
		t.Fatal("feed refused its own host")
	}
	for _, raw := range []string{"http://updates.example.invalid/x", "https://objects.githubusercontent.com/x", "https://u:p@updates.example.invalid/x", "https://updates.example.invalid:8443/x"} {
		if feed.DownloadAllowed(parse(raw)) {
			t.Fatalf("feed allowed %s", raw)
		}
	}
}

func TestCheckReleaseTurnsAPrivateGitHub404IntoManualUpgrade(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized} {
		var seen *http.Request
		transport := roundTrip(func(r *http.Request) (*http.Response, error) {
			seen = r
			return reply(status, `{"message":"Not Found"}`), nil
		})
		got := CheckRelease(context.Background(), transport, Feed{}, "1.5.18")
		if got.State != StateManualUpgrade || got.URL != ManualUpgradeURL || got.Message != ManualUpgradeMessage || got.Version != "" {
			t.Fatalf("status %d: %+v", status, got)
		}
		if seen.URL.String() != "https://api.github.com/repos/Boom-Vitt/obserp/releases/latest" || seen.Header.Get("Authorization") != "" || seen.Header.Get("Accept") != "application/vnd.github+json" {
			t.Fatal("release check must be one anonymous GitHub API request")
		}
	}
}

func TestCheckReleaseKeepsTransientAndFeedFailuresUnavailable(t *testing.T) {
	feed := mustFeed(t, "https://updates.example.invalid/obserp/")
	for name, tc := range map[string]struct {
		feed      Feed
		transport roundTrip
	}{
		"github 500":     {Feed{}, func(*http.Request) (*http.Response, error) { return reply(500, ""), nil }},
		"github 403":     {Feed{}, func(*http.Request) (*http.Response, error) { return reply(403, ""), nil }},
		"github offline": {Feed{}, func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }},
		"feed 404":       {feed, func(*http.Request) (*http.Response, error) { return reply(404, ""), nil }},
		"oversized":      {feed, func(*http.Request) (*http.Response, error) { return reply(200, strings.Repeat(" ", 1<<20+1)), nil }},
	} {
		if got := CheckRelease(context.Background(), tc.transport, tc.feed, "1.5.18"); got.State != "unavailable" || got.Message == "" {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

func TestCheckReleaseReadsAFeedAndDerivesItsPage(t *testing.T) {
	feed := mustFeed(t, "https://updates.example.invalid/obserp")
	var requested string
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
		requested = r.URL.String()
		return reply(200, `{"tag_name":"boombignose-v1.6.0","html_url":"https://attacker.invalid/download","body":"Release notes","assets":[{"browser_download_url":"https://attacker.invalid/x.dmg"}]}`), nil
	})
	got := CheckRelease(context.Background(), transport, feed, "1.5.18")
	if requested != "https://updates.example.invalid/obserp/latest.json" {
		t.Fatal(requested)
	}
	if got.State != "available" || got.Version != "1.6.0" || got.Notes != "Release notes" || got.URL != "https://updates.example.invalid/obserp/boombignose-v1.6.0/" {
		t.Fatalf("%+v", got)
	}
	current := CheckRelease(context.Background(), transport, feed, "1.6.0")
	if current.State != "current" || current.Version != "1.6.0" {
		t.Fatalf("%+v", current)
	}
}

func TestCheckReleaseKeepsGitHubTagAndPageGates(t *testing.T) {
	for _, body := range []string{
		`{"tag_name":"boombignose-v1.6.0","html_url":"https://attacker.invalid/download"}`,
		`{"tag_name":"release-1.6.0","html_url":"https://github.com/Boom-Vitt/obserp/releases/tag/boombignose-v1.6.0"}`,
		`{"tag_name":7}`,
		`not json`,
	} {
		transport := roundTrip(func(*http.Request) (*http.Response, error) { return reply(200, body), nil })
		if got := CheckRelease(context.Background(), transport, Feed{}, "1.5.18"); got.State != "unavailable" || got.Message != msgUnreadable {
			t.Fatalf("%s: %+v", body, got)
		}
	}
	valid := `{"tag_name":"v1.6.0","html_url":"https://github.com/Boom-Vitt/obserp/releases/tag/boombignose-v1.6.0","body":"` + strings.Repeat("ไ", maxNotes) + `"}`
	got := InterpretRelease([]byte(valid), Feed{}, "1.5.18")
	if got.State != "available" || len(got.Notes) > maxNotes || !strings.HasPrefix(got.Notes, "ไ") {
		t.Fatalf("long notes were not bounded on a character boundary: %d", len(got.Notes))
	}
}

func TestCheckReleaseNeverFollowsARedirect(t *testing.T) {
	var calls atomic.Int32
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		res := reply(http.StatusFound, "")
		res.Header.Set("Location", "https://attacker.invalid/latest.json")
		return res, nil
	})
	if got := CheckRelease(context.Background(), transport, mustFeed(t, "https://updates.example.invalid/"), "1.5.18"); got.State != "unavailable" || calls.Load() != 1 {
		t.Fatalf("redirect followed or accepted: %+v after %d calls", got, calls.Load())
	}
}

func TestHelperChecksumReadsSHA256SUMSFromTheConfiguredFeed(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("cd", 32)+"  "+MacOSAsset+"\n")
	}))
	defer elsewhere.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/obserp/boombignose-v9.9.9/SHA256SUMS":
			_, _ = io.WriteString(w, hash+"  "+MacOSAsset+"\n")
		case "/obserp/boombignose-v9.9.8/SHA256SUMS":
			http.Redirect(w, r, elsewhere.URL+"/SHA256SUMS", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv(FeedEnv, server.URL+"/obserp")
	h := &Helper{transport: server.Client().Transport}
	got, err := h.checksum(context.Background(), "9.9.9", MacOSAsset)
	if err != nil || got != hash {
		t.Fatalf("checksum = %q, %v", got, err)
	}
	if _, err := h.checksum(context.Background(), "9.9.8", MacOSAsset); err == nil {
		t.Fatal("helper followed a feed redirect to another host")
	}
	t.Setenv(FeedEnv, "http://updates.example.invalid/")
	if _, err := h.checksum(context.Background(), "9.9.9", MacOSAsset); err == nil {
		t.Fatal("helper used an invalid feed")
	}
}
