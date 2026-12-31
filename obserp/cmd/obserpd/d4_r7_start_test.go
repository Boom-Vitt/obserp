package main

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// D4 r7 class 5: a manual start and a model delete each reserve the model, so neither runs inside the
// other's window: a delete never removes the model a start is about to launch (after it stopped the
// working runtime), and a start never stops the working runtime for a model being removed. Each row
// runs the inner request from the outer request's hook, inside that window.
func TestManualStartAndModelDeleteReserveEachOther(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stub runtime is a shell script")
	}
	t.Setenv("OBSERP_LLAMA_SERVER", writeStubBinary(t, filepath.Join(t.TempDir(), "llama-server"), "#!/bin/sh\nexit 1\n"))
	cases := []struct {
		name         string
		during       string // "start": the inner delete runs inside a start; "delete": the inner start runs inside a delete
		outer, inner string
		blocked      bool
	}{
		{"delete the model being started", "start", "m-a", "m-a", true},
		{"delete a case alias of the model being started", "start", "m-a", "M-A", true},
		{"start the model being removed", "delete", "m-a", "m-a", true},
		// must still pass
		{"delete another model during a start", "start", "m-a", "m-b", false},
		{"start another model during a delete", "delete", "m-a", "m-b", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
			client := &http.Client{Timeout: 20 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			installFakeLocalModel(t, rt, "m-a", "chat")
			installFakeLocalModel(t, rt, "m-b", "chat")
			dir, _ := rt.localModelsDir()
			start := func(id string) (int, string) {
				res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/runtime/start", map[string]any{"model_id": id}, cookie)
				return res.StatusCode, string(readAllClose(t, res))
			}
			del := func(id string) (int, string) {
				res := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/ai/models?id="+id, nil, cookie)
				return res.StatusCode, string(readAllClose(t, res))
			}
			stopped := "" // the model a start was about to stop the working runtime for
			innerStatus, innerBody := 0, ""
			if c.during == "start" {
				rt.onRuntimeStarting = func(id string) {
					stopped = id
					innerStatus, innerBody = del(c.inner)
				}
				start(c.outer)
				gguf := filepath.Join(dir, "gguf", strings.ToLower(c.inner)+".gguf")
				_, err := os.Stat(gguf)
				if c.blocked && (innerStatus != http.StatusConflict || err != nil) {
					t.Fatalf("delete of %s inside the start of %s = %d %s, file kept: %v", c.inner, c.outer, innerStatus, innerBody, err == nil)
				}
				if !c.blocked && (innerStatus != http.StatusOK || !os.IsNotExist(err)) {
					t.Fatalf("delete of another model inside a start = %d %s, file gone: %v", innerStatus, innerBody, os.IsNotExist(err))
				}
				return
			}
			rt.onRuntimeStarting = func(id string) { stopped = id }
			rt.onModelRemoval = func(string) { innerStatus, innerBody = start(c.inner) }
			if status, body := del(c.outer); status != http.StatusOK {
				t.Fatalf("outer delete = %d %s", status, body)
			}
			if c.blocked && (innerStatus != http.StatusConflict || !strings.Contains(innerBody, "model_removing") || stopped != "") {
				t.Fatalf("start of %s inside its delete = %d %s, stopped the working runtime for %q", c.inner, innerStatus, innerBody, stopped)
			}
			if !c.blocked && stopped != c.inner {
				t.Fatalf("start of another model inside a delete = %d %s, reached the stop: %q", innerStatus, innerBody, stopped)
			}
		})
	}
}
