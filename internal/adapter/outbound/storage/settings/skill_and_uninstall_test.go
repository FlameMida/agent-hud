package settings_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/BurntSushi/toml"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

func isolatedSettingsEnv(t *testing.T) (map[string]string, string) {
	t.Helper()
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":                       tmp,
		"XDG_CONFIG_HOME":            filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":             filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":              filepath.Join(tmp, "data"),
		"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
		"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
		"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(tmp, "agy-hooks", "hooks.json"),
		"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
		"CODEX_HOME":                 filepath.Join(tmp, "codex"),
		"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
		"PATH":                       "/usr/bin:/bin",
	}
	return env, tmp
}

func makeFakePiPackage(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "adapters", "pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "adapters", "pi", "index.ts"), []byte("export default function() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mustSHA256(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

type fakeWrongDataLease struct{ dir string }

func (f fakeWrongDataLease) Release()        {}
func (f fakeWrongDataLease) DataDir() string { return f.dir }

func TestManagedSkillProtectsSymlinkParentSymlinkAndUnregisteredSameContent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privilege on Windows")
	}
	env, tmp := isolatedSettingsEnv(t)
	embeddedSkill, err := agenthud.PiPackageFS.ReadFile("skills/agent-hud/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}

	// Claude: file symlink
	extClaudeSkill := filepath.Join(tmp, "ext-claude-skill.md")
	if err := os.WriteFile(extClaudeSkill, []byte("custom-claude"), 0o600); err != nil {
		t.Fatal(err)
	}
	claudeSkillDir := filepath.Join(env["CLAUDE_CONFIG_DIR"], "skills", "agent-hud")
	if err := os.MkdirAll(claudeSkillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	claudeSkillPath := filepath.Join(claudeSkillDir, "SKILL.md")
	if err := os.Symlink(extClaudeSkill, claudeSkillPath); err != nil {
		t.Fatal(err)
	}

	// Agy: parent directory symlink
	extAgySkillsRoot := filepath.Join(tmp, "ext-agy-skills-root")
	if err := os.MkdirAll(filepath.Join(extAgySkillsRoot, "agent-hud"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extAgySkillsRoot, "agent-hud", "SKILL.md"), []byte("custom-agy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(extAgySkillsRoot, env["ANTIGRAVITY_SKILLS_DIR"]); err != nil {
		t.Fatal(err)
	}

	// Codex: unregistered regular file with identical content to embedded SKILL.md
	codexSkillDir := filepath.Join(env["CODEX_HOME"], "skills", "agent-hud")
	if err := os.MkdirAll(codexSkillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	codexSkillPath := filepath.Join(codexSkillDir, "SKILL.md")
	if err := os.WriteFile(codexSkillPath, embeddedSkill, 0o600); err != nil {
		t.Fatal(err)
	}

	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"),
	)

	// Read-only Inspect and InspectWireState must create zero dirs/locks under XDG_DATA_HOME.
	for _, h := range []string{"claude", "agy", "codex"} {
		if _, err := store.Inspect(h); err != nil {
			t.Fatalf("Inspect(%s): %v", h, err)
		}
		if _, err := store.InspectWireState(h); err != nil {
			t.Fatalf("InspectWireState(%s): %v", h, err)
		}
	}
	if _, err := os.Stat(env["XDG_DATA_HOME"]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only Inspect created data dir: %v", err)
	}

	bin := "/usr/local/bin/agent-hud"
	for _, h := range []string{"claude", "agy", "codex"} {
		res, err := store.WireWithOptions(h, bin, port.WireOptions{})
		if err != nil {
			t.Fatalf("WireWithOptions(%s): %v", h, err)
		}
		if res.SkillStatus != "foreign_preserved" {
			t.Fatalf("Wire(%s) SkillStatus = %q, want foreign_preserved", h, res.SkillStatus)
		}
		sr, err := store.EnsureManagedSkillOnly(h)
		if err != nil {
			t.Fatalf("EnsureManagedSkillOnly(%s): %v", h, err)
		}
		if sr.Status != "foreign_preserved" || sr.Updated {
			t.Fatalf("EnsureManagedSkillOnly(%s) = %+v, want foreign_preserved updated=false", h, sr)
		}
	}

	// UnwireForUninstall with real DataExclusiveLease (zero self-conflict) preserves all 3 files verbatim.
	lease, err := paths.AcquireDataExclusiveLease(env)
	if err != nil {
		t.Fatalf("AcquireDataExclusiveLease: %v", err)
	}
	defer lease.Release()

	for _, h := range []string{"claude", "agy", "codex"} {
		uRes, err := store.UnwireForUninstall(h, port.HostUninstallOptions{DataLease: lease})
		if err != nil || uRes.Status == "failed" {
			t.Fatalf("UnwireForUninstall(%s) = (%+v, %v)", h, uRes, err)
		}
	}
	if fi, err := os.Lstat(claudeSkillPath); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("claude skill symlink altered or deleted: err=%v", err)
	}
	if b, err := os.ReadFile(filepath.Join(extAgySkillsRoot, "agent-hud", "SKILL.md")); err != nil || string(b) != "custom-agy" {
		t.Fatalf("agy skill altered: %q err=%v", string(b), err)
	}
	if b, err := os.ReadFile(codexSkillPath); err != nil || string(b) != string(embeddedSkill) {
		t.Fatalf("codex unregistered skill altered or deleted: err=%v", err)
	}
}

func TestManagedSkillOptOutNoDriftUpgradeRollbackAndPiRecoveryStateMachine(t *testing.T) {
	env, tmp := isolatedSettingsEnv(t)
	v1FS := fstest.MapFS{
		"package.json":              &fstest.MapFile{Data: []byte(`{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`)},
		"adapters/pi/index.ts":      &fstest.MapFile{Data: []byte("export default 1;\n")},
		"skills/agent-hud/SKILL.md": &fstest.MapFile{Data: []byte("# skill v1\n")},
	}
	v2FS := fstest.MapFS{
		"package.json":              &fstest.MapFile{Data: []byte(`{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`)},
		"adapters/pi/index.ts":      &fstest.MapFile{Data: []byte("export default 2;\n")},
		"skills/agent-hud/SKILL.md": &fstest.MapFile{Data: []byte("# skill v2\n")},
	}
	bin := "/usr/local/bin/agent-hud"

	// (a) Claude --no-skill sets skillOptOut=true, wireStateDrift==false, doctor --fix skips, plain wire re-enables.
	storeV1 := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(v1FS, "1.0.0"))
	res, err := storeV1.WireWithOptions("claude", bin, port.WireOptions{})
	if err != nil || res.SkillStatus != "installed_managed" {
		t.Fatalf("claude initial wire = (%+v, %v)", res, err)
	}
	resOpt, err := storeV1.WireWithOptions("claude", bin, port.WireOptions{SkipSkill: true})
	if err != nil || resOpt.SkillStatus != "skipped_opt_out" {
		t.Fatalf("claude --no-skill = (%+v, %v)", resOpt, err)
	}
	stOpt, err := storeV1.Inspect("claude")
	if err != nil {
		t.Fatal(err)
	}
	if stOpt.SkillStatus != "skipped_opt_out" || stOpt.WireStateDrift {
		t.Fatalf("claude opt-out drift mismatch: %+v", stOpt)
	}
	// doctor --fix skips outdated skill when opted out.
	storeV2 := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(v2FS, "2.0.0"))
	srOpt, err := storeV2.EnsureManagedSkillOnly("claude")
	if err != nil || srOpt.Status != "skipped_opt_out" || srOpt.Updated {
		t.Fatalf("EnsureManagedSkillOnly while opt-out = (%+v, %v)", srOpt, err)
	}
	// Re-wire without --no-skill clears skillOptOut and upgrades.
	resRe, err := storeV2.WireWithOptions("claude", bin, port.WireOptions{})
	if err != nil || resRe.SkillStatus != "installed_managed" {
		t.Fatalf("claude re-wire = (%+v, %v)", resRe, err)
	}
	wsClaude, err := storeV2.InspectWireState("claude")
	if err != nil || wsClaude.SkillOptOut || wsClaude.SkillSHA256 != mustSHA256([]byte("# skill v2\n")) {
		t.Fatalf("claude wire-state after re-wire: %+v err=%v", wsClaude, err)
	}

	// (b) Codex upgrade write failure preserves skillManaged=true + old SHA; wire-state write failure rolls back SKILL.md;
	// after fault cleared, real RepairService produces host.codex.skill=="fixed".
	if _, err := storeV1.WireWithOptions("codex", bin, port.WireOptions{}); err != nil {
		t.Fatalf("codex v1 wire: %v", err)
	}
	v1SHA := mustSHA256([]byte("# skill v1\n"))
	codexSkillPath := filepath.Join(env["CODEX_HOME"], "skills", "agent-hud", "SKILL.md")

	storeFailSkill := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(v2FS, "2.0.0"),
		settings.WithWriteAtomicHook(func(target string, _ []byte) error {
			if strings.HasSuffix(filepath.ToSlash(target), "skills/agent-hud/SKILL.md") {
				return errors.New("injected skill write err")
			}
			return nil
		}),
	)
	if _, err := storeFailSkill.EnsureManagedSkillOnly("codex"); err == nil {
		t.Fatalf("expected skill write error")
	}
	wsAfterFail, err := storeV2.InspectWireState("codex")
	if err != nil || !wsAfterFail.SkillManaged || wsAfterFail.SkillSHA256 != v1SHA || wsAfterFail.SkillLastStatus != "error" {
		t.Fatalf("codex wire-state must preserve managed=true & old SHA on upgrade write error: %+v err=%v", wsAfterFail, err)
	}

	// wire-state write failure after SKILL.md update rolls back SKILL.md to v1.
	storeFailWS := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(v2FS, "2.0.0"),
		settings.WithWriteAtomicHook(func(target string, _ []byte) error {
			if strings.HasSuffix(filepath.ToSlash(target), "wire-state/codex.json") {
				return errors.New("injected wire-state write err")
			}
			return nil
		}),
	)
	if _, err := storeFailWS.EnsureManagedSkillOnly("codex"); err == nil {
		t.Fatalf("expected wire-state write error")
	}
	skillBytesAfterRollback, _ := os.ReadFile(codexSkillPath)
	if string(skillBytesAfterRollback) != "# skill v1\n" {
		t.Fatalf("SKILL.md was not rolled back on wire-state failure: got %q", string(skillBytesAfterRollback))
	}

	// Fresh install wire-state write failure removes newly created SKILL.md so it is never left unregistered.
	_ = os.Remove(codexSkillPath)
	if _, err := storeFailWS.EnsureManagedSkillOnly("codex"); err == nil {
		t.Fatalf("expected fresh skill wire-state write error")
	}
	if _, err := os.Lstat(codexSkillPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("newly created SKILL.md was not removed on wire-state failure: err=%v", err)
	}

	// Real RepairService updates codex skill to v2 with action host.codex.skill=="fixed".
	docSvc := app.NewDoctorService("2.0.0", nil, nil, storeV2)
	repSvc := app.NewRepairService("2.0.0", bin, nil, storeV2, docSvc, nil, nil)
	rep, err := repSvc.Repair(t.Context(), "codex", tmp)
	if err != nil {
		t.Fatalf("Repair codex: %v", err)
	}
	foundCodexSkillFixed := false
	for _, a := range rep.Actions {
		if a.ID == "host.codex.skill" && a.Status == "fixed" {
			foundCodexSkillFixed = true
		}
	}
	if !foundCodexSkillFixed {
		t.Fatalf("expected host.codex.skill=fixed, got %+v", rep.Actions)
	}

	// (c) Pi 6 recovery scenarios:
	t.Run("pi_multiset_deferred_backup_and_trailing_space", func(t *testing.T) {
		pEnv, pTmp := isolatedSettingsEnv(t)
		wsNoSpace := makeFakePiPackage(t, filepath.Join(pTmp, "ws"))
		altName := "ws "
		if runtime.GOOS == "windows" {
			// Win32 strips trailing spaces from directory names; keep testing Pi multiset recovery with a distinct path.
			altName = "ws-alt"
		}
		wsSpace := makeFakePiPackage(t, filepath.Join(pTmp, altName))
		pkgB := makeFakePiPackage(t, filepath.Join(pTmp, "pkg-b"))
		managed1 := makeFakePiPackage(t, filepath.Join(pTmp, "managed-1"))
		managed2 := makeFakePiPackage(t, filepath.Join(pTmp, "managed-2"))
		managed3 := makeFakePiPackage(t, filepath.Join(pTmp, "managed-3"))

		if err := os.MkdirAll(pEnv["PI_CODING_AGENT_DIR"], 0o700); err != nil {
			t.Fatal(err)
		}
		sp := filepath.Join(pEnv["PI_CODING_AGENT_DIR"], "settings.json")
		entryA, _ := json.Marshal(map[string]any{"source": wsSpace, "skills": []string{"a"}})
		entryUnrel := json.RawMessage(`"npm:unrelated-pkg"`)
		entryB, _ := json.Marshal(pkgB)
		origPkgs := []json.RawMessage{entryA, entryUnrel, entryB, entryA}
		initDoc, _ := json.Marshal(map[string]any{"packages": origPkgs})
		if err := os.WriteFile(sp, initDoc, 0o600); err != nil {
			t.Fatal(err)
		}

		// (1) Verify pi-wire.json is written BEFORE settings.json; injecting settings.json failure rolls back pi-wire.json.
		var writeOrder []string
		pStoreOrder := settings.NewJSONSettingsStore(
			settings.WithEnv(pEnv),
			settings.WithWriteAtomicHook(func(target string, _ []byte) error {
				base := filepath.Base(target)
				writeOrder = append(writeOrder, base)
				if base == "settings.json" {
					return errors.New("injected pi settings failure")
				}
				return nil
			}),
		)
		if _, err := pStoreOrder.WireWithOptions("pi", bin, port.WireOptions{PackageDir: managed1}); err == nil {
			t.Fatalf("expected injected settings.json failure")
		}
		if len(writeOrder) < 2 || writeOrder[0] != "pi-wire.json" || writeOrder[1] != "settings.json" {
			t.Fatalf("expected pi-wire.json written before settings.json, got order %v", writeOrder)
		}
		piRecPath := filepath.Join(pEnv["XDG_DATA_HOME"], "agent-hud", "backups", "pi-wire.json")
		if _, err := os.Stat(piRecPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("pi-wire.json was not rolled back on settings.json write failure: %v", err)
		}

		// Also verify wsSpace != wsNoSpace (no TrimSpace truncation).
		pStore := settings.NewJSONSettingsStore(settings.WithEnv(pEnv))
		stBefore, err := pStore.Inspect("pi")
		if err != nil {
			t.Fatal(err)
		}
		if stBefore.Command != wsSpace || stBefore.Command == wsNoSpace {
			t.Fatalf("Inspect(pi) trimmed trailing space: got %q, want %q", stBefore.Command, wsSpace)
		}

		// Two consecutive wires with different package dirs inherit first snapshot [A, B, A].
		if _, err := pStore.WireWithOptions("pi", bin, port.WireOptions{PackageDir: managed1}); err != nil {
			t.Fatal(err)
		}
		if _, err := pStore.WireWithOptions("pi", bin, port.WireOptions{PackageDir: managed2}); err != nil {
			t.Fatal(err)
		}
		dep, err := pStore.InspectHostDependencies("pi")
		if err != nil {
			t.Fatal(err)
		}
		if dep.PiRestoreAction != "replaced_source" || len(dep.PendingRestoreDigests) != 3 {
			t.Fatalf("unexpected Pi dependency snapshot: %+v", dep)
		}

		readPkgs := func() []json.RawMessage {
			t.Helper()
			b, err := os.ReadFile(sp)
			if err != nil {
				t.Fatal(err)
			}
			var d struct {
				Packages []json.RawMessage `json:"packages"`
			}
			if err := json.Unmarshal(b, &d); err != nil {
				t.Fatal(err)
			}
			return d.Packages
		}

		// (3) Mixed state: settings already contains 1 A + unrelated + managed2 + B -> zero duplicates inserted!
		mixedDoc, _ := json.Marshal(map[string]any{"packages": []json.RawMessage{entryA, entryUnrel, json.RawMessage(`"` + filepath.ToSlash(managed2) + `"`), entryB}})
		if err := os.WriteFile(sp, mixedDoc, 0o600); err != nil {
			t.Fatal(err)
		}
		lease, err := paths.AcquireDataExclusiveLease(pEnv)
		if err != nil {
			t.Fatal(err)
		}
		uRes, err := pStore.UnwireForUninstall("pi", port.HostUninstallOptions{
			DataLease:               lease,
			PiRestoreAction:         "replaced_source",
			ExpectedRestoredDigests: dep.PendingRestoreDigests,
			DeferBackupRemoval:      true,
		})
		if err != nil || uRes.Status != "done" {
			t.Fatalf("UnwireForUninstall mixed state = (%+v, %v)", uRes, err)
		}
		gotMixed := readPkgs()
		if len(gotMixed) != 4 {
			t.Fatalf("mixed state restore len = %d, want 4: %s", len(gotMixed), gotMixed)
		}
		// pi-wire.json MUST remain because DeferBackupRemoval=true.
		if _, err := os.Stat(piRecPath); err != nil {
			t.Fatalf("pi-wire.json deleted despite DeferBackupRemoval=true: %v", err)
		}
		lease.Release()

		// (4) Mid-resume external plain wire (keeps coexisting sources) then wire --package-dir managed3 -> resume restores exact [A, unrelated, B, A].
		if _, err := pStore.WireWithOptions("pi", bin, port.WireOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(readPkgs()) != 4 {
			t.Fatalf("plain wire collapsed coexisting user sources: %s", readPkgs())
		}
		if _, err := pStore.WireWithOptions("pi", bin, port.WireOptions{PackageDir: managed3}); err != nil {
			t.Fatal(err)
		}
		lease2, err := paths.AcquireDataExclusiveLease(pEnv)
		if err != nil {
			t.Fatal(err)
		}
		uRes2, err := pStore.UnwireForUninstall("pi", port.HostUninstallOptions{
			DataLease:               lease2,
			PiRestoreAction:         "replaced_source",
			ExpectedRestoredDigests: dep.PendingRestoreDigests,
			DeferBackupRemoval:      true,
		})
		if err != nil || uRes2.Status != "done" {
			t.Fatalf("resume UnwireForUninstall = (%+v, %v)", uRes2, err)
		}
		gotResumed := readPkgs()
		wantJSON, _ := json.Marshal(origPkgs)
		gotJSON, _ := json.Marshal(gotResumed)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("resumed packages mismatch:\ngot:  %s\nwant: %s", gotJSON, wantJSON)
		}

		// FinalizeHostUninstall removes deferred pi-wire.json.
		if err := pStore.FinalizeHostUninstall("pi", lease2); err != nil {
			t.Fatalf("FinalizeHostUninstall: %v", err)
		}
		if _, err := os.Stat(piRecPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("pi-wire.json not deleted by FinalizeHostUninstall: %v", err)
		}

		// (5) Unsatisfied protected count without pi-wire.json -> fail-closed Status=="failed".
		if err := os.WriteFile(sp, []byte(`{"packages":["npm:unrelated-pkg"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		uFail, _ := pStore.UnwireForUninstall("pi", port.HostUninstallOptions{
			DataLease:               lease2,
			PiRestoreAction:         "replaced_source",
			ExpectedRestoredDigests: dep.PendingRestoreDigests,
		})
		if uFail.Status != "failed" {
			t.Fatalf("expected fail-closed failed status when protected entries missing, got %+v", uFail)
		}
		lease2.Release()

		// (2) First added / migrated_legacy_npm inherits empty snapshot across second wire, unwire clears and never restores npm:agent-hud.
		for _, initCase := range []string{`{"packages":[]}`, `{"packages":["npm:agent-hud"]}`} {
			if err := os.WriteFile(sp, []byte(initCase), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(piRecPath)
			if _, err := pStore.WireWithOptions("pi", bin, port.WireOptions{PackageDir: managed1}); err != nil {
				t.Fatal(err)
			}
			if _, err := pStore.WireWithOptions("pi", bin, port.WireOptions{PackageDir: managed2}); err != nil {
				t.Fatal(err)
			}
			l3, err := paths.AcquireDataExclusiveLease(pEnv)
			if err != nil {
				t.Fatal(err)
			}
			ur, err := pStore.UnwireForUninstall("pi", port.HostUninstallOptions{DataLease: l3})
			l3.Release()
			if err != nil || ur.Status != "done" {
				t.Fatalf("unwire %s = (%+v, %v)", initCase, ur, err)
			}
			if pkgsAfter := readPkgs(); len(pkgsAfter) != 0 {
				t.Fatalf("expected empty packages after unwiring %s, got %s", initCase, pkgsAfter)
			}
		}

		// (6) Empty ExpectedRestoredDigests does not treat unwired-still-present managed entry as skipped.
		if _, err := pStore.WireWithOptions("pi", bin, port.WireOptions{PackageDir: managed1}); err != nil {
			t.Fatal(err)
		}
		l4, _ := paths.AcquireDataExclusiveLease(pEnv)
		ur4, err := pStore.UnwireForUninstall("pi", port.HostUninstallOptions{DataLease: l4, ExpectedRestoredDigests: []string{}})
		l4.Release()
		if err != nil || ur4.Status != "done" || len(readPkgs()) != 0 {
			t.Fatalf("empty ExpectedRestoredDigests must still remove managed entry: (%+v, %v) pkgs=%s", ur4, err, readPkgs())
		}
	})

	// (d) EnsureEmbeddedPiPackage preserves user-extra.txt on version upgrade.
	t.Run("ensure_embedded_pi_package_preserves_user_extra", func(t *testing.T) {
		dd := filepath.Join(tmp, "pi-extract-data")
		pkgDir, updated, err := settings.EnsureEmbeddedPiPackage(dd, v1FS, "1.0.0")
		if err != nil || !updated {
			t.Fatalf("v1 extract = (%q, %v, %v)", pkgDir, updated, err)
		}
		extraContent := "keep-me-forever"
		if err := os.WriteFile(filepath.Join(pkgDir, "user-extra.txt"), []byte(extraContent), 0o600); err != nil {
			t.Fatal(err)
		}
		pkgDir2, updated2, err := settings.EnsureEmbeddedPiPackage(dd, v2FS, "2.0.0")
		if err != nil || !updated2 {
			t.Fatalf("v2 upgrade extract = (%q, %v, %v)", pkgDir2, updated2, err)
		}
		gotInPkg, err1 := os.ReadFile(filepath.Join(pkgDir2, "user-extra.txt"))
		gotInPrev, err2 := os.ReadFile(filepath.Join(dd, "pi-package.prev", "user-extra.txt"))
		if (err1 != nil || string(gotInPkg) != extraContent) && (err2 != nil || string(gotInPrev) != extraContent) {
			t.Fatalf("user-extra.txt was deleted during pi-package upgrade (err1=%v err2=%v)", err1, err2)
		}
	})

	// (e) Exclusive DataExclusiveLease blocks normal writes with ErrUninstallInProgress,
	// while UnwireForUninstall with valid lease succeeds and nil/wrong lease fails closed.
	t.Run("data_exclusive_lease_enforcement", func(t *testing.T) {
		lEnv, lTmp := isolatedSettingsEnv(t)
		lStore := settings.NewJSONSettingsStore(settings.WithEnv(lEnv), settings.WithEmbeddedPiPackage(v1FS, "1.0.0"))
		if _, err := lStore.WireWithOptions("claude", bin, port.WireOptions{}); err != nil {
			t.Fatal(err)
		}
		lease, err := paths.AcquireDataExclusiveLease(lEnv)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Release()

		if _, err := lStore.WireWithOptions("claude", bin, port.WireOptions{}); !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("WireWithOptions under LOCK_EX = %v, want ErrUninstallInProgress", err)
		}
		if _, err := lStore.Unwire("claude"); !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("Unwire under LOCK_EX = %v, want ErrUninstallInProgress", err)
		}
		if _, err := lStore.EnsureManagedSkillOnly("claude"); !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("EnsureManagedSkillOnly under LOCK_EX = %v, want ErrUninstallInProgress", err)
		}
		if _, _, err := settings.EnsureEmbeddedPiPackage(paths.DataDir(lEnv), v1FS, "1.0.0"); !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("EnsureEmbeddedPiPackage under LOCK_EX = %v, want ErrUninstallInProgress", err)
		}
		if _, err := lStore.UnwireForUninstall("claude", port.HostUninstallOptions{DataLease: nil}); err == nil {
			t.Fatalf("UnwireForUninstall with nil lease must fail")
		}
		if _, err := lStore.UnwireForUninstall("claude", port.HostUninstallOptions{DataLease: fakeWrongDataLease{dir: filepath.Join(lTmp, "other")}}); err == nil {
			t.Fatalf("UnwireForUninstall with mismatched lease DataDir must fail")
		}
		ur, err := lStore.UnwireForUninstall("claude", port.HostUninstallOptions{DataLease: lease})
		if err != nil || ur.Status != "done" {
			t.Fatalf("UnwireForUninstall with valid lease = (%+v, %v)", ur, err)
		}
	})
}

func TestAgyUnwireStage2WriteFailureCanonicalAliasCollisionAndRollback(t *testing.T) {
	env, _ := isolatedSettingsEnv(t)
	bin := "/usr/local/bin/agent-hud"
	store := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"))
	if _, err := store.Wire("agy", bin, false); err != nil {
		t.Fatal(err)
	}
	agySettings := filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json")
	agyHooks := env["ANTIGRAVITY_HOOKS_PATH"]
	origSettings, _ := os.ReadFile(agySettings)

	// (1) Fail stage-2 hooks.json write -> Unwire returns error, settings.json byte-identical, wire-state kept.
	var hooksFail atomic.Bool
	hooksFail.Store(true)
	failStore := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"),
		settings.WithWriteAtomicHook(func(target string, _ []byte) error {
			if hooksFail.Load() && filepath.Base(target) == "hooks.json" {
				return errors.New("injected hooks.json stage-2 failure")
			}
			return nil
		}),
	)
	if _, err := failStore.Unwire("agy"); err == nil {
		t.Fatalf("expected Agy Unwire to fail on stage-2 hooks write error")
	}
	afterSettings, _ := os.ReadFile(agySettings)
	if string(afterSettings) != string(origSettings) {
		t.Fatalf("Agy settings.json was not rolled back byte-for-byte")
	}
	wsPath := filepath.Join(env["XDG_DATA_HOME"], "agent-hud", "wire-state", "agy.json")
	if _, err := os.Stat(wsPath); err != nil {
		t.Fatalf("wire-state/agy.json deleted despite stage-2 failure: %v", err)
	}

	// Non-ENOENT read error on hooks.json (replace file with directory) must not be swallowed.
	hooksFail.Store(false)
	_ = os.Remove(agyHooks)
	if err := os.MkdirAll(agyHooks, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Unwire("agy"); err == nil {
		t.Fatalf("expected Agy Unwire to return error when hooks.json is unreadable directory")
	}

	// (2) Canonical path alias collision: ANTIGRAVITY_HOOKS_PATH points to settings.json (direct & via symlink).
	cEnv, _ := isolatedSettingsEnv(t)
	cSettings := filepath.Join(cEnv["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json")
	cEnv["ANTIGRAVITY_HOOKS_PATH"] = cSettings
	cStore := settings.NewJSONSettingsStore(settings.WithEnv(cEnv))
	if _, err := cStore.WireWithOptions("agy", bin, port.WireOptions{}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "collision") {
		t.Fatalf("WireWithOptions direct alias = %v, want collision error", err)
	}
	if _, err := cStore.Unwire("agy"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "collision") {
		t.Fatalf("Unwire direct alias = %v, want collision error", err)
	}
	lease, err := paths.AcquireDataExclusiveLease(cEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if _, err := cStore.UnwireForUninstall("agy", port.HostUninstallOptions{DataLease: lease}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "collision") {
		t.Fatalf("UnwireForUninstall direct alias = %v, want collision error", err)
	}

	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(filepath.Dir(cSettings), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cSettings, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		symHooks := filepath.Join(cEnv["HOME"], "hooks-link.json")
		if err := os.Symlink(cSettings, symHooks); err != nil {
			t.Fatal(err)
		}
		cEnv["ANTIGRAVITY_HOOKS_PATH"] = symHooks
		sStore := settings.NewJSONSettingsStore(settings.WithEnv(cEnv))
		if _, err := sStore.UnwireForUninstall("agy", port.HostUninstallOptions{DataLease: lease}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "collision") {
			t.Fatalf("UnwireForUninstall symlink alias = %v, want collision error", err)
		}
	}
}

func TestCodexWireReplaceUninstallFullProviderRoundTripAndInlineParentTable(t *testing.T) {
	bin := "/usr/local/bin/agent-hud"

	roundTripCases := []struct {
		name      string
		initial   string
		replace   bool
		wantCheck func(t *testing.T, after map[string]any, raw string)
	}{
		{
			name:    "explicit_default_string",
			initial: "[tui]\nstatus_line_provider = \"default\"\n",
			replace: false,
			wantCheck: func(t *testing.T, after map[string]any, raw string) {
				tui, _ := after["tui"].(map[string]any)
				if tui["status_line_provider"] != "default" {
					t.Fatalf("expected restored default, got %#v\n%s", tui, raw)
				}
			},
		},
		{
			name:    "inline_parent_table_default",
			initial: "tui = { status_line_provider = \"default\", theme = \"dark\" }\n",
			replace: false,
			wantCheck: func(t *testing.T, after map[string]any, raw string) {
				tui, _ := after["tui"].(map[string]any)
				if tui["status_line_provider"] != "default" || tui["theme"] != "dark" {
					t.Fatalf("inline parent table default round-trip failed: %#v\n%s", tui, raw)
				}
			},
		},
		{
			name:    "inline_parent_table_nested_foreign_with_extra",
			initial: "tui = { status_line_provider = { server = \"other\", tool = \"x\", extra = 1 }, theme = \"dark\" }\n",
			replace: true,
			wantCheck: func(t *testing.T, after map[string]any, raw string) {
				tui, _ := after["tui"].(map[string]any)
				if tui["theme"] != "dark" {
					t.Fatalf("theme lost: %#v", tui)
				}
				prov, _ := tui["status_line_provider"].(map[string]any)
				if prov["server"] != "other" || prov["tool"] != "x" || prov["extra"] != int64(1) {
					t.Fatalf("nested foreign provider lost extra field: %#v\n%s", prov, raw)
				}
			},
		},
		{
			name:    "absent_provider",
			initial: "[tui]\ntheme = \"dark\"\n",
			replace: false,
			wantCheck: func(t *testing.T, after map[string]any, raw string) {
				tui, _ := after["tui"].(map[string]any)
				if _, exists := tui["status_line_provider"]; exists {
					t.Fatalf("expected absent provider after unwire, got %#v\n%s", tui, raw)
				}
			},
		},
		{
			name:    "third_party_table_with_extra_fields",
			initial: "[tui.status_line_provider]\nserver = \"third\"\ntool = \"bar\"\npriority = 9\n",
			replace: true,
			wantCheck: func(t *testing.T, after map[string]any, raw string) {
				tui, _ := after["tui"].(map[string]any)
				prov, _ := tui["status_line_provider"].(map[string]any)
				if prov["server"] != "third" || prov["tool"] != "bar" || prov["priority"] != int64(9) {
					t.Fatalf("third-party table extra lost: %#v\n%s", prov, raw)
				}
			},
		},
		{
			name:    "unknown_non_standard_provider_value",
			initial: "[tui]\nstatus_line_provider = 42\n",
			replace: true,
			wantCheck: func(t *testing.T, after map[string]any, raw string) {
				tui, _ := after["tui"].(map[string]any)
				if tui["status_line_provider"] != int64(42) {
					t.Fatalf("unknown provider 42 not preserved: %#v\n%s", tui, raw)
				}
			},
		},
	}

	for _, tc := range roundTripCases {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := isolatedSettingsEnv(t)
			cfgPath := filepath.Join(env["CODEX_HOME"], "config.toml")
			if err := os.MkdirAll(env["CODEX_HOME"], 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfgPath, []byte(tc.initial), 0o600); err != nil {
				t.Fatal(err)
			}
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			if _, err := store.Wire("codex", bin, tc.replace); err != nil {
				t.Fatalf("Wire failed: %v", err)
			}
			wiredRaw, _ := os.ReadFile(cfgPath)
			var wiredDoc map[string]any
			if _, err := toml.Decode(string(wiredRaw), &wiredDoc); err != nil {
				t.Fatalf("wired TOML invalid: %v\n%s", err, string(wiredRaw))
			}
			if _, err := store.Unwire("codex"); err != nil {
				t.Fatalf("Unwire failed: %v", err)
			}
			afterRaw, _ := os.ReadFile(cfgPath)
			var afterDoc map[string]any
			if _, err := toml.Decode(string(afterRaw), &afterDoc); err != nil {
				t.Fatalf("unwired TOML invalid: %v\n%s", err, string(afterRaw))
			}
			tc.wantCheck(t, afterDoc, string(afterRaw))
		})
	}

	// (6) Foreign takeover after wire -> UnwireForUninstall only consumes MCP, keeps foreign provider,
	// features.tui_extensions_statusline=true, and unconsumed provider backup fields.
	t.Run("partial_foreign_provider_keeps_feature_and_backup", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		cfgPath := filepath.Join(env["CODEX_HOME"], "config.toml")
		if err := os.MkdirAll(env["CODEX_HOME"], 0o700); err != nil {
			t.Fatal(err)
		}
		orig := "[tui]\nstatus_line_provider = { server = \"orig\", tool = \"t\", k = 1 }\n\n[mcp_servers.agent-hud]\nurl = \"https://remote.example/mcp\"\n"
		if err := os.WriteFile(cfgPath, []byte(orig), 0o600); err != nil {
			t.Fatal(err)
		}
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		if _, err := store.Wire("codex", bin, true); err != nil {
			t.Fatal(err)
		}
		// Simulate third-party takeover of provider after wire.
		takeover := "[features]\ntui_extensions_statusline = true\n\n[tui]\nstatus_line_provider = { server = \"newforeign\", tool = \"z\" }\n\n[mcp_servers.agent-hud]\ncommand = \"/usr/local/bin/agent-hud\"\nargs = [\"mcp\"]\n"
		if err := os.WriteFile(cfgPath, []byte(takeover), 0o600); err != nil {
			t.Fatal(err)
		}
		lease, err := paths.AcquireDataExclusiveLease(env)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Release()
		uRes, err := store.UnwireForUninstall("codex", port.HostUninstallOptions{DataLease: lease})
		if err != nil || uRes.Status != "partial_foreign_preserved" {
			t.Fatalf("expected partial_foreign_preserved, got (%+v, %v)", uRes, err)
		}
		afterRaw, _ := os.ReadFile(cfgPath)
		var doc map[string]any
		if _, err := toml.Decode(string(afterRaw), &doc); err != nil {
			t.Fatal(err)
		}
		feat, _ := doc["features"].(map[string]any)
		if feat["tui_extensions_statusline"] != true {
			t.Fatalf("tui_extensions_statusline must remain true: %#v", feat)
		}
		tui, _ := doc["tui"].(map[string]any)
		prov, _ := tui["status_line_provider"].(map[string]any)
		if prov["server"] != "newforeign" {
			t.Fatalf("foreign provider overwritten: %#v", prov)
		}
		mcps, _ := doc["mcp_servers"].(map[string]any)
		ah, _ := mcps["agent-hud"].(map[string]any)
		if ah["url"] != "https://remote.example/mcp" {
			t.Fatalf("expected original remote MCP restored, got %#v", ah)
		}
		bp := filepath.Join(env["XDG_DATA_HOME"], "agent-hud", "backups", "codex-statusline.json")
		bRaw, err := os.ReadFile(bp)
		if err != nil {
			t.Fatalf("expected codex-statusline.json preserved for unconsumed provider backup: %v", err)
		}
		if !strings.Contains(string(bRaw), "orig") {
			t.Fatalf("unconsumed provider backup missing orig: %s", string(bRaw))
		}
	})

	// (7) Agy foreign statusLine + orca-status preserved while owned agent-hud hooks stripped.
	t.Run("agy_partial_foreign_preserves_orca_status_and_strips_owned_hooks", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		if _, err := store.Wire("agy", bin, false); err != nil {
			t.Fatal(err)
		}
		agySettings := filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json")
		if err := os.WriteFile(agySettings, []byte(`{"statusLine":{"type":"command","command":"other-hud"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		hRaw, _ := os.ReadFile(env["ANTIGRAVITY_HOOKS_PATH"])
		var hDoc map[string]any
		_ = json.Unmarshal(hRaw, &hDoc)
		hDoc["orca-status"] = map[string]any{"enabled": true}
		hOut, _ := json.Marshal(hDoc)
		_ = os.WriteFile(env["ANTIGRAVITY_HOOKS_PATH"], hOut, 0o600)

		lease, _ := paths.AcquireDataExclusiveLease(env)
		defer lease.Release()
		uRes, err := store.UnwireForUninstall("agy", port.HostUninstallOptions{DataLease: lease})
		if err != nil || uRes.Status != "partial_foreign_preserved" {
			t.Fatalf("expected partial_foreign_preserved, got (%+v, %v)", uRes, err)
		}
		hAfterRaw, _ := os.ReadFile(env["ANTIGRAVITY_HOOKS_PATH"])
		var hAfter map[string]any
		_ = json.Unmarshal(hAfterRaw, &hAfter)
		if _, hasOwned := hAfter["agent-hud"]; hasOwned {
			t.Fatalf("owned agent-hud hooks not stripped: %s", string(hAfterRaw))
		}
		if _, hasOrca := hAfter["orca-status"]; !hasOrca {
			t.Fatalf("orca-status lost: %s", string(hAfterRaw))
		}
	})

	// (8) ConflictDigest changes when foreign slots change and blocks mismatched RequireConflictDigestMatch.
	t.Run("conflict_digest_blocks_tamper", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		agySettings := filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json")
		_ = os.MkdirAll(filepath.Dir(agySettings), 0o700)
		_ = os.MkdirAll(filepath.Dir(env["ANTIGRAVITY_HOOKS_PATH"]), 0o700)
		_ = os.WriteFile(agySettings, []byte(`{"statusLine":{"type":"command","command":"foreign-a"}}`), 0o600)
		_ = os.WriteFile(env["ANTIGRAVITY_HOOKS_PATH"], []byte(`{"agent-hud":{"Stop":[{"type":"command","command":"foreign-hook-1"}]}}`), 0o600)

		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		st1, err := store.Inspect("agy")
		if err != nil || st1.ConflictDigest == "" {
			t.Fatalf("expected non-empty ConflictDigest: %+v err=%v", st1, err)
		}
		// Tamper Agy hooks slot.
		_ = os.WriteFile(env["ANTIGRAVITY_HOOKS_PATH"], []byte(`{"agent-hud":{"Stop":[{"type":"command","command":"foreign-hook-2"}]}}`), 0o600)
		st2, _ := store.Inspect("agy")
		if st2.ConflictDigest == st1.ConflictDigest {
			t.Fatalf("ConflictDigest did not change after Agy hooks tamper")
		}
		if _, err := store.WireWithOptions("agy", bin, port.WireOptions{
			Replace:                    true,
			ExpectedConflictDigest:     st1.ConflictDigest,
			RequireConflictDigestMatch: true,
		}); !errors.Is(err, port.ErrForeignStatusLine) {
			t.Fatalf("expected ErrForeignStatusLine on stale ConflictDigest, got %v", err)
		}

		// Codex remote MCP and unknown provider tamper also change ConflictDigest and block stale digest.
		codexCfg := filepath.Join(env["CODEX_HOME"], "config.toml")
		_ = os.MkdirAll(filepath.Dir(codexCfg), 0o700)
		_ = os.WriteFile(codexCfg, []byte("[tui]\nstatus_line_provider = { foo = 1 }\n[mcp_servers.agent-hud]\nurl = \"https://a.example\"\n"), 0o600)
		cs1, err := store.Inspect("codex")
		if err != nil || cs1.ConflictDigest == "" {
			t.Fatalf("expected codex ConflictDigest: %+v err=%v", cs1, err)
		}
		_ = os.WriteFile(codexCfg, []byte("[tui]\nstatus_line_provider = { foo = 2 }\n[mcp_servers.agent-hud]\nurl = \"https://b.example\"\n"), 0o600)
		cs2, _ := store.Inspect("codex")
		if cs2.ConflictDigest == cs1.ConflictDigest {
			t.Fatalf("codex ConflictDigest did not change after tamper")
		}
		if _, err := store.WireWithOptions("codex", bin, port.WireOptions{
			Replace:                    true,
			ExpectedConflictDigest:     cs1.ConflictDigest,
			RequireConflictDigestMatch: true,
		}); !errors.Is(err, port.ErrForeignStatusLine) {
			t.Fatalf("expected ErrForeignStatusLine on stale codex ConflictDigest, got %v", err)
		}
	})
}

func TestInspectHostDependenciesSnapshotPiCodexPluginAndCanonicalHooks(t *testing.T) {
	env, tmp := isolatedSettingsEnv(t)
	store := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"))

	// Codex with enabled plugin "agent-hud@marketplace" and ambiguous/missing bare agent-hud in PATH.
	_ = os.MkdirAll(env["CODEX_HOME"], 0o700)
	_ = os.WriteFile(filepath.Join(env["CODEX_HOME"], "config.toml"), []byte("[plugins.\"agent-hud@official\"]\nenabled = true\n"), 0o600)
	codexDep, err := store.InspectHostDependencies("codex")
	if err != nil {
		t.Fatal(err)
	}
	if !codexDep.ProbeComplete || !codexDep.PluginEnabled || !codexDep.ReferencesManagedBinary {
		t.Fatalf("unexpected codex plugin dep: %+v", codexDep)
	}

	// Pi custom package implicitly references managed binary; missing file traces to existing ancestor.
	customPi := makeFakePiPackage(t, filepath.Join(tmp, "custom-pi"))
	_ = os.MkdirAll(env["PI_CODING_AGENT_DIR"], 0o700)
	piDoc, _ := json.Marshal(map[string]any{"packages": []string{customPi}})
	_ = os.WriteFile(filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json"), piDoc, 0o600)
	piDep, err := store.InspectHostDependencies("pi")
	if err != nil {
		t.Fatal(err)
	}
	if !piDep.ProbeComplete || !piDep.ReferencesManagedBinary {
		t.Fatalf("unexpected pi dep: %+v", piDep)
	}

	// Missing claude settings file resolves via existing ancestor (ProbeComplete=true).
	claudeDep, err := store.InspectHostDependencies("claude")
	if err != nil {
		t.Fatal(err)
	}
	if !claudeDep.ProbeComplete || claudeDep.ResolvedSettingsTarget == "" {
		t.Fatalf("missing claude settings should still resolve cleanly: %+v", claudeDep)
	}

	if runtime.GOOS != "windows" {
		// Broken symlink fails closed (ProbeComplete=false).
		_ = os.MkdirAll(env["CLAUDE_CONFIG_DIR"], 0o700)
		_ = os.Symlink(filepath.Join(tmp, "does-not-exist-target"), filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json"))
		brokenDep, err := store.InspectHostDependencies("claude")
		if err != nil {
			t.Fatal(err)
		}
		if brokenDep.ProbeComplete {
			t.Fatalf("broken symlink must set ProbeComplete=false: %+v", brokenDep)
		}

		// Agy independent ResolvedSettingsTarget and ResolvedHooksTarget follow symlinks.
		realS := filepath.Join(tmp, "real-agy-settings.json")
		realH := filepath.Join(tmp, "real-agy-hooks.json")
		_ = os.WriteFile(realS, []byte(`{}`), 0o600)
		_ = os.WriteFile(realH, []byte(`{}`), 0o600)
		_ = os.MkdirAll(env["ANTIGRAVITY_CLI_CONFIG_DIR"], 0o700)
		_ = os.MkdirAll(filepath.Dir(env["ANTIGRAVITY_HOOKS_PATH"]), 0o700)
		_ = os.Symlink(realS, filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json"))
		_ = os.Symlink(realH, env["ANTIGRAVITY_HOOKS_PATH"])
		agyDep, err := store.InspectHostDependencies("agy")
		if err != nil {
			t.Fatal(err)
		}
		evalS, _ := filepath.EvalSymlinks(realS)
		evalH, _ := filepath.EvalSymlinks(realH)
		if !agyDep.ProbeComplete || agyDep.ResolvedSettingsTarget != evalS || agyDep.ResolvedHooksTarget != evalH {
			t.Fatalf("agy resolved targets mismatch: got (%q, %q) want (%q, %q) dep=%+v", agyDep.ResolvedSettingsTarget, agyDep.ResolvedHooksTarget, evalS, evalH, agyDep)
		}
	}

	// Zero lock/data directory created during read-only inspection.
	if _, err := os.Stat(env["XDG_DATA_HOME"]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("InspectHostDependencies created data dir: %v", err)
	}
}

func TestEnsureManagedSkillAndPiPackageForUpdateSurfaceForeignSkillAndCorruptWireState(t *testing.T) {
	setupStableBin := func(t *testing.T, env map[string]string) port.ExpectedBinaryIdentity {
		t.Helper()
		srcDir := t.TempDir()
		binName := "agent-hud"
		if runtime.GOOS == "windows" {
			binName = "agent-hud.exe"
		}
		binBytes := []byte("#!/bin/sh\necho 2.2.0\n")
		srcBin := filepath.Join(srcDir, binName)
		if err := os.WriteFile(srcBin, binBytes, 0o755); err != nil {
			t.Fatal(err)
		}
		installEnv := make(map[string]string, len(env)+1)
		for k, v := range env {
			installEnv[k] = v
		}
		installEnv["AGENT_HUD_NO_MODIFY_PATH"] = "1"
		bm := paths.NewBinaryManager(paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }))
		if res, err := bm.InstallToStable(t.Context(), "2.2.0", installEnv); err != nil {
			t.Fatalf("InstallToStable: %v (res=%+v)", err, res)
		}
		return port.ExpectedBinaryIdentity{
			Version: "2.2.0",
			SHA256:  mustSHA256(binBytes),
		}
	}

	// (a) Host settings absent, standalone third-party Agy SKILL.md exists -> skipped (foreign_preserved), zero writes.
	t.Run("standalone_foreign_agy_skill_preserved_zero_writes", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		expected := setupStableBin(t, env)
		skillDir := filepath.Join(env["ANTIGRAVITY_SKILLS_DIR"], "agent-hud")
		if err := os.MkdirAll(skillDir, 0o700); err != nil {
			t.Fatal(err)
		}
		skillFile := filepath.Join(skillDir, "SKILL.md")
		origSkill := []byte("# custom third-party skill\n")
		if err := os.WriteFile(skillFile, origSkill, 0o600); err != nil {
			t.Fatal(err)
		}

		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		act, err := store.EnsureManagedSkillForUpdate("agy", expected)
		if err != nil || act.Status != "skipped" || act.Message != "foreign_preserved" {
			t.Fatalf("EnsureManagedSkillForUpdate(agy) = (%+v, %v), want skipped/foreign_preserved", act, err)
		}
		after, _ := os.ReadFile(skillFile)
		if string(after) != string(origSkill) {
			t.Fatalf("third-party SKILL.md mutated: %q", string(after))
		}
		wsPath := filepath.Join(paths.DataDir(env), "wire-state", "agy.json")
		if _, sErr := os.Lstat(wsPath); !os.IsNotExist(sErr) {
			t.Fatalf("expected zero wire-state writes, but %s exists (err=%v)", wsPath, sErr)
		}
	})

	// (b) Host settings absent, corrupt wire-state/agy.json -> failed (corrupt_wire_state: ...).
	t.Run("corrupt_agy_wire_state_surfaces_failure", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		expected := setupStableBin(t, env)
		wsDir := filepath.Join(paths.DataDir(env), "wire-state")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsDir, "agy.json"), []byte("{corrupt wire state"), 0o600); err != nil {
			t.Fatal(err)
		}

		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		act, err := store.EnsureManagedSkillForUpdate("agy", expected)
		if err == nil || act.Status != "failed" || !strings.HasPrefix(act.Message, "corrupt_wire_state:") {
			t.Fatalf("EnsureManagedSkillForUpdate(agy corrupt ws) = (%+v, %v), want failed with corrupt_wire_state: prefix", act, err)
		}
	})

	// (c) pi-package absent, corrupt wire-state/pi.json -> failed (corrupt_wire_state: ...).
	t.Run("corrupt_pi_wire_state_surfaces_failure", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		expected := setupStableBin(t, env)
		wsDir := filepath.Join(paths.DataDir(env), "wire-state")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsDir, "pi.json"), []byte("{corrupt pi wire state"), 0o600); err != nil {
			t.Fatal(err)
		}

		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		act, err := store.EnsureManagedPiPackageForUpdate(expected)
		if err == nil || act.Status != "failed" || !strings.HasPrefix(act.Message, "corrupt_wire_state:") {
			t.Fatalf("EnsureManagedPiPackageForUpdate(corrupt ws) = (%+v, %v), want failed with corrupt_wire_state: prefix", act, err)
		}
	})
}

func TestEnrichInspectStatusPreservesCorruptAndUnreadableWireState(t *testing.T) {
	checkHost := func(t *testing.T, host string, unreadable bool) {
		t.Helper()
		env, _ := isolatedSettingsEnv(t)
		wsDir := filepath.Join(paths.DataDir(env), "wire-state")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		wsFile := filepath.Join(wsDir, host+".json")
		if unreadable {
			if err := os.WriteFile(wsFile, []byte(`{"host":"`+host+`"}`), 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(wsFile, 0o600) })
		} else {
			if err := os.WriteFile(wsFile, []byte("{corrupt wire-state json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		st, err := store.Inspect(host)
		if err != nil {
			t.Fatalf("Inspect(%s) unexpected error: %v", host, err)
		}
		if !st.WireStatePresent || !st.WireStateDrift || st.WireStateError == "" || !strings.Contains(st.StatusMessage, "corrupt_wire_state:") {
			t.Fatalf("Inspect(%s, unreadable=%v) = %+v, want WireStatePresent=true WireStateDrift=true WireStateError!=\"\" and StatusMessage with corrupt_wire_state:", host, unreadable, st)
		}
		rawJSON, _ := json.Marshal(st)
		var stMap map[string]any
		if err := json.Unmarshal(rawJSON, &stMap); err != nil {
			t.Fatal(err)
		}
		for k := range stMap {
			if strings.EqualFold(k, "wireStateError") {
				t.Fatalf("HostWireStatus.WireStateError leaked into public JSON: %s", string(rawJSON))
			}
		}
	}

	t.Run("agy_corrupt_json", func(t *testing.T) { checkHost(t, "agy", false) })
	t.Run("pi_corrupt_json", func(t *testing.T) { checkHost(t, "pi", false) })
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		t.Run("agy_unreadable_0000", func(t *testing.T) { checkHost(t, "agy", true) })
		t.Run("pi_unreadable_0000", func(t *testing.T) { checkHost(t, "pi", true) })
	}
}
