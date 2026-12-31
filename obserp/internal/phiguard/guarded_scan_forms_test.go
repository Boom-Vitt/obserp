package phiguard_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// fxHead starts every fixture file; the blank vars keep each import used without referring to a sink.
const fxHead = `package fx

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"os"
	"os/exec"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

var (
	_ context.Context
	_ *sql.DB
	_ net.Dialer
	_ http.Header
	_ = os.Getenv
	_ exec.Cmd
	_ phiguard.Field
)
`

// fxTypes is a module store interface and a model send func value, as datafactory declares them.
const fxTypes = `package fx

import "context"

type saver interface{ Save(context.Context, string) error }

type sendFunc func(context.Context, string) error
`

// guardScanForms is one row per form a save or send can take (D3i class S). a.go is in scope, b.go is not.
// A later finding of this kind is one new row here.
var guardScanForms = []struct {
	name, a, b string
	caught     bool
}{
	// every form that reaches a sink without the guarded API: caught
	{name: "direct call", a: `func F(p string, b []byte) error { return os.WriteFile(p, b, 0o600) }`, caught: true},
	{name: "go statement", a: `func F(p string, b []byte) { go os.WriteFile(p, b, 0o600) }`, caught: true},
	{name: "defer statement", a: `func F(p string, b []byte) { defer os.WriteFile(p, b, 0o600) }`, caught: true},
	{name: "package var in scope", a: `var save = os.WriteFile
func F(p string, b []byte) error { return save(p, b, 0o600) }`, caught: true},
	{name: "package var out of scope", a: `func F(p string, b []byte) error { return save(p, b, 0o600) }`,
		b: `var save = os.WriteFile`, caught: true},
	{name: "package var func literal out of scope", a: `func F(p string, b []byte) error { return save(p, b) }`,
		b: `var save = func(p string, b []byte) error { return os.WriteFile(p, b, 0o600) }`, caught: true},
	{name: "local alias of a SQL method value run in a goroutine", a: `func F(db *sql.DB, q, data string) {
	exec := db.Exec
	go exec(q, data)
}`, caught: true},
	{name: "SQL method value passed as a callback", a: `func F(db *sql.DB, rows []string) { each(rows, db.Exec) }`,
		b: `func each(rows []string, w func(string, ...any) (sql.Result, error)) {
	for _, r := range rows {
		w("INSERT INTO t VALUES (?)", r)
	}
}`, caught: true},
	{name: "sink function passed out of scope", a: `func F(b []byte) error { return run(os.WriteFile, b) }`,
		b: `func run(w func(string, []byte, os.FileMode) error, b []byte) error { return w("x", b, 0o600) }`, caught: true},
	{name: "writer behind a guarded callback", a: `func F(text string) error {
	return phiguard.Do([]string{"x"}, func() error { return write(text) })
}`, b: `func write(s string) error { return os.WriteFile("x", []byte(s), 0o600) }`, caught: true},
	{name: "struct field set from a sink", a: `type h struct{ w func(string, []byte, os.FileMode) error }
func F(b []byte) error { x := h{w: os.WriteFile}; return x.w("p", b, 0o600) }`, caught: true},
	{name: "dialer method value", a: `func F() *http.Transport { return &http.Transport{DialContext: (&net.Dialer{}).DialContext} }`, caught: true},
	{name: "http.Post as a value", a: `func F() any { return http.Post }`, caught: true},
	{name: "request to a caller URL", a: `func F(ctx context.Context, u string) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, "GET", u, nil)
}`, caught: true},
	{name: "SQL insert", a: `func F(ctx context.Context, db *sql.DB, v string) { db.ExecContext(ctx, "INSERT INTO t VALUES (?)", v) }`, caught: true},
	{name: "store save outside a guard", a: `func F(ctx context.Context, s saver, v string) error { return s.Save(ctx, v) }`, caught: true},
	{name: "store save method value", a: `func F(ctx context.Context, s saver, v string) error { f := s.Save; return f(ctx, v) }`, caught: true},
	{name: "model send outside a guard", a: `func F(ctx context.Context, send sendFunc, v string) error { return send(ctx, v) }`, caught: true},
	{name: "multipart form spills to disk", a: `func F(r *http.Request) error { return r.ParseMultipartForm(1 << 20) }`, caught: true},
	{name: "form file", a: `func F(r *http.Request) { r.FormFile("f") }`, caught: true},
	{name: "form value", a: `func F(r *http.Request) string { return r.FormValue("x") }`, caught: true},
	{name: "post form value", a: `func F(r *http.Request) string { return r.PostFormValue("x") }`, caught: true},
	{name: "raw stdin pipe", a: `func F(ctx context.Context) error {
	cmd, err := phiguard.Command(ctx, "", "cat")
	if err != nil {
		return err
	}
	_, err = cmd.StdinPipe()
	return err
}`, caught: true},
	{name: "process", a: `func F() *exec.Cmd { return exec.Command("sh") }`, caught: true},

	// the guarded API, reads and fixed removals: still pass
	{name: "guarded write", a: `func F(b []byte) error { return phiguard.WriteFile("d", "n", b, 0o600) }`},
	{name: "guarded SQL", a: `func F(ctx context.Context, db *sql.DB, v string) error {
	_, err := phiguard.Exec(ctx, db, "INSERT INTO t VALUES (?)", v)
	return err
}`},
	{name: "read query", a: `func F(ctx context.Context, db *sql.DB, id string) { db.QueryRowContext(ctx, "SELECT v FROM t WHERE id = ?", id) }`},
	{name: "fixed delete", a: `func F(ctx context.Context, db *sql.DB, id string) { db.ExecContext(ctx, "DELETE FROM t WHERE id = ?", id) }`},
	{name: "file reads", a: `func F(p string) {
	os.ReadFile(p)
	os.Open(p)
	os.OpenFile(p, os.O_RDONLY, 0)
}`},
	{name: "model send in a guard", a: `func F(ctx context.Context, send sendFunc, v string) error {
	return phiguard.Do([]string{v}, func() error { return send(ctx, v) })
}`},
	{name: "store save in a guard", a: `func F(ctx context.Context, s saver, v string) error {
	return phiguard.Do([]string{v}, func() error { return s.Save(ctx, v) })
}`},
	{name: "pure helper in a guard", a: `func F(v string) error { return phiguard.Do([]string{v}, func() error { return check(v) }) }`,
		b: `func check(s string) error { return nil }`},
	{name: "package vars that hold no sink", a: `func F() int { return limit + len(names) + re }`,
		b: `var limit = 10
var names = []string{"a"}
var re = mk()
func mk() int { return 1 }`},
	{name: "fixed loopback GET", a: `func F(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1/x", nil)
}`},
	{name: "guarded request", a: `func F(ctx context.Context, u string, b []byte) (*http.Request, error) {
	return phiguard.NewRequest(ctx, "POST", u, b)
}`},
	{name: "guarded stdin", a: `func F(ctx context.Context) error {
	cmd, err := phiguard.Command(ctx, "", "cat")
	if err != nil {
		return err
	}
	_, err = phiguard.Pipe(cmd)
	return err
}`},
	{name: "multipart stream", a: `func F(r *http.Request) error { _, err := r.MultipartReader(); return err }`},
}

// TestGuardScanCatchesBypassForms runs the scan of TestGuardedWritersOnly on each fixture row (D3i class S).
func TestGuardScanCatchesBypassForms(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks fixtures")
	}
	root := moduleRoot(t)
	fset := token.NewFileSet()
	imp, _ := exportImporter(t, root, fset, "./internal/phiguard", "context", "database/sql", "net", "net/http", "os", "os/exec")
	for _, row := range guardScanForms {
		t.Run(row.name, func(t *testing.T) {
			var files []*ast.File
			for name, src := range map[string]string{"a.go": fxHead + row.a, "b.go": fxHead + row.b, "c.go": fxTypes} {
				f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, f)
			}
			s := &guardScan{fset: fset, calls: map[string][]string{}, sinks: map[string][]string{}, scoped: map[string]bool{}}
			s.checkFiles(t, imp, "github.com/Boom-Vitt/obserp/internal/fx", files, true, []string{"a.go"})
			bad := s.report(root)
			if caught := len(bad) > 0; caught != row.caught {
				t.Errorf("caught = %v, want %v:\n%s", caught, row.caught, strings.Join(bad, "\n"))
			}
		})
	}
}
