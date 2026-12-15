package settings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline(t *testing.T) {
	tmp := t.TempDir()
	piDir := filepath.Join(tmp, "pi-agent")
	dataHome := filepath.Join(tmp, "xdg-data")
	stableBin := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                tmp,
		"PI_CODING_AGENT_DIR": piDir,
		"XDG_DATA_HOME":       dataHome,
	}
	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.0.0-test"),
	)

	res, err := store.WireWithOptions("pi", stableBin, port.WireOptions{})
	if err != nil {
		t.Fatalf("WireWithOptions standalone pi failed: %v", err)
	}

	wantPkgDir := filepath.Join(dataHome, "agent-hud", "pi-package")
	if res.Command != wantPkgDir {
		t.Fatalf("res.Command = %q, want %q", res.Command, wantPkgDir)
	}
	if strings.Contains(res.Command, "npm:agent-hud") {
		t.Fatalf("standalone wire fell back to npm:agent-hud: %q", res.Command)
	}

	// Verify extracted files and .manifest.json exist.
	for _, rel := range []string{
		"package.json",
		"adapters/pi/index.ts",
		"adapters/pi/extension.ts",
		"adapters/pi/client.ts",
		"adapters/pi/state.ts",
		"adapters/pi/binary.ts",
		"adapters/pi/commands.ts",
		"skills/agent-hud/SKILL.md",
		".manifest.json",
	} {
		if _, err := os.Stat(filepath.Join(wantPkgDir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("extracted pi-package missing %s: %v", rel, err)
		}
	}

	// Verify settings.json contains absolute pi-package path and no npm:agent-hud.
	raw, err := os.ReadFile(filepath.Join(piDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "npm:agent-hud") {
		t.Fatalf("settings.json unexpectedly contains npm:agent-hud:\n%s", string(raw))
	}
	encodedWant, _ := json.Marshal(wantPkgDir)
	if !strings.Contains(string(raw), string(encodedWant)) {
		t.Fatalf("settings.json missing %q:\n%s", wantPkgDir, string(raw))
	}

	// Second wire with same version must be zero-write idempotent (updated=false).
	_, updated, err := settings.EnsureEmbeddedPiPackage(filepath.Join(dataHome, "agent-hud"), agenthud.PiPackageFS, "2.0.0-test")
	if err != nil {
		t.Fatalf("second EnsureEmbeddedPiPackage: %v", err)
	}
	if updated {
		t.Errorf("expected second EnsureEmbeddedPiPackage with intact manifest to be updated=false")
	}
}

func TestPiInspectAndMigrateLegacyNpmPreservesFiltersThirdPartyAndGitSource(t *testing.T) {
	t.Run("SceneA_LegacyNpmOnlyReportsUnwiredAndMigratesPreservingFilterAndThirdParty", func(t *testing.T) {
		tmp := t.TempDir()
		piDir := filepath.Join(tmp, "pi-agent")
		dataHome := filepath.Join(tmp, "xdg-data")
		if err := os.MkdirAll(piDir, 0o700); err != nil {
			t.Fatal(err)
		}
		sp := filepath.Join(piDir, "settings.json")
		initial := `{
  "packages": [
    {"source": "npm:agent-hud@1.0.0", "skills": []},
    "npm:other-pkg"
  ]
}
`
		if err := os.WriteFile(sp, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}

		env := map[string]string{
			"HOME":                tmp,
			"PI_CODING_AGENT_DIR": piDir,
			"XDG_DATA_HOME":       dataHome,
		}
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.0.0"),
		)

		// Read-only Inspect MUST report Wired=false for legacy npm:agent-hud* only.
		insp, err := store.Inspect("pi")
		if err != nil {
			t.Fatalf("Inspect pi: %v", err)
		}
		if insp.Wired {
			t.Fatalf("Inspect pi reported Wired=true for invalid legacy npm:agent-hud@1.0.0: %+v", insp)
		}

		stableBin := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")
		res, err := store.WireWithOptions("pi", stableBin, port.WireOptions{})
		if err != nil {
			t.Fatalf("Wire pi migration failed: %v", err)
		}
		wantPkgDir := filepath.Join(dataHome, "agent-hud", "pi-package")
		if res.Command != wantPkgDir {
			t.Fatalf("migrated command = %q, want %q", res.Command, wantPkgDir)
		}

		raw, _ := os.ReadFile(sp)
		var doc struct {
			Packages []json.RawMessage `json:"packages"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Packages) != 2 {
			t.Fatalf("expected 2 packages after migration, got: %s", string(raw))
		}
		var obj struct {
			Source string   `json:"source"`
			Skills []string `json:"skills"`
		}
		if err := json.Unmarshal(doc.Packages[0], &obj); err != nil || obj.Source != wantPkgDir || obj.Skills == nil || len(obj.Skills) != 0 {
			t.Fatalf("migrated object entry lost source or skills filter: %s", string(doc.Packages[0]))
		}
		var other string
		if err := json.Unmarshal(doc.Packages[1], &other); err != nil || other != "npm:other-pkg" {
			t.Fatalf("third-party package corrupted: %s", string(doc.Packages[1]))
		}

		inspAfter, err := store.Inspect("pi")
		if err != nil || !inspAfter.Wired {
			t.Fatalf("Inspect after migration = (%+v, %v), want Wired=true", inspAfter, err)
		}
	})

	t.Run("SceneB_GitSourceCoexistsWithLegacyNpmCleansNpmWithoutDuplicate", func(t *testing.T) {
		tmp := t.TempDir()
		piDir := filepath.Join(tmp, "pi-agent")
		dataHome := filepath.Join(tmp, "xdg-data")
		if err := os.MkdirAll(piDir, 0o700); err != nil {
			t.Fatal(err)
		}
		sp := filepath.Join(piDir, "settings.json")
		initial := `{
  "packages": [
    "git:github.com/FlameMida/agent-hud",
    "npm:agent-hud",
    "npm:other-pkg"
  ]
}
`
		if err := os.WriteFile(sp, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}

		env := map[string]string{
			"HOME":                tmp,
			"PI_CODING_AGENT_DIR": piDir,
			"XDG_DATA_HOME":       dataHome,
		}
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.0.0"),
		)

		stableBin := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")
		res, err := store.WireWithOptions("pi", stableBin, port.WireOptions{})
		if err != nil {
			t.Fatalf("Wire pi with existing git source failed: %v", err)
		}
		if res.Command != "git:github.com/FlameMida/agent-hud" {
			t.Fatalf("expected existing git source retained, got %q", res.Command)
		}

		raw, _ := os.ReadFile(sp)
		var doc struct {
			Packages []string `json:"packages"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal packages: %v (%s)", err, string(raw))
		}
		if len(doc.Packages) != 2 || doc.Packages[0] != "git:github.com/FlameMida/agent-hud" || doc.Packages[1] != "npm:other-pkg" {
			t.Fatalf("expected single git source + third-party pkg with legacy npm removed, got %v", doc.Packages)
		}
	})
}

func TestPiEmbeddedPackageDetectsCorruptedFileAndRecoversPreviousDir(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "agent-hud")

	// 1. Initial extract.
	pkgDir, updated, err := settings.EnsureEmbeddedPiPackage(dataDir, agenthud.PiPackageFS, "2.0.0")
	if err != nil || !updated {
		t.Fatalf("initial extract = (%q, %v, %v), want updated=true", pkgDir, updated, err)
	}

	// 2. Corrupt adapters/pi/client.ts -> EnsureEmbeddedPiPackage must detect SHA-256 mismatch and rebuild.
	clientPath := filepath.Join(pkgDir, "adapters", "pi", "client.ts")
	origClient, err := os.ReadFile(clientPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clientPath, []byte("CORRUPTED!"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, updated2, err := settings.EnsureEmbeddedPiPackage(dataDir, agenthud.PiPackageFS, "2.0.0")
	if err != nil {
		t.Fatalf("repair extract failed: %v", err)
	}
	if !updated2 {
		t.Fatalf("expected EnsureEmbeddedPiPackage to detect corrupted client.ts and rebuild (updated=true)")
	}
	repairedClient, err := os.ReadFile(clientPath)
	if err != nil || string(repairedClient) != string(origClient) {
		t.Fatalf("repaired client.ts did not match embedded source")
	}

	// 3. Simulate interrupted swap: move pi-package -> pi-package.prev so target is missing.
	prevDir := filepath.Join(dataDir, "pi-package.prev")
	if err := os.Rename(pkgDir, prevDir); err != nil {
		t.Fatal(err)
	}
	pkgDir3, updated3, err := settings.EnsureEmbeddedPiPackage(dataDir, agenthud.PiPackageFS, "2.0.0")
	if err != nil {
		t.Fatalf("recovery from pi-package.prev failed: %v", err)
	}
	if pkgDir3 != pkgDir || updated3 {
		t.Fatalf("expected instant recovery from intact pi-package.prev without re-staging, got (%q, updated=%v)", pkgDir3, updated3)
	}
	if _, err := os.Stat(clientPath); err != nil {
		t.Fatalf("recovered pi-package missing client.ts: %v", err)
	}
}
