package bundle

import (
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
)

var directMLXOnly atomic.Bool

// ApplyHostInferencePolicy is called before desktop/CLI/daemon argument dispatch.
// Apple Silicon uses machine-trusted, on-disk MLX checkpoints for local inference.
func ApplyHostInferencePolicy() {
	directMLXOnly.Store(runtime.GOOS == "darwin" && runtime.GOARCH == "arm64")
}
func DirectMLXOnly() bool { return directMLXOnly.Load() }

// DirectMLXChatFor reports whether text chat must use a local MLX checkpoint. AI_PROVIDER=vllm
// moves text chat alone to the operator's loopback vLLM server; speech and
// embeddings stay on direct MLX, and image reading reports unavailable.
func DirectMLXChatFor(provider string) bool {
	return DirectMLXOnly() && !strings.EqualFold(strings.TrimSpace(provider), "vllm")
}

var ErrDirectMLXOnly = errors.New("Apple Silicon inference requires a machine-trusted local MLX checkpoint")
