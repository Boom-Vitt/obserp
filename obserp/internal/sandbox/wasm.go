// Package sandbox executes untrusted WebAssembly modules inside a pure-Go
// wazero runtime with bounded 64 MiB linear memory, strict execution deadlines,
// and zero ambient WASI filesystem/network/environment capabilities.
package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	// DefaultMemoryLimitPages caps linear WASM memory at 1024 * 64 KiB = 64 MiB.
	DefaultMemoryLimitPages uint32 = 1024
	defaultMaxModuleBytes          = 16 * 1024 * 1024
	defaultExecTimeout             = 2 * time.Second
)

var (
	// ErrInvalidModule rejects empty, oversized, or missing-export WASM inputs.
	ErrInvalidModule = errors.New("sandbox: invalid WASM module or entrypoint")
)

// Config parameterizes linear memory caps and wall-clock fuel/deadline cancellation.
type Config struct {
	MemoryLimitPages uint32
	Timeout          time.Duration
	MaxModuleBytes   int
}

// Runner isolates untrusted WASM skills inside short-lived per-invocation runtimes.
type Runner struct {
	memoryLimitPages uint32
	timeout          time.Duration
	maxModuleBytes   int
}

// NewRunner returns a fail-closed WASM Runner with 64 MiB default RAM cap and 2s deadline.
func NewRunner(cfg Config) *Runner {
	pages := cfg.MemoryLimitPages
	if pages == 0 {
		pages = DefaultMemoryLimitPages
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultExecTimeout
	}
	maxBytes := cfg.MaxModuleBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxModuleBytes
	}
	return &Runner{
		memoryLimitPages: pages,
		timeout:          timeout,
		maxModuleBytes:   maxBytes,
	}
}

// ExecFunc compiles and runs funcName inside a fresh memory-bounded wazero Runtime
// with zero host imports (no WASI filesystem, network, clock, or env).
func (r *Runner) ExecFunc(ctx context.Context, wasmBytes []byte, funcName string, args ...uint64) ([]uint64, error) {
	if len(wasmBytes) == 0 || len(wasmBytes) > r.maxModuleBytes || funcName == "" {
		return nil, ErrInvalidModule
	}
	runCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	rtCfg := wazero.NewRuntimeConfig().
		WithMemoryLimitPages(r.memoryLimitPages).
		WithCloseOnContextDone(true)
	rt := wazero.NewRuntimeWithConfig(runCtx, rtCfg)
	defer func() {
		_ = rt.Close(context.Background())
	}()

	// Instantiate with anonymous module config and ZERO host bindings: any WASI/host
	// import attempt fails closed before module start.
	mod, err := rt.InstantiateWithConfig(runCtx, wasmBytes, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return nil, err
	}
	fn := mod.ExportedFunction(funcName)
	if fn == nil || fn.Definition() == nil {
		return nil, ErrInvalidModule
	}
	res, err := fn.Call(runCtx, args...)
	if err != nil {
		return nil, err
	}
	return apiCopy(res), nil
}

func apiCopy(in []uint64) []uint64 {
	if len(in) == 0 {
		return nil
	}
	out := make([]uint64, len(in))
	copy(out, in)
	return out
}

// Compile check ensuring api package stays consistent with exported results.
var _ = api.EncodeI32
