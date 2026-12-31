package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSupervisorPipeClosesOnLauncherDeath(t *testing.T) {
	if worker := os.Getenv("OBSERP_TEST_SERVE_WORKER"); worker != "" {
		if err := superviseServe(context.Background(), worker); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	worker := filepath.Join(dir, "worker")
	script := "#!/bin/sh\ncd \"$(dirname \"$0\")\" || exit 1\ntouch ready\ncat >/dev/null\ntouch cleaned\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	launcher := exec.Command(os.Args[0], "-test.run=^TestSupervisorPipeClosesOnLauncherDeath$")
	launcher.Env = append(os.Environ(), "OBSERP_TEST_SERVE_WORKER="+worker)
	if err := launcher.Start(); err != nil {
		t.Fatal(err)
	}
	var launcherErr error
	launcherDone := make(chan struct{})
	go func() { launcherErr = launcher.Wait(); close(launcherDone) }()
	t.Cleanup(func() { _ = launcher.Process.Kill(); <-launcherDone })
	// Under a loaded `go test ./...` the re-exec'd launcher and its worker can take
	// several seconds to get scheduled, so allow a minute but fail at once if the
	// launcher dies first. A nil launcherDone skips that check.
	waitFor := func(file string, launcherDone <-chan struct{}) {
		t.Helper()
		timeout := time.After(time.Minute)
		for {
			if _, err := os.Stat(filepath.Join(dir, file)); err == nil {
				return
			}
			select {
			case <-launcherDone:
				t.Fatalf("launcher exited before the worker created %s: %v", file, launcherErr)
			case <-timeout:
				t.Fatalf("worker did not create %s within a minute", file)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	waitFor("ready", launcherDone)
	if err := launcher.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitFor("cleaned", nil)
}
