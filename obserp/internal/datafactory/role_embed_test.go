package datafactory

import (
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestReleaseIdleEmbedder(t *testing.T) {
	s := NewStore(safeTempDir(t))
	start := func() {
		w, err := startEmbeddingWorker(exec.Command("/bin/cat"), "m", "site")
		if err != nil {
			t.Fatal(err)
		}
		s.embedWorker, s.embedLast = w, time.Now()
	}
	after := func(d time.Duration) func() time.Duration { return func() time.Duration { return d } }
	t.Cleanup(func() { s.ReleaseIdleEmbedder(time.Now(), nil, true) })
	start()
	now := s.embedLast
	if s.ReleaseIdleEmbedder(now.Add(time.Minute), after(2*time.Minute), false) || s.ReleaseIdleEmbedder(now.Add(time.Hour), after(0), false) {
		t.Fatal("released before the idle timeout, or with the timeout off")
	}
	s.embedMu.Lock() // a batch in progress
	if s.ReleaseIdleEmbedder(now.Add(time.Hour), nil, true) {
		t.Fatal("released during a batch")
	}
	s.embedMu.Unlock()
	w := s.embedWorker
	if !s.ReleaseIdleEmbedder(now.Add(2*time.Minute), after(2*time.Minute), false) || s.embedWorker != nil || w.cmd.ProcessState == nil {
		t.Fatal("the idle worker should exit")
	}
	start()
	if !s.ReleaseIdleEmbedder(s.embedLast, nil, true) || s.embedWorker != nil {
		t.Fatal("memory pressure should release a fresh idle worker")
	}
}

func TestWorkerWarmTracksLiveSlotsAcrossOCRUnload(t *testing.T) {
	s := NewStore(safeTempDir(t))
	t.Cleanup(func() { s.ReleaseIdleEmbedder(time.Now(), nil, true) })
	now := time.Now()
	newW := func() *embeddingWorker {
		t.Helper()
		w, err := startEmbeddingWorker(exec.Command("/bin/cat"), "m", "site")
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	s.embedWorker, s.embedLast = newW(), now
	s.rerankWorker, s.rerankLast = newW(), now
	s.ocrWorker, s.ocrLast = newW(), now.Add(-10*time.Minute)

	if !s.WorkerWarm("ocr") {
		t.Fatal("expected warm OCR worker")
	}
	if !s.WorkerWarm("embed") || !s.WorkerWarm("rerank") {
		t.Fatalf("expected embed and rerank warm: embed=%v rerank=%v", s.WorkerWarm("embed"), s.WorkerWarm("rerank"))
	}
	// Unloading only the idle OCR worker must keep embed and rerank warm.
	if !s.ReleaseIdleEmbedder(now, func() time.Duration { return 2 * time.Minute }, false) {
		t.Fatal("expected idle OCR worker to unload")
	}
	if s.ocrWorker != nil {
		t.Fatal("OCR worker should be unloaded")
	}
	if !s.WorkerWarm("embed") || !s.WorkerWarm("rerank") {
		t.Fatalf("unloading OCR must not clear embed/rerank warm state: embed=%v rerank=%v", s.WorkerWarm("embed"), s.WorkerWarm("rerank"))
	}
	// Force-evicting idle workers (as checkMemoryReleasingIdle does) drops embed and rerank immediately.
	if !s.ReleaseIdleEmbedder(now, nil, true) {
		t.Fatal("expected force release to stop embed and rerank")
	}
	if s.WorkerWarm("embed") || s.WorkerWarm("rerank") {
		t.Fatalf("expected evicted workers cold: embed=%v rerank=%v", s.WorkerWarm("embed"), s.WorkerWarm("rerank"))
	}
}

func TestEmbedMLXRefusesUntrustedCheckpoint(t *testing.T) {
	s := NewStore(safeTempDir(t))
	if _, err := s.EmbedMLX(t.Context(), safeTempDir(t), []string{"x"}); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("an unlisted model directory must be refused before any interpreter runs, got %v", err)
	}
	if _, err := s.EmbedMLX(t.Context(), safeTempDir(t), nil); err == nil {
		t.Fatal("empty input must be refused")
	}
}

// Opt-in: embeds with the real trusted venv and the cached checkpoint named by the env var.
func TestLiveEmbedMLX(t *testing.T) {
	dir := os.Getenv("OBSERP_LIVE_MLX_EMBED_DIR")
	if dir == "" {
		t.Skip("live MLX embedding")
	}
	vecs, err := NewStore("").EmbedMLX(t.Context(), dir, []string{"ใบกำกับภาษี ยอดรวม 35.00 บาท", "receipt total THB 35.00", "the weather is sunny today"})
	if err != nil {
		t.Fatal(err)
	}
	dot := func(a, b []float32) (s float64) {
		for i := range a {
			s += float64(a[i]) * float64(b[i])
		}
		return s
	}
	t.Logf("dims=%d invoice~receipt=%.3f invoice~weather=%.3f", len(vecs[0]), dot(vecs[0], vecs[1]), dot(vecs[0], vecs[2]))
	if len(vecs) != 3 || len(vecs[0]) < 16 || math.Abs(dot(vecs[0], vecs[0])-1) > 1e-3 || dot(vecs[0], vecs[1]) <= dot(vecs[0], vecs[2]) {
		t.Fatalf("unexpected embeddings: %d vectors", len(vecs))
	}
}
