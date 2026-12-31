package rpcutil

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestModulesEnforceErpwireIsolationAndZeroFloatMoney(t *testing.T) {
	modulesRoot := filepath.Clean("..")
	fset := token.NewFileSet()
	scanned := 0

	err := filepath.WalkDir(modulesRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		scanned++
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(modulesRoot, path)
		isFinance := strings.HasPrefix(filepath.ToSlash(rel), "finance/")

		for _, imp := range file.Imports {
			importPath, _ := strconv.Unquote(imp.Path.Value)
			switch importPath {
			case "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgxpool", "database/sql":
				t.Fatalf("%s must not import %s directly; use erpwire.Store", rel, importPath)
			}
		}

		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				val, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				lower := strings.ToLower(val)
				for _, banned := range []string{"service_role", "bypassrls", "set local role postgres", "set local role boombignose"} {
					if strings.Contains(lower, banned) {
						t.Fatalf("%s contains forbidden privilege string %q", rel, banned)
					}
				}
			}
			if isFinance {
				if ident, ok := n.(*ast.Ident); ok && (ident.Name == "float32" || ident.Name == "float64") {
					t.Fatalf("finance package %s must not use %s; keep money math in PostgreSQL integer satang", rel, ident.Name)
				}
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.FLOAT {
					t.Fatalf("finance package %s must not use float literal %s", rel, lit.Value)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk modules failed: %v", err)
	}
	if scanned < 5 {
		t.Fatalf("expected >=5 non-test module Go files, scanned %d", scanned)
	}
}
