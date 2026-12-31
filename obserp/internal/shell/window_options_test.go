package shell

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestDesktopWindowSupportsNativeControls(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../../cmd/obserp/main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var app *ast.CompositeLit
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Run" {
			return true
		}
		pkg, ok := selector.X.(*ast.Ident)
		if !ok || pkg.Name != "wails" {
			return true
		}
		address, ok := call.Args[0].(*ast.UnaryExpr)
		if ok {
			app, _ = address.X.(*ast.CompositeLit)
		}
		return false
	})
	if app == nil {
		t.Fatal("desktop must pass window options to Wails")
	}
	fields := windowFields(app)
	for _, name := range []string{"DisableResize", "Frameless", "Fullscreen"} {
		if value, present := fields[name]; present {
			if flag, ok := value.(*ast.Ident); !ok || flag.Name != "false" {
				t.Errorf("%s must remain false for a normal resizable native window", name)
			}
		}
	}
	for name, want := range map[string]string{"MinWidth": "720", "MinHeight": "520"} {
		if value, ok := fields[name].(*ast.BasicLit); !ok || value.Value != want {
			t.Errorf("%s must be %s", name, want)
		}
	}
	for _, name := range []string{"MaxWidth", "MaxHeight"} {
		if value, present := fields[name]; present {
			if limit, ok := value.(*ast.BasicLit); !ok || limit.Value != "0" {
				t.Errorf("%s must be unlimited", name)
			}
		}
	}
	mac, ok := fields["Mac"].(*ast.UnaryExpr)
	if !ok {
		t.Fatal("Mac options must be non-nil or Wails disables the green window button")
	}
	macOptions, ok := mac.X.(*ast.CompositeLit)
	if !ok {
		t.Fatal("Mac options must configure native controls")
	}
	if value, present := windowFields(macOptions)["DisableZoom"]; present {
		if flag, ok := value.(*ast.Ident); !ok || flag.Name != "false" {
			t.Fatal("macOS zoom and native full screen must stay enabled")
		}
	}
}

func windowFields(literal *ast.CompositeLit) map[string]ast.Expr {
	fields := make(map[string]ast.Expr)
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok {
				fields[key.Name] = pair.Value
			}
		}
	}
	return fields
}

func TestDesktopAppBridgeIsAllowlistedAndRequiresNativeConfirm(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../../cmd/obserp/main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	allowedExported := map[string]bool{
		"ERPReady":        true,
		"ERPTarget":       true,
		"OpenERP":         true,
		"UpgradeDatabase": true,
	}
	funcs := make(map[string]*ast.FuncDecl)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 {
			continue
		}
		if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
			if recvIdent, ok := star.X.(*ast.Ident); ok && recvIdent.Name == "App" {
				funcs[fn.Name.Name] = fn
				if fn.Name.IsExported() && !allowedExported[fn.Name.Name] {
					t.Errorf("unexpected exported Wails bridge method %s on *App", fn.Name.Name)
				}
			}
		}
	}
	for name := range allowedExported {
		if funcs[name] == nil {
			t.Fatalf("missing expected *App bridge method %s", name)
		}
	}
	if !callsMethod(funcs["UpgradeDatabase"].Body, "confirmHostAction") {
		t.Fatal("upgrade must confirm before host execution")
	}
	confirmFn := funcs["confirmHostAction"]
	if confirmFn == nil || !callsSelector(confirmFn.Body, "runtime", "MessageDialog") || !usesSelector(confirmFn.Body, "runtime", "QuestionDialog") {
		t.Fatal("confirmHostAction must prompt via runtime.MessageDialog with runtime.QuestionDialog")
	}
	if !callsMethod(funcs["OpenERP"].Body, "MarkEnteredERP") {
		t.Fatal("OpenERP must permanently lock splash host actions via MarkEnteredERP")
	}

}

func callsMethod(node ast.Node, name string) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}

func callsSelector(node ast.Node, pkg, name string) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == pkg && sel.Sel.Name == name {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func usesSelector(node ast.Node, pkg, name string) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && strings.EqualFold(id.Name, pkg) && sel.Sel.Name == name {
				found = true
				return false
			}
		}
		return true
	})
	return found
}
