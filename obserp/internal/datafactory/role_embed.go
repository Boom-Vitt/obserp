package datafactory

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Each request is one JSON line. EOF from the owning daemon ends the worker.
const mlxEmbedScript = `import sys, json, threading, os, time
def watch_parent(pid):
    while os.getppid() == pid:
        time.sleep(0.25)
    os._exit(0)
threading.Thread(target=watch_parent, args=(int(sys.argv[3]),), daemon=True).start()
sys.path.append(sys.argv[1])
import mlx.core as mx
from mlx_lm import load
model, tok = load(sys.argv[2], lazy=True, trust_remote_code=False)
for line in sys.stdin:
    out = []
    for text in json.loads(line):
        ids = tok.encode(text)[:2048]
        eos = tok.eos_token_id
        if eos is not None and (not ids or ids[-1] != eos):
            ids.append(eos)
        h = model.model(mx.array([ids]))[0, -1].astype(mx.float32)
        h = h / mx.maximum(mx.linalg.norm(h), 1e-12)
        out.append(h.tolist())
    # Without this the buffer cache kept ~30 GB after indexing a KB and starved the chat model's load.
    mx.clear_cache()
    print(json.dumps(out), flush=True)
`

type embeddingWorker struct {
	dir        string
	runtimeKey string
	cmd        *exec.Cmd
	input      io.WriteCloser
	output     *json.Decoder
	stdout     *os.File
	done       chan struct{}
}

func stopWorker(slot **embeddingWorker) {
	if w := *slot; w != nil {
		w.input.Close()
		_ = w.cmd.Process.Kill()
		w.stdout.Close()
		if w.done != nil {
			<-w.done
		} else {
			_ = w.cmd.Wait()
		}
		*slot = nil
	}
}

func (s *Store) stopEmbedder() { stopWorker(&s.embedWorker) }

// WorkerWarm reports whether the MLX worker for role is currently resident.
// A worker busy inside an active batch counts as warm without blocking on its mutex.
func (s *Store) WorkerWarm(role string) bool {
	if s == nil {
		return false
	}
	var mu *sync.Mutex
	var slot **embeddingWorker
	switch role {
	case "embed":
		mu, slot = &s.embedMu, &s.embedWorker
	case "rerank":
		mu, slot = &s.rerankMu, &s.rerankWorker
	case "ocr":
		mu, slot = &s.ocrMu, &s.ocrWorker
	case "asr":
		mu, slot = &s.asrMu, &s.asrWorker
	default:
		return false
	}
	if !mu.TryLock() {
		return true
	}
	warm := *slot != nil
	if warm {
		select {
		case <-(*slot).done:
			warm = false
		default:
		}
	}
	mu.Unlock()
	return warm
}

// ReleaseIdleEmbedder stops the embedding, reranking, OCR and ASR workers after idle() without a
// batch (0 keeps them), or at once when force (idle may then be nil). A batch in progress, such as
// background indexing, keeps its worker loaded. idle is called per worker, after the previous
// worker's exit: a turn may begin during that wait, and its hold must keep the workers left.
func (s *Store) ReleaseIdleEmbedder(now time.Time, idle func() time.Duration, force bool) bool {
	released := false
	for _, slot := range s.workerSlots() {
		if !slot.mu.TryLock() {
			continue
		}
		stop := force
		if *slot.w != nil && !force {
			d := idle()
			stop = d > 0 && now.Sub(*slot.last) >= d
		}
		if *slot.w != nil && stop {
			stopWorker(slot.w)
			released = true
		}
		slot.mu.Unlock()
	}
	return released
}

type workerSlot struct {
	mu   *sync.Mutex
	w    **embeddingWorker
	last *time.Time
}

func (s *Store) workerSlots() []workerSlot {
	return []workerSlot{
		{&s.embedMu, &s.embedWorker, &s.embedLast},
		{&s.rerankMu, &s.rerankWorker, &s.rerankLast},
		{&s.ocrMu, &s.ocrWorker, &s.ocrLast},
		{&s.asrMu, &s.asrWorker, &s.asrLast},
	}
}

// StartTestWorkers runs cmds as the embed, rerank, OCR and ASR workers, in that order, last used at last.
// Only tests call it: the daemon's tests cannot start a trusted MLX worker.
func (s *Store) StartTestWorkers(last time.Time, cmds ...*exec.Cmd) error {
	for i, cmd := range cmds {
		w, err := startEmbeddingWorker(cmd, "test", "test")
		if err != nil {
			return err
		}
		slot := s.workerSlots()[i]
		slot.mu.Lock()
		*slot.w, *slot.last = w, last
		slot.mu.Unlock()
	}
	return nil
}

func startEmbeddingWorker(cmd *exec.Cmd, dir, runtimeKey string) (*embeddingWorker, error) {
	input, err := phiguard.Pipe(cmd) // every request written to the worker is screened whole (D3i)
	if err != nil {
		return nil, err
	}
	return startMLXWorker(cmd, dir, runtimeKey, input)
}

func startMLXWorker(cmd *exec.Cmd, dir, runtimeKey string, input io.WriteCloser) (*embeddingWorker, error) {
	// Own the read end so Wait can reap an idle crash without closing an in-flight read.
	out, writer, err := os.Pipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	cmd.Stdout = writer
	defer writer.Close()
	if err = cmd.Start(); err != nil {
		input.Close()
		out.Close()
		return nil, err
	}
	return &embeddingWorker{dir: dir, runtimeKey: runtimeKey, cmd: cmd, input: input, stdout: out, output: json.NewDecoder(out)}, nil
}

// EmbedMLX rechecks the model and interpreter trust policy for each batch. A
// single worker per store reuses the same weights across indexing and queries.
func (s *Store) EmbedMLX(ctx context.Context, modelDir string, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, errors.New("no texts to embed")
	}
	s.embedMu.Lock()
	defer s.embedMu.Unlock()
	defer func() { s.embedLast = time.Now() }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var vecs [][]float32
	if err := s.callMLXWorker(ctx, &s.embedWorker, mlxEmbedScript, modelDir, texts, &vecs); err != nil {
		return nil, err
	}
	if len(vecs) != len(texts) {
		s.stopEmbedder()
		return nil, errors.New("mlx embedding returned an unexpected result")
	}
	return vecs, nil
}

// callMLXWorker sends one JSON request to the worker in slot, starting it for modelDir with
// script when needed, and decodes one JSON reply. The caller holds the slot's mutex.
func (s *Store) callMLXWorker(ctx context.Context, slot **embeddingWorker, script, modelDir string, req, resp any) error {
	dir, err := s.validateTrustedMLXModelDir(modelDir)
	if err != nil {
		return err
	}
	rt, err := s.resolveTrustedMLXRuntime(ctx)
	if err != nil {
		return err
	}
	if w := *slot; w == nil || w.dir != dir || w.cmd.Path != rt.RealExecutable || w.runtimeKey != rt.SitePackages {
		stopWorker(slot)
		if err := s.checkMemoryReleasingIdle(ctx, dir); err != nil {
			return err
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		// The worker outlives this call, so it is not tied to ctx.
		cmd, err := phiguard.Command(context.Background(), s.Root, rt.RealExecutable, "-I", "-S", "-c", script, rt.SitePackages, dir, strconv.Itoa(os.Getpid()))
		if err != nil {
			return err
		}
		cmd.Dir, cmd.Env = s.Root, sanitizedMLXEnv(home)
		if *slot, err = startEmbeddingWorker(cmd, dir, rt.SitePackages); err != nil {
			return err
		}
	}
	return exchangeMLX(ctx, slot, func(w io.Writer) error {
		return json.NewEncoder(w).Encode(req)
	}, resp)
}

// exchangeMLX stops a broken or cancelled worker before another request can read its reply.
func exchangeMLX(ctx context.Context, slot **embeddingWorker, send func(io.Writer) error, resp any) error {
	w := *slot
	call, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	killed := make(chan struct{})
	stop := context.AfterFunc(call, func() { _ = w.cmd.Process.Kill(); close(killed) })
	err := send(w.input)
	if err == nil {
		err = w.output.Decode(resp)
	}
	if !stop() {
		<-killed
		err = call.Err()
	}
	if err != nil {
		stopWorker(slot)
	}
	return err
}
