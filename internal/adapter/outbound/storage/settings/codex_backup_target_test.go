package settings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// codexEnv returns an isolated environment in which Codex reads its config.toml from codexHome.
func codexEnv(home, codexHome string) map[string]string {
	env := isolatedEnv(home, filepath.Join(home, "xdg-config"))
	env["CODEX_HOME"] = codexHome
	return env
}

// TestCodexBackupIsPerConfigFile pins the codex side of the per-settings-file backup: two CODEX_HOME
// directories under one account never overwrite each other's provider backup, and each unwire
// restores its own provider. (The record used to be one file per host, so the second wire --replace
// silently discarded the first directory's backup, and unwire of the first directory restored the
// second one's provider into it.)
func TestCodexBackupIsPerConfigFile(t *testing.T) {
	home := t.TempDir()
	dirA, dirB := filepath.Join(home, "A"), filepath.Join(home, "B")
	spA, spB := filepath.Join(dirA, "config.toml"), filepath.Join(dirB, "config.toml")
	docA := "[tui]\nstatus_line_provider = { server = \"other-a\", tool = \"statusline\" }\n"
	docB := "[tui]\nstatus_line_provider = { server = \"other-b\", tool = \"statusline\" }\n"
	writeFile(t, spA, docA)
	writeFile(t, spB, docB)
	sA := settings.NewJSONSettingsStore(settings.WithEnv(codexEnv(home, dirA)))
	sB := settings.NewJSONSettingsStore(settings.WithEnv(codexEnv(home, dirB)))

	resA, err := sA.WireWithOptions("codex", testBin, port.WireOptions{Replace: true})
	if err != nil {
		t.Fatalf("wire A: %v", err)
	}
	resB, err := sB.WireWithOptions("codex", testBin, port.WireOptions{Replace: true})
	if err != nil {
		t.Fatalf("wire B: %v", err)
	}
	if resA.BackupPath == "" || resB.BackupPath == "" || resA.BackupPath == resB.BackupPath {
		t.Fatalf("two config.toml must get two backups: A=%q B=%q", resA.BackupPath, resB.BackupPath)
	}
	if want := settings.BackupFileName("codex", resA.SettingsPath); filepath.Base(resA.BackupPath) != want {
		t.Fatalf("backup A = %q, want the target-keyed name %q", resA.BackupPath, want)
	}
	// Each directory is reported only its own backup.
	for _, c := range []struct {
		name  string
		store *settings.JSONSettingsStore
	}{{"A", sA}, {"B", sB}} {
		st, err := c.store.Inspect("codex")
		if err != nil {
			t.Fatalf("inspect %s: %v", c.name, err)
		}
		if !st.BackupExists {
			t.Fatalf("inspect %s must report its own backup: %+v", c.name, st)
		}
	}
	// Unwire A then B: each restores its own provider. (codex unwire leaves the [features] flag
	// wire turned on behind, as it always did, so the file is compared by its provider line.)
	unA, err := sA.Unwire("codex")
	if err != nil || !unA.RestoredBackup || unA.RestoredCommand != "other-a/statusline" {
		t.Fatalf("unwire A = %+v err=%v, want its own provider restored", unA, err)
	}
	if got := readFileT(t, spA); !strings.Contains(got, `status_line_provider = { server = "other-a", tool = "statusline" }`) || strings.Contains(got, "other-b") {
		t.Fatalf("A after unwire must carry its own provider and nobody else's:\n%s", got)
	}
	unB, err := sB.Unwire("codex")
	if err != nil || !unB.RestoredBackup || unB.RestoredCommand != "other-b/statusline" {
		t.Fatalf("unwire B = %+v err=%v, want its own provider restored", unB, err)
	}
	if got := readFileT(t, spB); !strings.Contains(got, `status_line_provider = { server = "other-b", tool = "statusline" }`) || strings.Contains(got, "other-a") {
		t.Fatalf("B after unwire must carry its own provider and nobody else's:\n%s", got)
	}
}

// TestCodexLegacyRecordIsRestoredOnlyIntoAFileThatWiresAgentHUD pins the witness for a record of
// an earlier build (the per-host codex-statusline.json, which cannot say which CODEX_HOME it is
// for). Such a record is restored only while the current config still carries agent-hud's own
// provider entry — what a wire of THIS file put there — and is otherwise left alone: nothing
// restored, nothing consumed. It used to be restored into any config.toml of the host, so a
// directory that was never wired --replace got another directory's provider written into it and
// the only backup deleted.
func TestCodexLegacyRecordIsRestoredOnlyIntoAFileThatWiresAgentHUD(t *testing.T) {
	home := t.TempDir()
	dirA, dirB := filepath.Join(home, "A"), filepath.Join(home, "B")
	spA, spB := filepath.Join(dirA, "config.toml"), filepath.Join(dirB, "config.toml")
	writeFile(t, spA, "[tui]\nstatus_line_provider = { server = \"belongstoA\", tool = \"hud\" }\n")
	sA := settings.NewJSONSettingsStore(settings.WithEnv(codexEnv(home, dirA)))
	res, err := sA.WireWithOptions("codex", testBin, port.WireOptions{Replace: true})
	if err != nil {
		t.Fatalf("wire A: %v", err)
	}
	// What an earlier build left on disk: the per-host name, no target.
	raw, err := os.ReadFile(res.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	delete(rec, "settingsPath")
	legacy, _ := json.MarshalIndent(rec, "", "  ")
	legacyPath := filepath.Join(home, "data", "agent-hud", "backups", "codex-statusline.json")
	writeFile(t, legacyPath, string(legacy)+"\n")
	if err := os.Remove(res.BackupPath); err != nil {
		t.Fatal(err)
	}

	// B carries the MCP server entry but the built-in provider: agent-hud did not wire it. The
	// legacy record of A must not be restored into it, and the record must be kept.
	writeFile(t, spB, "[tui]\nstatus_line_provider = \"default\"\n\n[mcp_servers.agent-hud]\ncommand = \"agent-hud\"\nargs = [\"mcp\"]\n")
	sB := settings.NewJSONSettingsStore(settings.WithEnv(codexEnv(home, dirB)))
	un, err := sB.Unwire("codex")
	if err != nil {
		t.Fatalf("unwire B: %v", err)
	}
	if un.RestoredBackup || un.RestoredCommand != "" {
		t.Fatalf("a legacy record of another config directory must not be restored into a file that does not wire agent-hud: %+v", un)
	}
	if got := readFileT(t, spB); strings.Contains(got, "belongstoA") {
		t.Fatalf("another directory's provider was written into B:\n%s", got)
	}
	if got := readFileT(t, legacyPath); got != string(legacy)+"\n" {
		t.Fatalf("the legacy record must be kept when it was not used:\n got: %q\nwant: %q", got, legacy)
	}

	// A file that DOES carry agent-hud's provider entry is the one state the witness allows: the
	// legacy record is restored there and goes with the restore (the migration path).
	writeFile(t, spA, "[tui]\nstatus_line_provider = { server = \"agent-hud\", tool = \"statusline\" }\n")
	un, err = sA.Unwire("codex")
	if err != nil {
		t.Fatalf("unwire A: %v", err)
	}
	if !un.RestoredBackup || un.RestoredCommand != "belongstoA/hud" {
		t.Fatalf("a legacy record over a file that wires agent-hud must be restored: %+v", un)
	}
	if got := readFileT(t, spA); got != "[tui]\nstatus_line_provider = { server = \"belongstoA\", tool = \"hud\" }\n" {
		t.Fatalf("A after unwire:\n%s", got)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("the legacy record must go with the restore (stat err=%v)", err)
	}
}
