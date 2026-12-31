package datafactory

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckMemoryForRefusesLoadThatWouldSwap(t *testing.T) {
	dir := safeTempDir(t)
	f, err := os.Create(filepath.Join(dir, "model.safetensors"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(10 << 30); err != nil { // sparse: 10 GiB of weights, ~14 GiB to load
		t.Fatal(err)
	}
	defer f.Close()
	old := availableMemory
	t.Cleanup(func() { availableMemory = old })
	var free uint64
	known := true
	availableMemory = func() (uint64, bool) { return free, known }

	free = 12 << 30
	var low *LowMemoryError
	if err := checkMemoryFor(dir); !errors.As(err, &low) || low.NeedGB < 13.9 || low.AvailableGB != 12 {
		t.Fatalf("12 GiB free for 10 GiB of weights: %v", err)
	}
	free = 16 << 30
	if err := checkMemoryFor(dir); err != nil {
		t.Fatal(err)
	}
	free, known = 0, false
	if err := checkMemoryFor(dir); err != nil {
		t.Fatal("an unknown free size must not refuse:", err)
	}
	// The 35B-A3B chat model: 29.35 GiB of weights peaked at 34.4 GiB, so 35.5 GiB free must load it.
	if err := f.Truncate(29350 << 20); err != nil {
		t.Fatal(err)
	}
	free, known = 35<<30+512<<20, true
	if err := checkMemoryFor(dir); err != nil {
		t.Fatal("35.5 GiB free must load 29.35 GiB of weights:", err)
	}
	free = 34 << 30
	if err := checkMemoryFor(dir); !errors.As(err, &low) || low.NeedGB < 34.4 || low.NeedGB > 35.5 {
		t.Fatalf("34 GiB free for the 35B-A3B: %v", err)
	}
	if got, ok := availableMemoryBytes(); ok && got == 0 {
		t.Fatal("this host reported 0 bytes available")
	}
}

// D5 (item 268): the unloader had just stopped the chat when kb/ask reloaded it; the guard rechecked
// at once, saw 34 of 35.35 GiB and refused before macOS gave the pages back.
func TestRefusedLoadReleasesIdleModelsThenWaitsForMemory(t *testing.T) {
	dir := safeTempDir(t)
	f, err := os.Create(filepath.Join(dir, "model.safetensors"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(10 << 30); err != nil { // needs 14 GiB
		t.Fatal(err)
	}
	s := NewStore(safeTempDir(t))
	t.Cleanup(func() { s.ReleaseIdleEmbedder(time.Now(), nil, true) })
	w, err := startEmbeddingWorker(exec.Command("/bin/cat"), "m", "site")
	if err != nil {
		t.Fatal(err)
	}
	s.embedWorker, s.embedLast = w, time.Now()
	chat := true
	s.ReleaseIdleChat = func() bool { was := chat; chat = false; return was }
	oldWait, oldPoll, oldMem := memoryWait, memoryPoll, availableMemory
	t.Cleanup(func() { memoryWait, memoryPoll, availableMemory = oldWait, oldPoll, oldMem })
	memoryWait, memoryPoll = 300*time.Millisecond, 5*time.Millisecond
	checks := 0
	availableMemory = func() (uint64, bool) { // the freed pages come back two polls after the release
		checks++
		if s.embedWorker != nil || chat || checks < 4 {
			return 12 << 30, true
		}
		return 15 << 30, true
	}
	if err := s.checkMemoryReleasingIdle(t.Context(), dir); err != nil || s.embedWorker != nil || w.cmd.ProcessState == nil || chat || checks != 4 {
		t.Fatalf("err=%v worker=%v chat=%t checks=%d: release the idle embedder and chat, then wait for the memory", err, s.embedWorker, chat, checks)
	}

	availableMemory = func() (uint64, bool) { return 12 << 30, true }
	chat = true // only an actual release warrants waiting for pages
	start := time.Now()
	var low *LowMemoryError
	if err := s.checkMemoryReleasingIdle(t.Context(), dir); !errors.As(err, &low) || time.Since(start) < memoryWait {
		t.Fatalf("still short: err=%v after %s, want LowMemoryError after the %s wait", err, time.Since(start), memoryWait)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.checkMemoryReleasingIdle(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled request must stop waiting: %v", err)
	}
}

func TestLowMemoryWithoutIdleWorkersReturnsImmediately(t *testing.T) {
	s := NewStore(safeTempDir(t))
	s.ReleaseIdleChat = func() bool { return false }
	old := availableMemory
	t.Cleanup(func() { availableMemory = old })
	availableMemory = func() (uint64, bool) { return 0, true }
	start := time.Now()
	err := s.checkMemoryReleasingIdle(t.Context(), s.Root)
	elapsed := time.Since(start)
	t.Logf("no idle worker: %s", elapsed)
	var low *LowMemoryError
	if !errors.As(err, &low) || elapsed >= time.Second {
		t.Fatalf("want prompt memory refusal, got %v in %s", err, elapsed)
	}
}
