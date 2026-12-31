package hospitalrag

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The package source may import only standard-library packages, and none that
// reaches the network, another process, the disk, or raw memory. The corpus
// arrives through the caller's fs.FS and nothing else.
func TestSourceImportsCannotLeaveTheProcess(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, spec := range parsed.Imports {
			name, _ := strconv.Unquote(spec.Path.Value)
			root, _, _ := strings.Cut(name, "/")
			switch {
			case strings.Contains(root, "."):
				t.Errorf("%s imports %s: only the standard library is allowed", file, name)
			case root == "net" || root == "os" || root == "syscall" || root == "unsafe" || root == "plugin" || root == "C" ||
				root == "embed" || root == "database" || root == "runtime" || root == "reflect" || name == "io/ioutil":
				t.Errorf("%s imports %s", file, name)
			}
		}
	}
	if checked < 4 {
		t.Fatalf("checked only %d source files", checked)
	}
}

// The linker-level proof: nothing the package depends on, however indirectly,
// is package net or lives outside the standard library, so a binary built from
// this package alone contains no socket code at all.
func TestDependencyClosureHasNoNetworkCode(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		goTool = filepath.Join(os.Getenv("GOROOT"), "bin", "go")
	}
	out, err := exec.Command(goTool, "list", "-deps", "-f", "{{.ImportPath}}", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v (the offline proof needs the go toolchain)", err)
	}
	deps := strings.Fields(string(out))
	self := false
	for _, dep := range deps {
		root, _, _ := strings.Cut(dep, "/")
		switch {
		case strings.HasSuffix(dep, "/internal/hospitalrag"):
			self = true
		case strings.Contains(root, "."):
			t.Errorf("depends on %s outside the standard library", dep)
		case root == "net" || dep == "os/exec" || dep == "plugin" || dep == "runtime/cgo" || dep == "crypto/tls":
			t.Errorf("depends on %s", dep)
		}
	}
	if !self || len(deps) < 20 {
		t.Fatalf("go list returned an implausible closure (%d packages, self=%v)", len(deps), self)
	}
}
