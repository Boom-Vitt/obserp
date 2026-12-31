package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Class R1 (permission approximation): a runtime binary passes preflight only when the user
// obserpd runs as may execute it. Any execute bit is not enough: 0641 owned by us is group/other only.
func TestRuntimeBinaryNeedsExecuteForThisUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root passes every execute check")
	}
	dir := t.TempDir()
	cases := []struct {
		name string
		mode os.FileMode // 0 with isDir/missing means no file
		dir  bool
		gone bool
		want bool
	}{
		{name: "0755", mode: 0o755, want: true},
		{name: "0700", mode: 0o700, want: true},
		{name: "0711", mode: 0o711, want: true},
		{name: "0500", mode: 0o500, want: true},
		{name: "0100", mode: 0o100, want: true},
		{name: "0641 owner without x", mode: 0o641},
		{name: "0644", mode: 0o644},
		{name: "0601", mode: 0o601},
		{name: "0611", mode: 0o611},
		{name: "0610", mode: 0o610},
		{name: "0000", mode: 0o000},
		{name: "directory", dir: true},
		{name: "missing", gone: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, "bin-"+tc.name)
			switch {
			case tc.dir:
				if err := os.Mkdir(p, 0o755); err != nil {
					t.Fatal(err)
				}
			case !tc.gone:
				if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(p, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			if got := firstRuntimeBinary(p) != ""; got != tc.want {
				t.Fatalf("firstRuntimeBinary(%s) accepted=%v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// Class R2 (prefix instead of exact ID): deleting or pulling model x touches only x. Every
// neighbour is a distinct valid model ID installed in the final layout.
func TestModelFilesTouchOnlyTheExactID(t *testing.T) {
	neighbours := []string{"x.part", "x-2", "x.gguf", "x.json", "xy", "x.part.part", "x.gguf.part", "x_", "x.0"}
	dir := t.TempDir()
	files := func(id string) []string {
		return []string{
			filepath.Join(dir, "gguf", id+".gguf"),
			filepath.Join(dir, "manifests", id+".json"),
			filepath.Join(dir, "mlx", id, "config.json"),
		}
	}
	write := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range append([]string{"x"}, neighbours...) {
		if !localIDRe.MatchString(id) {
			t.Fatalf("fixture %q is not a valid model ID", id)
		}
		for _, p := range files(id) {
			write(p)
		}
	}
	write(filepath.Join(dir, "gguf", "x.gguf.part"))
	write(filepath.Join(dir, "mlx", mlxStagingName("x"), "config.json"))

	left, err := removeModelFiles(dir, "x")
	if err != nil || len(left) != 0 {
		t.Fatalf("removeModelFiles(x) left=%v err=%v", left, err)
	}
	for _, p := range append(files("x"), filepath.Join(dir, "gguf", "x.gguf.part"), filepath.Join(dir, "mlx", mlxStagingName("x"))) {
		if _, sErr := os.Stat(p); !os.IsNotExist(sErr) {
			t.Errorf("x file %s survived delete", p)
		}
	}
	for _, id := range neighbours {
		for _, p := range files(id) {
			if _, sErr := os.Stat(p); sErr != nil {
				t.Errorf("deleting x removed %s of distinct model %s: %v", p, id, sErr)
			}
		}
	}
	// A staging folder is never the final folder of any valid model, so a pull cannot write into one.
	for _, id := range append([]string{"x"}, neighbours...) {
		if s := mlxStagingName(id); localIDRe.MatchString(s) {
			t.Errorf("staging name %q of %q is a valid model ID", s, id)
		}
	}
}
