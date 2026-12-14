package internal_test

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

const modulePrefix = "github.com/FlameMida/agent-hud/"

func TestASTArchitectureBoundaries(t *testing.T) {
	fset := token.NewFileSet()
	var violations []string

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}

		slashPath := filepath.ToSlash(path)
		isTest := strings.HasSuffix(d.Name(), "_test.go")

		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			violations = append(violations, slashPath+": parse error: "+parseErr.Error())
			return nil
		}

		// Rule 1: No func init() anywhere under internal/... (non-test business packages).
		if !isTest {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Recv == nil && fn.Name.Name == "init" {
					violations = append(violations, slashPath+": forbidden func init() in internal package")
				}
			}
		}

		// Collect import paths.
		var imports []string
		for _, imp := range file.Imports {
			unquoted, uErr := strconv.Unquote(imp.Path.Value)
			if uErr != nil {
				continue
			}
			imports = append(imports, unquoted)
		}

		// Rule 2: internal/domain/... must have zero IO/OS/exec/net and never depend on app, adapter, or charm.land.
		if strings.HasPrefix(slashPath, "domain/") {
			forbidden := []string{
				modulePrefix + "internal/adapter",
				modulePrefix + "internal/app",
				"charm.land",
				"os/exec",
				"net",
				"net/http",
				"net/url",
				"os",
				"io/fs",
				"syscall",
			}
			for _, imp := range imports {
				for _, bad := range forbidden {
					if imp == bad || strings.HasPrefix(imp, bad+"/") {
						violations = append(violations, slashPath+": domain layer forbids import "+imp)
					}
				}
			}
		}

		// Rule 3: internal/port/... must never depend on app, adapter, or charm.land.
		if strings.HasPrefix(slashPath, "port/") && !isTest {
			for _, imp := range imports {
				if strings.HasPrefix(imp, modulePrefix+"internal/adapter") ||
					strings.HasPrefix(imp, modulePrefix+"internal/app") ||
					imp == "charm.land" || strings.HasPrefix(imp, "charm.land/") {
					violations = append(violations, slashPath+": port layer forbids import "+imp)
				}
			}
		}

		// Rule 4: internal/app/... must never depend on internal/adapter/... or charm.land.
		if strings.HasPrefix(slashPath, "app/") && !isTest {
			for _, imp := range imports {
				if strings.HasPrefix(imp, modulePrefix+"internal/adapter") ||
					imp == "charm.land" || strings.HasPrefix(imp, "charm.land/") {
					violations = append(violations, slashPath+": app layer forbids import "+imp)
				}
			}
		}

		return nil
	})
	if err != nil {
		t.Fatalf("walk internal tree: %v", err)
	}

	if len(violations) > 0 {
		t.Fatalf("hexagonal architecture boundary violations:\n- %s", strings.Join(violations, "\n- "))
	}
}
