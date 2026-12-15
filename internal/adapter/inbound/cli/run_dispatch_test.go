package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// Run must route the hot-path commands (render / daemon / mcp) through
// newFastRenderRunner, which builds only the render dependency graph. Routing
// them through NewDefaultRunner would build the preview/config/doctor/wire/
// inspect/TUI graph on every statusline refresh — the cost the fast runner
// exists to avoid. main_test.go only sees main.go, so this guard covers the
// half of the dispatch that lives here.
func TestRunDispatchesHotPathToFastRunner(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "root.go", nil, 0)
	if err != nil {
		t.Fatalf("parse root.go: %v", err)
	}
	var run *ast.FuncDecl
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "Run" && fn.Recv == nil {
			run = fn
			break
		}
	}
	if run == nil || run.Body == nil {
		t.Fatal("root.go: package-level func Run not found")
	}

	hotCommands := []string{"render", "daemon", "mcp"}
	seen := map[string]bool{}
	ast.Inspect(run.Body, func(n ast.Node) bool {
		cc, ok := n.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, e := range cc.List {
			lit, ok := e.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				continue
			}
			cmd := lit.Value[1 : len(lit.Value)-1]
			isHot := false
			for _, h := range hotCommands {
				if h == cmd {
					isHot = true
				}
			}
			if !isHot {
				continue
			}
			seen[cmd] = true
			usesFast, usesFull := false, false
			for _, stmt := range cc.Body {
				ast.Inspect(stmt, func(m ast.Node) bool {
					call, ok := m.(*ast.CallExpr)
					if !ok {
						return true
					}
					if id, ok := call.Fun.(*ast.Ident); ok {
						switch id.Name {
						case "newFastRenderRunner":
							usesFast = true
						case "NewDefaultRunner", "NewRunner":
							usesFull = true
						}
					}
					return true
				})
			}
			if !usesFast || usesFull {
				t.Errorf("Run: case %q must use newFastRenderRunner only (fast=%v full=%v)", cmd, usesFast, usesFull)
			}
		}
		return true
	})
	for _, cmd := range hotCommands {
		if !seen[cmd] {
			t.Errorf("Run must dispatch %q through newFastRenderRunner; no such case found", cmd)
		}
	}
}
