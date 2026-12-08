package settings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestPiSettingsWireUnwirePreservesObjectsAndCustomDir(t *testing.T) {
	tmp := t.TempDir()
	piDir := filepath.Join(tmp, "pi-agent")
	dataDir := filepath.Join(tmp, "data")
	workDir := filepath.Join(tmp, "work")
	checkoutRel := "./my-custom-checkout"
	checkoutAbs := filepath.Join(workDir, "my-custom-checkout")

	if err := os.MkdirAll(piDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(checkoutAbs, "adapters", "pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkgJSON := `{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`
	if err := os.WriteFile(filepath.Join(checkoutAbs, "package.json"), []byte(pkgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	settingsPath := filepath.Join(piDir, "settings.json")
	initial := `{
  "theme": "dark",
  "packages": [
    "npm:pi-mcp-adapter",
    {"source": "npm:pi-shannon-statusline", "skills": []}
  ]
}
`
	if err := os.WriteFile(settingsPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                tmp,
		"PI_CODING_AGENT_DIR": piDir,
		"XDG_DATA_HOME":       dataDir,
		"PWD":                 workDir,
	}
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))

	// Wire twice with relative custom checkout directory -> must resolve to absolute path and stay idempotent.
	res1, err := store.WireWithOptions("pi", filepath.Join(dataDir, "bin", "agent-hud"), port.WireOptions{
		PackageDir: checkoutRel,
		CWD:        workDir,
	})
	if err != nil {
		t.Fatalf("first wire pi failed: %v", err)
	}
	res2, err := store.WireWithOptions("pi", filepath.Join(dataDir, "bin", "agent-hud"), port.WireOptions{
		PackageDir: checkoutRel,
		CWD:        workDir,
	})
	if err != nil {
		t.Fatalf("second wire pi failed: %v", err)
	}
	if res1.Command != checkoutAbs || res2.Command != checkoutAbs {
		t.Fatalf("wire command = (%q, %q), want absolute %q", res1.Command, res2.Command, checkoutAbs)
	}

	// Verify 0600 permission, exact preservation of string + object packages, and single agent-hud entry.
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("settings.json perm = %o, want 0600", fi.Mode().Perm())
		}
	}
	rawWired, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(rawWired, &doc); err != nil {
		t.Fatalf("unmarshal wired settings.json: %v", err)
	}
	var pkgs []json.RawMessage
	if err := json.Unmarshal(doc["packages"], &pkgs); err != nil {
		t.Fatalf("unmarshal packages: %v", err)
	}
	if len(pkgs) != 3 {
		t.Fatalf("expected 3 packages (2 existing + 1 idempotent agent-hud), got %d: %s", len(pkgs), string(doc["packages"]))
	}
	// Verify object package preserved verbatim.
	var objPkg struct {
		Source string   `json:"source"`
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(pkgs[1], &objPkg); err != nil || objPkg.Source != "npm:pi-shannon-statusline" || objPkg.Skills == nil || len(objPkg.Skills) != 0 {
		t.Fatalf("third-party object package corrupted: %s", string(pkgs[1]))
	}

	// Inspect must detect wired=true even for custom directory name.
	insp, err := store.Inspect("pi")
	if err != nil {
		t.Fatalf("Inspect pi failed: %v", err)
	}
	if !insp.Wired || insp.Command != checkoutAbs {
		t.Fatalf("Inspect pi = %+v, want Wired=true Command=%q", insp, checkoutAbs)
	}

	// Delete custom checkout dir BEFORE unwire -> unwire must still remove it cleanly via pi-wire.json record!
	if err := os.RemoveAll(checkoutAbs); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Unwire("pi"); err != nil {
		t.Fatalf("Unwire pi failed: %v", err)
	}

	rawUnwired, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var docAfter map[string]json.RawMessage
	if err := json.Unmarshal(rawUnwired, &docAfter); err != nil {
		t.Fatal(err)
	}
	var pkgsAfter []json.RawMessage
	if err := json.Unmarshal(docAfter["packages"], &pkgsAfter); err != nil {
		t.Fatal(err)
	}
	if len(pkgsAfter) != 2 {
		t.Fatalf("expected 2 remaining packages after unwire, got %d: %s", len(pkgsAfter), string(docAfter["packages"]))
	}
	if string(docAfter["theme"]) != `"dark"` {
		t.Fatalf("theme key lost after unwire: %s", string(rawUnwired))
	}
}

func TestPiSettingsSSHUserInfoTildeAndObjectUpdate(t *testing.T) {
	tmp := t.TempDir()
	piDir := filepath.Join(tmp, "pi-agent")
	dataDir := filepath.Join(tmp, "data")
	tildeDir := filepath.Join(tmp, "my-tilde-checkout")
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tildeDir, "adapters", "pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tildeDir, "package.json"), []byte(`{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                tmp,
		"PI_CODING_AGENT_DIR": piDir,
		"XDG_DATA_HOME":       dataDir,
	}
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	sp := filepath.Join(piDir, "settings.json")

	// Case 1: ssh://git@github.com/FlameMida/agent-hud.git & https://user@github.com/FlameMida/agent-hud.git@v1 & ~/my-tilde-checkout
	for _, src := range []string{
		"ssh://git@github.com/FlameMida/agent-hud.git",
		"https://user@github.com/FlameMida/agent-hud.git@v1",
		"~/my-tilde-checkout",
	} {
		if err := os.WriteFile(sp, []byte(`{"packages":["`+src+`","npm:other-pkg"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		insp, err := store.Inspect("pi")
		if err != nil {
			t.Fatalf("Inspect(%q): %v", src, err)
		}
		if !insp.Wired {
			t.Fatalf("Inspect(%q) = Wired:false, want Wired:true", src)
		}
		if _, err := store.Unwire("pi"); err != nil {
			t.Fatalf("Unwire(%q): %v", src, err)
		}
		raw, _ := os.ReadFile(sp)
		var doc struct {
			Packages []string `json:"packages"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Packages) != 1 || doc.Packages[0] != "npm:other-pkg" {
			t.Fatalf("Unwire(%q) failed to remove entry cleanly: %s", src, string(raw))
		}
	}

	// Case 2: Existing object form agent-hud entry preserves its filter fields (e.g. "skills": []) on wire update.
	if err := os.WriteFile(sp, []byte(`{"packages":[{"source":"npm:agent-hud@0.1.0","skills":[]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WireWithOptions("pi", filepath.Join(dataDir, "bin", "agent-hud"), port.WireOptions{
		PackageDir: tildeDir,
	}); err != nil {
		t.Fatalf("Wire object update failed: %v", err)
	}
	rawObj, _ := os.ReadFile(sp)
	var docObj struct {
		Packages []struct {
			Source string   `json:"source"`
			Skills []string `json:"skills"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(rawObj, &docObj); err != nil || len(docObj.Packages) != 1 ||
		docObj.Packages[0].Source != tildeDir || docObj.Packages[0].Skills == nil || len(docObj.Packages[0].Skills) != 0 {
		t.Fatalf("object entry update lost filter fields: %s", string(rawObj))
	}
}
