package bundle

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ollamaRef is the task 0.2 check `rg -n '11434|11435|ollama' --type go`, ignoring case.
var ollamaRef = regexp.MustCompile(`(?i)11434|11435|ollama`)

// ollamaAbsenceTests may name Ollama because they assert it is gone.
var ollamaAbsenceTests = map[string]bool{
	"obserp/internal/bundle/zero_ollama_test.go":  true,
	"obserp/cmd/obserpd/tailnet_ai_relay_test.go": true,
}

// TestZeroOllamaPolicy keeps Ollama out of the Go code. On-device inference runs on MLX
// (Apple Silicon) or an OpenAI-compatible server such as vLLM; nothing listens on 11434 or 11435.
func TestZeroOllamaPolicy(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "obserp", "go.mod")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	var found []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // removed mid-walk by a concurrent build
		}
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() || filepath.Ext(path) != ".go" || ollamaAbsenceTests[rel] || gitIgnored(root, path) {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for line := 1; scanner.Scan(); line++ {
			if ollamaRef.MatchString(scanner.Text()) {
				found = append(found, fmt.Sprintf("%s:%d", rel, line))
			}
		}
		return scanner.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("zero-Ollama policy: %d Go lines still name Ollama or its ports 11434/11435:\n%s", len(found), strings.Join(found, "\n"))
	}
}
