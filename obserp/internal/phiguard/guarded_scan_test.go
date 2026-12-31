package phiguard_test

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// guardedScope is every package or file that saves or sends for OCR, Data Factory (collect, export, graph and
// embeddings, roles and fine-tune, benchmark), knowledge uploads and tasks (D3h). In it, nothing writes a file,
// a database row, a request or a subprocess except through the guarded API in guarded.go. A nil list is the
// whole package.
var guardedScope = map[string][]string{
	"internal/datafactory": nil,
	"cmd/obserpd": {"ai_ocr.go", "ai_knowledge.go", "ai_data_factory_handlers.go", "ai_data_factory_graph_handlers.go",
		"ai_data_factory_roles_handlers.go", "data_factory_handlers.go"},
}

// guardedCallbacks run a send the guarded API cannot see inside, after it screened the texts the writer names.
// Inside a func literal passed to one of them a dynamic send or a call out of the scope is allowed; a direct
// file, SQL, HTTP or process call is still not.
var guardedCallbacks = map[string]bool{
	"github.com/Boom-Vitt/obserp/internal/phiguard.Call": true, "github.com/Boom-Vitt/obserp/internal/phiguard.Do": true,
}

// reWriteMethod names an interface method of a module store that saves data. A removal (Delete) stores
// nothing, and screening it would keep patient rows the user asked to forget.
var reWriteMethod = regexp.MustCompile(`^(Write|Insert|Update|Upsert|Save|Put|Store|Send|Post|Append)`)

// sinkFuncs are the standard-library calls that write a file or name, or send a request or a process.
var sinkFuncs = map[string]bool{
	"os.WriteFile": true, "os.Create": true, "os.CreateTemp": true, "os.OpenFile": true, "os.Rename": true,
	"os.Link": true, "os.Symlink": true, "os.Mkdir": true, "os.MkdirAll": true, "os.MkdirTemp": true,
	"os.Truncate": true, "os.CopyFS": true, "io/ioutil.WriteFile": true, "io/ioutil.TempFile": true,
	"io/ioutil.TempDir": true,
	"(*os.File).Write":  true, "(*os.File).WriteString": true, "(*os.File).WriteAt": true, "(*os.File).ReadFrom": true,
	"(*os.Root).Create": true, "(*os.Root).OpenFile": true, "(*os.Root).Mkdir": true, "(*os.Root).MkdirAll": true,
	"(*os.Root).WriteFile": true, "(*os.Root).Rename": true, "(*os.Root).Link": true, "(*os.Root).Symlink": true,
	"net/http.Post": true, "net/http.PostForm": true, "(*net/http.Client).Post": true,
	"(*net/http.Client).PostForm": true, "net.Dial": true, "net.DialTimeout": true, "(*net.Dialer).Dial": true,
	"(*net.Dialer).DialContext": true,
	// a multipart form past its memory cap is written to temp files before anyone screens it (D3i class U)
	"(*net/http.Request).ParseMultipartForm": true, "(*net/http.Request).FormFile": true,
	"(*net/http.Request).FormValue": true, "(*net/http.Request).PostFormValue": true,
	"(*mime/multipart.Reader).ReadForm": true,
	"(*os/exec.Cmd).StdinPipe":          true, // raw stdin: phiguard.Pipe screens each write
}

var sqlMethods = []string{"Exec", "ExecContext", "Query", "QueryContext", "QueryRow", "QueryRowContext",
	"Prepare", "PrepareContext", "CopyFrom", "SendBatch"}

var (
	reSQLWrite = regexp.MustCompile(`(?i)\b(insert|update|replace|upsert|delete|merge|attach|vacuum\s+into)\b`)
	reSQLRead  = regexp.MustCompile(`(?i)^\s*(select|with|pragma\s+\w+\s*$|explain)\b`)
	// a fixed DELETE removes rows and stores nothing: like Remove for files, it is not a point, and a
	// screen there would keep the patient rows a forget or an exclusion removes
	reSQLDelete = regexp.MustCompile(`(?i)^\s*delete\b`)
	// reSQLCall finds each function a statement calls, with its schema when it names one
	reSQLCall = regexp.MustCompile(`(?i)(?:([a-z_]\w*|"[^"]+")\s*\.\s*)?"?([a-z_]\w*)"?\s*\(`)
	// reSQLFuncDef finds each function a migration creates; reSQLBody where its body starts
	reSQLFuncDef = regexp.MustCompile(`(?is)\bcreate\s+(?:or\s+replace\s+)?function\s+(?:(?:\w+|"[^"]+")\s*\.\s*)?"?(\w+)"?\s*\(`)
	reSQLBody    = regexp.MustCompile(`(?is)\$(\w*)\$|\bbegin\s+atomic\b|\bas\s+'`)
	reSQLNoWrite = regexp.MustCompile(`(?i)\b(stable|immutable)\b`)
)

// sqlFuncWrites maps each function db/migrations creates to whether it may write: Postgres refuses a
// write inside a STABLE or IMMUTABLE function, so only those read. A name created both ways writes.
var sqlFuncWrites map[string]bool

func loadSQLFuncs(t *testing.T) {
	t.Helper()
	if sqlFuncWrites != nil {
		return
	}
	files, _ := filepath.Glob(filepath.Join(moduleRoot(t), "..", "db", "migrations", "*.sql"))
	m := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, loc := range reSQLFuncDef.FindAllStringSubmatchIndex(src, -1) {
			name, rest, attrs := strings.ToLower(src[loc[2]:loc[3]]), src[loc[1]:], ""
			if body := reSQLBody.FindStringSubmatchIndex(rest); body != nil {
				attrs = rest[:body[0]]
				if body[2] >= 0 { // a $tag$ body: its attributes may also follow it, up to the ;
					tag := rest[body[0]:body[1]]
					if end := strings.Index(rest[body[1]:], tag); end >= 0 {
						tail := rest[body[1]+end+len(tag):]
						if semi := strings.IndexByte(tail, ';'); semi >= 0 {
							attrs += " " + tail[:semi]
						}
					}
				}
			} // no body found: attrs stays empty, so the function writes
			m[name] = m[name] || !reSQLNoWrite.MatchString(attrs)
		}
	}
	if len(m) == 0 {
		t.Fatal("no functions in db/migrations: the scanner cannot tell a SELECT that writes")
	}
	sqlFuncWrites = m
}

type sinkUse struct {
	pos    token.Position
	callee string
	fn     string // enclosing function
}

type guardScan struct {
	fset    *token.FileSet
	calls   map[string][]string // function -> static callees
	sinks   map[string][]string // function -> sinks it calls directly
	inScope []sinkUse           // calls in scope to a sink or to a function outside scope
	scoped  map[string]bool     // functions declared in scope
	dynamic []sinkUse           // calls in scope through an interface or func value of a module type
}

// TestGuardedWritersOnly fails when code in guardedScope saves or sends without the guarded API: a direct
// file, SQL, HTTP, network or process call, or a call to code outside the scope that reaches one (D3h).
func TestGuardedWritersOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks the module")
	}
	root := moduleRoot(t)
	loadSQLFuncs(t)
	modPath := goList(t, root, "-m", "-f", "{{.Path}}")[0]
	var targets []string
	for p := range guardedScope {
		targets = append(targets, "./"+p)
	}
	fset := token.NewFileSet()
	imp, deps := exportImporter(t, root, fset, targets...)
	s := &guardScan{fset: fset, calls: map[string][]string{}, sinks: map[string][]string{}, scoped: map[string]bool{}}
	for _, pkg := range deps {
		if pkg != modPath && !strings.HasPrefix(pkg, modPath+"/") {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(pkg, modPath), "/")
		files, inScope := guardedScope[rel]
		s.check(t, imp, root, pkg, rel, inScope, files)
	}
	bad := s.report(root)
	if out := os.Getenv("GUARD_INVENTORY"); out != "" {
		var dyn []string
		for _, u := range s.dynamic {
			dyn = append(dyn, fmt.Sprintf("%s:%d\t%s\t%s", relPath(root, u.pos.Filename), u.pos.Line, shortName(u.fn), shortName(u.callee)))
		}
		sort.Strings(dyn)
		_ = os.WriteFile(out, []byte(strings.Join(bad, "\n")+"\n\n# dynamic calls (interface or func value)\n"+strings.Join(slices.Compact(dyn), "\n")+"\n"), 0o644)
	}
	if len(bad) > 0 {
		t.Fatalf("%d save or send points bypass the guarded API (phiguard/guarded.go):\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// report lists each use in scope of a sink, or of code outside the scope that reaches one.
func (s *guardScan) report(root string) []string {
	var bad []string
	reach := map[string]string{}
	for _, u := range s.inScope {
		via := u.callee
		if !sinkName(u.callee) {
			chain := s.reaches(u.callee, reach, map[string]bool{})
			if chain == "" {
				continue
			}
			via = u.callee + " -> " + chain
		}
		bad = append(bad, fmt.Sprintf("%s:%d\t%s\t%s", relPath(root, u.pos.Filename), u.pos.Line, shortName(u.fn), shortName(via)))
	}
	sort.Strings(bad)
	return slices.Compact(bad)
}

// exportImporter type-checks against the compiler's export data of targets and their dependencies, in
// dependency order.
func exportImporter(t *testing.T, root string, fset *token.FileSet, targets ...string) (types.Importer, []string) {
	t.Helper()
	exports := map[string]string{}
	var deps []string
	for _, line := range goList(t, root, append([]string{"-deps", "-export", "-f", "{{.ImportPath}}\t{{.Export}}"}, targets...)...) {
		f := strings.Split(line, "\t")
		exports[f[0]] = f[1]
		deps = append(deps, f[0])
	}
	return importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	}), deps
}

func sinkName(name string) bool { return strings.HasPrefix(name, "sink:") }

// guardAPI reports a function or method of the guarded API, such as (*phiguard.Stmt).Exec.
func guardAPI(name string) bool {
	return strings.HasPrefix(strings.TrimLeft(name, "(*"), "github.com/Boom-Vitt/obserp/internal/phiguard.")
}

// reaches returns the call chain from fn to a sink, or "" when fn never reaches one.
func (s *guardScan) reaches(fn string, memo map[string]string, seen map[string]bool) string {
	if c, ok := memo[fn]; ok {
		return c
	}
	if seen[fn] || s.scoped[fn] || guardAPI(fn) { // no allow-list: only the guarded API itself (D3i)
		return "" // a scoped function's own sinks are reported where they are; the guarded API is the gate
	}
	seen[fn] = true
	chain := ""
	if len(s.sinks[fn]) > 0 {
		chain = s.sinks[fn][0]
	} else {
		for _, c := range s.calls[fn] {
			if sub := s.reaches(c, memo, seen); sub != "" {
				chain = shortName(c) + " -> " + sub
				break
			}
		}
	}
	memo[fn] = chain
	return chain
}

func (s *guardScan) check(t *testing.T, imp types.Importer, root, pkg, rel string, inScope bool, scopeFiles []string) {
	t.Helper()
	dir := filepath.Join(root, rel)
	names := goList(t, root, "-f", "{{range .GoFiles}}{{.}}\n{{end}}{{range .CgoFiles}}{{.}}\n{{end}}", "./"+rel)
	var files []*ast.File
	for _, n := range names {
		if n == "" {
			continue
		}
		f, err := parser.ParseFile(s.fset, filepath.Join(dir, n), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	s.checkFiles(t, imp, pkg, files, inScope, scopeFiles)
}

func (s *guardScan) checkFiles(t *testing.T, imp types.Importer, pkg string, files []*ast.File, inScope bool, scopeFiles []string) {
	t.Helper()
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Defs: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: imp, FakeImportC: true, Error: func(error) {}}
	if _, err := conf.Check(pkg, s.fset, files, info); err != nil && inScope {
		t.Fatalf("type-check %s: %v", pkg, err)
	}
	for _, f := range files {
		fileInScope := inScope && (scopeFiles == nil || slices.Contains(scopeFiles, filepath.Base(s.fset.Position(f.Pos()).Filename)))
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if obj, _ := info.Defs[d.Name].(*types.Func); obj != nil && d.Body != nil {
					s.walk(d.Body, obj.FullName(), fileInScope, info)
				}
			case *ast.GenDecl:
				// a package-level var is a function its readers call: var save = os.WriteFile (D3i)
				for _, sp := range d.Specs {
					vs, ok := sp.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, n := range vs.Names {
						if v, ok := info.Defs[n].(*types.Var); ok {
							for _, e := range vs.Values {
								s.walk(e, varKey(v), fileInScope, info)
							}
						}
					}
				}
			}
		}
	}
}

// walk records what fn (a function, or a package var's initializer) calls or takes as a value.
func (s *guardScan) walk(body ast.Node, fn string, fileInScope bool, info *types.Info) {
	if fileInScope {
		s.scoped[fn] = true
	}
	var guarded [][2]token.Pos // func literals passed to phiguard.Call or Do
	called := map[*ast.Ident]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			return true
		}
		pos := n.Pos()
		inGuard := slices.ContainsFunc(guarded, func(r [2]token.Pos) bool { return pos >= r[0] && pos < r[1] })
		use := func(callee string) {
			if fileInScope {
				s.inScope = append(s.inScope, sinkUse{s.fset.Position(pos), callee, fn})
			}
		}
		note := func(callee, sink, dynamic string) {
			switch {
			case strings.HasPrefix(sink, "sink:send "): // a send the guarded callbacks may run
				if !inGuard {
					use(sink)
				}
			case sink != "":
				s.sinks[fn] = append(s.sinks[fn], sink)
				use(sink)
			case callee != "": // inside a guard too: the guard screens the texts it names, not what a callee writes
				s.calls[fn] = append(s.calls[fn], callee)
				if !guardAPI(callee) {
					use(callee)
				}
			case dynamic != "" && fileInScope:
				s.dynamic = append(s.dynamic, sinkUse{s.fset.Position(pos), dynamic, fn})
			}
		}
		if id, ok := n.(*ast.Ident); ok {
			switch o := info.Uses[id].(type) {
			case *types.Func:
				// a sink or module function taken as a value (alias, method value, callback, struct field) is
				// called later, where no scan sees it: the reference is the use
				if !called[id] {
					note(s.classifyFunc(o, nil, info))
				}
			case *types.Var:
				if o.Pkg() != nil && o.Parent() == o.Pkg().Scope() && strings.HasPrefix(o.Pkg().Path(), "github.com/Boom-Vitt/") {
					note(varKey(o), "", "")
				}
			}
			return true
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id := funIdent(call)
		if id != nil {
			called[id] = true
		}
		if f, ok := info.Uses[id].(*types.Func); ok && guardedCallbacks[f.FullName()] && len(call.Args) > 0 {
			if lit, ok := call.Args[len(call.Args)-1].(*ast.FuncLit); ok {
				guarded = append(guarded, [2]token.Pos{lit.Pos(), lit.End()})
			}
		}
		note(s.classify(call, info))
		return true
	})
}

// varKey names a package-level var like a function, so a call chain can run through it.
func varKey(v *types.Var) string { return v.Pkg().Path() + "." + v.Name() }

// funIdent is the name a call goes through: f, x.f, f[T] or x.f[T].
func funIdent(call *ast.CallExpr) *ast.Ident {
	fun := ast.Unparen(call.Fun)
	if ix, ok := fun.(*ast.IndexExpr); ok {
		fun = ix.X
	} else if ix, ok := fun.(*ast.IndexListExpr); ok {
		fun = ix.X
	}
	switch fun := fun.(type) {
	case *ast.Ident:
		return fun
	case *ast.SelectorExpr:
		return fun.Sel
	}
	return nil
}

// classify names a call: a sink ("sink:<what>", "sink:send <what>" for one the guarded callbacks may run), a
// static callee in the module, or another dynamic call.
func (s *guardScan) classify(call *ast.CallExpr, info *types.Info) (callee, sink, dynamic string) {
	id := funIdent(call)
	if id == nil {
		return "", "", ""
	}
	fn, ok := info.Uses[id].(*types.Func)
	if !ok {
		if v, ok := info.Uses[id].(*types.Var); ok && v.Pkg() != nil && strings.HasPrefix(v.Pkg().Path(), "github.com/Boom-Vitt/") {
			// a func value that takes a context reaches a model, a store or a service: TaskLLMFunc,
			// EmbedderFunc, BenchmarkChatFunc, PageOCRFunc, ReadMedia, SummarizeFunc
			if sig, ok := v.Type().Underlying().(*types.Signature); ok && sig.Params().Len() > 0 &&
				types.TypeString(sig.Params().At(0).Type(), nil) == "context.Context" {
				return "", "sink:send func value " + v.Name(), ""
			}
			return "", "", "func value " + v.Name()
		}
		return "", "", ""
	}
	return s.classifyFunc(fn, call, info)
}

// classifyFunc names fn called by call, or taken as a value when call is nil: a value is a sink whenever a
// call to it could be one, since its arguments are not known.
func (s *guardScan) classifyFunc(fn *types.Func, call *ast.CallExpr, info *types.Info) (callee, sink, dynamic string) {
	name := fn.FullName()
	path := ""
	if fn.Pkg() != nil {
		path = fn.Pkg().Path()
	}
	sig, _ := fn.Type().(*types.Signature)
	method := sig != nil && sig.Recv() != nil
	if sinkFuncs[name] {
		if name == "os.OpenFile" && call != nil && len(call.Args) > 1 && constInt(info, call.Args[1]) == int64(os.O_RDONLY) {
			return "", "", ""
		}
		return "", "sink:" + name, ""
	}
	switch {
	case path == "os/exec" && (fn.Name() == "Command" || fn.Name() == "CommandContext"):
		return "", "sink:" + name, ""
	case path == "net/http" && (fn.Name() == "NewRequest" || fn.Name() == "NewRequestWithContext"):
		if call != nil {
			i := len(call.Args) - 3 // method, url, body are the last three
			if isNil(info, call.Args[i+2]) && constStr(info, call.Args[i+1]) != nil {
				return "", "", "" // a body-less request to a fixed URL carries nothing
			}
		}
		return "", "sink:" + name, ""
	case (path == "net/http" && (fn.Name() == "Get" || fn.Name() == "Head")) ||
		name == "(*net/http.Client).Get" || name == "(*net/http.Client).Head":
		if call != nil && constStr(info, call.Args[len(call.Args)-1]) != nil {
			return "", "", ""
		}
		return "", "sink:" + name, ""
	case method && slices.Contains(sqlMethods, fn.Name()) && (path == "database/sql" ||
		strings.HasPrefix(path, "github.com/jackc/pgx") || strings.HasPrefix(path, "github.com/ncruces/go-sqlite3")):
		if call != nil && sqlStoresNothing(info, call) {
			return "", "", ""
		}
		return "", "sink:" + name, ""
	case method && isInterfaceRecv(sig) && strings.HasPrefix(path, "github.com/Boom-Vitt/"):
		if slices.Contains(sqlMethods, fn.Name()) && (call == nil || !sqlStoresNothing(info, call)) || reWriteMethod.MatchString(fn.Name()) {
			return "", "sink:send " + name, ""
		}
		return "", "", "interface " + name
	case strings.HasPrefix(path, "github.com/Boom-Vitt/"):
		return name, "", ""
	}
	return "", "", ""
}

// sqlStoresNothing: the statement is fixed text with no values, or a read whose values only filter.
func sqlStoresNothing(info *types.Info, call *ast.CallExpr) bool {
	for i, a := range call.Args {
		q := constStr(info, a)
		if q == nil {
			if tv := info.Types[a]; tv.Type != nil && types.Identical(tv.Type.Underlying(), types.Typ[types.String]) {
				return false // the statement text is built at run time
			}
			continue
		}
		rest := len(call.Args) - i - 1
		if reSQLDelete.MatchString(*q) {
			return !reSQLWrite.MatchString(strings.TrimSpace(*q)[len("delete"):])
		}
		return rest == 0 || sqlReadOnly(*q)
	}
	return false
}

// sqlReadOnly: a read that writes nothing. A function it calls writes unless db/migrations creates it
// STABLE or IMMUTABLE (SELECT public.data_factory(...) writes); an unknown function named with a schema
// writes, an unknown bare name (count, lower) is built in.
func sqlReadOnly(q string) bool {
	if !reSQLRead.MatchString(q) || reSQLWrite.MatchString(q) {
		return false
	}
	for _, m := range reSQLCall.FindAllStringSubmatch(q, -1) {
		writes, known := sqlFuncWrites[strings.ToLower(m[2])]
		if writes || !known && m[1] != "" {
			return false
		}
	}
	return true
}

func isInterfaceRecv(sig *types.Signature) bool {
	_, ok := sig.Recv().Type().Underlying().(*types.Interface)
	return ok
}

func constStr(info *types.Info, e ast.Expr) *string {
	if tv := info.Types[e]; tv.Value != nil && tv.Value.Kind() == constant.String {
		v := constant.StringVal(tv.Value)
		return &v
	}
	return nil
}

func constInt(info *types.Info, e ast.Expr) int64 {
	if tv := info.Types[e]; tv.Value != nil && tv.Value.Kind() == constant.Int {
		v, _ := constant.Int64Val(tv.Value)
		return v
	}
	return -1
}

func isNil(info *types.Info, e ast.Expr) bool {
	tv := info.Types[e]
	return tv.IsNil()
}

func shortName(s string) string { return strings.ReplaceAll(s, "github.com/Boom-Vitt/obserp/", "") }

func relPath(root, p string) string {
	if r, err := filepath.Rel(root, p); err == nil {
		return r
	}
	return p
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(strings.TrimSpace(string(out)))
}

func goList(t *testing.T, root string, args ...string) []string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = root
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %v: %v", args, err)
	}
	var lines []string
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}
