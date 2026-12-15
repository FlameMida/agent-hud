package agenthud_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strconv"
	"strings"
	"testing"

	agenthud "github.com/FlameMida/agent-hud"
)

func TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "pi_embed.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse pi_embed.go: %v", err)
	}

	if file.Name.Name != "agenthud" {
		t.Fatalf("pi_embed.go package = %q, want agenthud", file.Name.Name)
	}

	for _, imp := range file.Imports {
		path, uErr := strconv.Unquote(imp.Path.Value)
		if uErr != nil {
			t.Fatalf("unquote import: %v", uErr)
		}
		if path != "embed" && path != "io/fs" {
			t.Errorf("pi_embed.go forbids import %q (only embed and io/fs allowed)", path)
		}
	}

	hasEmbedVar := false
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			t.Errorf("pi_embed.go forbids func declaration %q (including init())", d.Name.Name)
		case *ast.GenDecl:
			if d.Tok != token.IMPORT && d.Tok != token.VAR {
				t.Errorf("pi_embed.go forbids declaration token %v", d.Tok)
			}
			if d.Tok == token.VAR {
				hasEmbedVar = true
			}
		}
	}
	if !hasEmbedVar {
		t.Fatalf("pi_embed.go must declare embedded asset variable")
	}

	// Verify all required single-source Pi package files are embedded and free of legacy dead hints.
	requiredFiles := []string{
		"package.json",
		"adapters/pi/index.ts",
		"adapters/pi/extension.ts",
		"adapters/pi/client.ts",
		"adapters/pi/state.ts",
		"adapters/pi/binary.ts",
		"adapters/pi/commands.ts",
		"skills/agent-hud/SKILL.md",
	}
	for _, rel := range requiredFiles {
		data, rErr := fs.ReadFile(agenthud.PiPackageFS, rel)
		if rErr != nil {
			t.Errorf("PiPackageFS missing %q: %v", rel, rErr)
			continue
		}
		if len(data) == 0 {
			t.Errorf("PiPackageFS file %q is empty", rel)
		}
		if rel == "skills/agent-hud/SKILL.md" || rel == "adapters/pi/extension.ts" || rel == "adapters/pi/commands.ts" {
			text := string(data)
			if strings.Contains(text, "pi install npm:agent-hud") {
				t.Errorf("embedded %s still contains legacy 'pi install npm:agent-hud'", rel)
			}
			if strings.Contains(text, "scripts/ensure-binary.sh") {
				t.Errorf("embedded %s still contains legacy 'scripts/ensure-binary.sh'", rel)
			}
		}
	}
}
