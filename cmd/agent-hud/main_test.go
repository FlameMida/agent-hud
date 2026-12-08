package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// main.go must dispatch through the package-level cli.Run entry point so the
// hot-path commands (render / daemon / mcp) can take cli.Run's newFastRenderRunner
// branch (the minimal dependency graph) instead of the full preview/config/
// doctor/wire/inspect/TUI graph NewDefaultRunner builds. Calling cli.NewDefaultRunner
// directly would rebuild that graph on every statusline refresh. This structural
// guard fails the build if that regression returns; the matching guard inside
// the cli package (TestRunDispatchesHotPathToFastRunner) keeps Run itself on
// the fast runner for those three commands.
//
// The guard resolves the cli package by import path (not by the identifier text,
// which an import rename would defeat) and inspects every function in the file
// (not only main's own body), so a refactor into a helper cannot hide a direct
// Runner construction either.
func TestMainRoutesThroughPackageLevelRun(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}

	// Local name of the cli package as imported by main.go ("cli" unless renamed).
	cliPkg := ""
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if strings.HasSuffix(path, "/internal/adapter/inbound/cli") {
			cliPkg = "cli"
			if imp.Name != nil {
				cliPkg = imp.Name.Name
			}
		}
	}
	if cliPkg == "" || cliPkg == "_" {
		t.Fatal("main.go must import internal/adapter/inbound/cli")
	}

	callsRun := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || ident.Name != cliPkg {
				return true
			}
			switch sel.Sel.Name {
			case "Run":
				callsRun = true
			case "NewDefaultRunner", "NewRunner":
				t.Errorf("main.go must not construct a Runner directly (%s() calls %s.%s); use package-level %s.Run so hot-path commands take newFastRenderRunner",
					fn.Name.Name, cliPkg, sel.Sel.Name, cliPkg)
			}
			return true
		})
	}

	if !callsRun {
		t.Fatalf("main.go: no function calls %s.Run(...)", cliPkg)
	}
}
