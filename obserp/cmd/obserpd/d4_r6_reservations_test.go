package main

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// D4 r6 class P (review 271 follow-up): the models folder is on a case-insensitive volume, so
// Case-Model and case-model name the same files. Every reservation (the active runtime, a removal in
// progress, a running download) must hold against every spelling of its id. A new alias case is one row.
type reservationCase struct {
	name     string
	busy     string // "active", "removing" or "downloading": what holds `held`
	held     string
	method   string // http.MethodDelete or http.MethodPost (pull)
	id       string // the id the request names
	want     int
	heldLive bool // downloading rows: whether the held download must still be running afterwards
}

var reservationCases = []reservationCase{
	// breaks: another spelling of a reserved id must meet the reservation
	{name: "delete an alias of the active model", busy: "active", held: "Case-Model", method: http.MethodDelete, id: "case-model", want: http.StatusConflict},
	{name: "delete an upper-case alias of the active model", busy: "active", held: "case-model", method: http.MethodDelete, id: "CASE-MODEL", want: http.StatusConflict},
	{name: "delete an alias of a model being removed", busy: "removing", held: "Case-Model", method: http.MethodDelete, id: "case-model", want: http.StatusConflict},
	{name: "pull an alias of a model being removed", busy: "removing", held: "Case-Model", method: http.MethodPost, id: "case-model", want: http.StatusConflict},
	{name: "pull an alias of a model downloading", busy: "downloading", held: "case-model", method: http.MethodPost, id: "Case-Model", want: http.StatusConflict, heldLive: true},
	{name: "delete an alias of a model downloading cancels it", busy: "downloading", held: "case-model", method: http.MethodDelete, id: "CASE-MODEL", want: http.StatusOK, heldLive: false},
	// the same spelling keeps its reservation
	{name: "delete the active model", busy: "active", held: "Case-Model", method: http.MethodDelete, id: "Case-Model", want: http.StatusConflict},
	{name: "pull a model being removed", busy: "removing", held: "Case-Model", method: http.MethodPost, id: "Case-Model", want: http.StatusConflict},
	{name: "pull a model downloading", busy: "downloading", held: "case-model", method: http.MethodPost, id: "case-model", want: http.StatusConflict, heldLive: true},
	// holds: another id is not reserved
	{name: "delete another model while one is active", busy: "active", held: "Case-Model", method: http.MethodDelete, id: "other-model", want: http.StatusOK},
	{name: "pull another model while one is removed", busy: "removing", held: "Case-Model", method: http.MethodPost, id: "other-model", want: http.StatusAccepted},
	{name: "pull another model while one downloads", busy: "downloading", held: "case-model", method: http.MethodPost, id: "other-model", want: http.StatusAccepted, heldLive: true},
	{name: "delete another model while one downloads", busy: "downloading", held: "case-model", method: http.MethodDelete, id: "other-model", want: http.StatusOK, heldLive: true},
}

func TestModelReservationsHoldForEverySpelling(t *testing.T) {
	t.Parallel()
	for _, tc := range reservationCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			release := make(chan struct{})
			hf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select { // every download stays "downloading" until the test ends
				case <-release:
				case <-r.Context().Done():
				}
			}))
			t.Cleanup(hf.Close)
			rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: dataDir})
			rt.hfBaseURL, rt.hfHTTPClient = hf.URL, hf.Client()
			t.Cleanup(func() {
				close(release)
				rt.aiMu.Lock()
				rt.aiManaged = nil
				jobs := slices.Collect(maps.Values(rt.aiDownloads))
				rt.aiMu.Unlock()
				for _, j := range jobs {
					j.cancel()
					select {
					case <-j.done:
					case <-time.After(5 * time.Second):
					}
				}
			})
			client := &http.Client{Timeout: 10 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			send := func(method, id string) int {
				var res *http.Response
				if method == http.MethodDelete {
					res = doSameOriginReq(t, client, method, ts.URL, "/api/v2/ai/models?id="+id, nil, cookie)
				} else {
					res = doSameOriginReq(t, client, method, ts.URL, "/api/v2/ai/models/pull",
						map[string]string{"id": id, "provider": "llamacpp", "hf_repo": "o/r", "hf_file": "m.gguf"}, cookie)
				}
				_ = readAllClose(t, res)
				return res.StatusCode
			}

			got := 0
			switch tc.busy {
			case "active":
				rt.aiMu.Lock()
				rt.aiManaged = &managedAIRuntime{Provider: "llamacpp", ModelID: tc.held, done: make(chan struct{})}
				rt.aiMu.Unlock()
				got = send(tc.method, tc.id)
			case "removing":
				var entered atomic.Bool // not sync.Once: a nested delete that gets through calls the hook again
				rt.onModelRemoval = func(string) {
					if entered.CompareAndSwap(false, true) {
						got = send(tc.method, tc.id)
					}
				}
				if s := send(http.MethodDelete, tc.held); s != http.StatusOK {
					t.Fatalf("setup delete of %s = %d", tc.held, s)
				}
			case "downloading":
				if s := send(http.MethodPost, tc.held); s != http.StatusAccepted {
					t.Fatalf("setup pull of %s = %d", tc.held, s)
				}
				got = send(tc.method, tc.id)
				if live := downloadRunning(rt, tc.held); live != tc.heldLive {
					t.Errorf("download of %s running = %v after %s %s, want %v", tc.held, live, tc.method, tc.id, tc.heldLive)
				}
			}
			if got != tc.want {
				t.Errorf("%s %s while %s is %s = %d, want %d", tc.method, tc.id, tc.held, tc.busy, got, tc.want)
			}
		})
	}
}

// downloadRunning reports whether a download whose id is exactly id is still running, whatever the map key.
func downloadRunning(rt *daemonRuntime, id string) bool {
	rt.aiMu.Lock()
	defer rt.aiMu.Unlock()
	for _, job := range rt.aiDownloads {
		job.mu.RLock()
		live := job.ID == id && (job.Status == "downloading" || job.Status == "verifying")
		job.mu.RUnlock()
		if live {
			return true
		}
	}
	return false
}
