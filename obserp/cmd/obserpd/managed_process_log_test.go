package main

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The managed MLX server's request log reaches the daemon log, and startup failures still carry its tail.
func TestStartManagedProcessKeepsCallerStderr(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	cmd := exec.Command("/bin/sh", "-c", `echo '"POST /v1/chat/completions HTTP/1.1" 200' >&2; exit 3`)
	cmd.Stderr = &log
	_, _, code, detail := startManagedProcess(context.Background(), cmd, "http://127.0.0.1:1/health")
	if code != "runtime_exited" || !strings.Contains(detail, "chat/completions") {
		t.Fatalf("code=%q detail=%q", code, detail)
	}
	if !strings.Contains(log.String(), "chat/completions") {
		t.Fatalf("caller stderr = %q", log.String())
	}
}

// A ready timeout reports output that reaches the pipe after the kill: the message waits
// for the process and its stderr copier. The background writer stands in for an undrained pipe.
func TestStartManagedProcessTimeoutWaitsForStderr(t *testing.T) {
	old := aiRuntimeReadyTimeout
	aiRuntimeReadyTimeout = 100 * time.Millisecond
	t.Cleanup(func() { aiRuntimeReadyTimeout = old })
	cmd := exec.Command("/bin/sh", "-c", `(sleep 0.5; echo 'load_tensors: loading model tensors' >&2) & exec sleep 30`)
	_, _, code, detail := startManagedProcess(context.Background(), cmd, "http://127.0.0.1:1/health")
	if code != "runtime_timeout" || !strings.Contains(detail, "loading model tensors") {
		t.Fatalf("code=%q detail=%q", code, detail)
	}
}
