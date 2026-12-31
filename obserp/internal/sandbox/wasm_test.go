package sandbox

import (
	"context"
	"testing"
	"time"
)

// (module (func (export "add") (param i32 i32) (result i32) local.get 0 local.get 1 i32.add))
var wasmAdd = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
	0x01, 0x07, 0x01, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7f,
	0x03, 0x02, 0x01, 0x00,
	0x07, 0x07, 0x01, 0x03, 'a', 'd', 'd', 0x00, 0x00,
	0x0a, 0x09, 0x01, 0x07, 0x00, 0x20, 0x00, 0x20, 0x01, 0x6a, 0x0b,
}

// (module (memory 1) (func (export "grow") (result i32) (memory.grow (i32.const 2000))))
// 2000 pages = 125 MiB > DefaultMemoryLimitPages (1024 pages = 64 MiB), so memory.grow returns -1.
var wasmGrowBomb = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
	0x01, 0x05, 0x01, 0x60, 0x00, 0x01, 0x7f,
	0x03, 0x02, 0x01, 0x00,
	0x05, 0x03, 0x01, 0x00, 0x01,
	0x07, 0x08, 0x01, 0x04, 'g', 'r', 'o', 'w', 0x00, 0x00,
	0x0a, 0x09, 0x01, 0x07, 0x00, 0x41, 0xd0, 0x0f, 0x40, 0x00, 0x0b,
}

// (module (func (export "spin") (loop br 0 end)))
var wasmSpin = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
	0x01, 0x04, 0x01, 0x60, 0x00, 0x00,
	0x03, 0x02, 0x01, 0x00,
	0x07, 0x08, 0x01, 0x04, 's', 'p', 'i', 'n', 0x00, 0x00,
	0x0a, 0x09, 0x01, 0x07, 0x00, 0x03, 0x40, 0x0c, 0x00, 0x0b, 0x0b,
}

// (module (import "wasi_snapshot_preview1" "path_open" (func)) (func (export "go")))
var wasmWASIImport = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
	0x01, 0x04, 0x01, 0x60, 0x00, 0x00,
	0x02, 0x24, 0x01,
	0x16, 'w', 'a', 's', 'i', '_', 's', 'n', 'a', 'p', 's', 'h', 'o', 't', '_', 'p', 'r', 'e', 'v', 'i', 'e', 'w', '1',
	0x09, 'p', 'a', 't', 'h', '_', 'o', 'p', 'e', 'n',
	0x00, 0x00,
	0x03, 0x02, 0x01, 0x00,
	0x07, 0x06, 0x01, 0x02, 'g', 'o', 0x00, 0x01,
	0x0a, 0x04, 0x01, 0x02, 0x00, 0x0b,
}

func TestWASMExecPureCompute(t *testing.T) {
	r := NewRunner(Config{})
	out, err := r.ExecFunc(context.Background(), wasmAdd, "add", 17, 25)
	if err != nil || len(out) != 1 || int32(out[0]) != 42 {
		t.Fatalf("unexpected WASM add result: out=%v err=%v", out, err)
	}
}

func TestWASMMemoryCap64MiB(t *testing.T) {
	r := NewRunner(Config{MemoryLimitPages: DefaultMemoryLimitPages})
	out, err := r.ExecFunc(context.Background(), wasmGrowBomb, "grow")
	if err != nil {
		t.Fatalf("expected OOM grow to return -1 cleanly, got err=%v", err)
	}
	if len(out) != 1 || int32(out[0]) != -1 {
		t.Fatalf("64 MiB WASM memory cap bypassed: memory.grow returned %d", int32(out[0]))
	}
}

func TestWASMFuelTimeoutKillsInfiniteLoop(t *testing.T) {
	r := NewRunner(Config{Timeout: 50 * time.Millisecond})
	start := time.Now()
	_, err := r.ExecFunc(context.Background(), wasmSpin, "spin")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("infinite WASM loop unexpectedly completed")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("WASM loop cancellation took too long: %s", elapsed)
	}
}

func TestWASMZeroAmbientHostImports(t *testing.T) {
	r := NewRunner(Config{})
	if _, err := r.ExecFunc(context.Background(), wasmWASIImport, "go"); err == nil {
		t.Fatal("WASM module importing WASI filesystem unexpectedly instantiated")
	}
}
