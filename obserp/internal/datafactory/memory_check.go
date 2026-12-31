package datafactory

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

// LowMemoryError refuses a model load that would push the Mac into swap. Three concurrent
// 12-26 GB MLX loads exhausted the compressor and panicked a 48 GB Mac on 2026-12-05.
type LowMemoryError struct{ NeedGB, AvailableGB float64 }

func (e *LowMemoryError) Error() string {
	return fmt.Sprintf("Not enough free memory to load the on-device model: it needs about %.0f GB and %.0f GB is free. Close other apps or models, then retry.", e.NeedGB, e.AvailableGB)
}

// availableMemory is the memory the OS can give a new process without swapping; tests replace it.
// On macOS it already counts what the kernel gives back at once: free, inactive, purgeable and file
// cache pages (memorystatus_level 87% when free+inactive+purgeable was 65%, 2026-12-12).
var availableMemory = availableMemoryBytes

// checkMemoryFor estimates a load as the checkpoint's weights, plus 30% of them capped at 5 GiB for
// KV, activations and MLX's buffer cache, plus 1 GiB. Measured peaks (vmmap): the dense 27B's 15 GiB
// of weights reached 20.9 GiB; the OpenThai2.2 35B-A3B MoE's 29.35 GiB reached 34.4 GiB at a 16k-token
// prompt with a second ask running (2026-12-12), so it needs 35.4 GiB, not the uncapped 39.2.
func checkMemoryFor(dir string) error {
	free, ok := availableMemory()
	if !ok {
		return nil
	}
	weights := MLXWeightBytes(dir)
	need := uint64(weights) + min(uint64(float64(weights)*0.3), 5<<30) + 1<<30
	if free < need {
		return &LowMemoryError{NeedGB: float64(need) / (1 << 30), AvailableGB: float64(free) / (1 << 30)}
	}
	return nil
}

// MLXWeightBytes counts checkpoint shards for the load guard and ranks installed chat alternatives.
func MLXWeightBytes(dir string) int64 {
	var weights int64
	files, _ := filepath.Glob(filepath.Join(dir, "*.safetensors"))
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			weights += info.Size()
		}
	}
	return weights
}

// After releasing idle workers a refused load waits up to memoryWait, checking every memoryPoll: macOS returns a stopped model's
// pages over seconds (D5, 2026-12-12: 34 GiB free a second after the chat stopped, 35.35 needed).
var memoryWait, memoryPoll = 20 * time.Second, time.Second

// checkMemoryReleasingIdle is the memory check for every MLX load. When the load does not fit it
// stops this daemon's idle models (embedder, reranker, OCR parser and, through ReleaseIdleChat, the
// chat server), then waits for the memory before refusing. A model being loaded or used stays.
func (s *Store) checkMemoryReleasingIdle(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := checkMemoryFor(dir)
	var low *LowMemoryError
	if !errors.As(err, &low) {
		return err
	}
	released := s.ReleaseIdleEmbedder(time.Now(), nil, true)
	if s.ReleaseIdleChat != nil && s.ReleaseIdleChat() {
		released = true
	}
	if !released {
		return err
	}
	// A worker may already have returned its pages by the time Wait completes.
	if err = checkMemoryFor(dir); !errors.As(err, &low) {
		return err
	}
	log.Printf("MLX load of %s waiting for released memory: %v", filepath.Base(dir), err)
	wait := time.NewTimer(memoryWait)
	defer wait.Stop()
	poll := time.NewTicker(memoryPoll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait.C:
			log.Printf("MLX load of %s refused after waiting %s: %v", filepath.Base(dir), memoryWait, err)
			return err
		case <-poll.C:
		}
		if err = checkMemoryFor(dir); !errors.As(err, &low) {
			return err
		}
	}
}
