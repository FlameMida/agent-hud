package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// Each case below is a shape of ~/.codex/config.toml that once made the Codex
// TOML editor emit illegal TOML (or edit the wrong table) and was found by the
// fuzz targets in codex_toml_fuzz_test.go. These tests pin the *intended*
// behaviour in a readable form; the fuzzer only proves the invariants hold.

func newCodexStore(t *testing.T, initial string) (store *settings.JSONSettingsStore, cfgPath, binPath string) {
	t.Helper()
	tmp := t.TempDir()
	codexHome := filepath.Join(tmp, "codex-home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath = filepath.Join(codexHome, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	store = settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": dataDir,
		"CODEX_HOME":    codexHome,
	}))
	return store, cfgPath, filepath.Join(dataDir, "agent-hud", "bin", "agent-hud")
}

func mustWire(t *testing.T, store *settings.JSONSettingsStore, binPath string) {
	t.Helper()
	if _, err := store.Wire("codex", binPath, true); err != nil {
		t.Fatalf("Wire: %v", err)
	}
}

func readCfg(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func decodeCfg(t *testing.T, label, raw string) map[string]any {
	t.Helper()
	var doc map[string]any
	if _, err := toml.Decode(raw, &doc); err != nil {
		t.Fatalf("%s: output is not valid TOML: %v\n%s", label, err, raw)
	}
	return doc
}

func TestCodexWireEditsKeysInsideNestedInlineTable(t *testing.T) {
	// `mcp_servers` is a root inline table and agent-hud a nested inline table in
	// it. The editor must rewrite the entries in place instead of appending an
	// illegal [mcp_servers.agent-hud] header.
	initial := "model = \"gpt-5\"\n# keep\nmcp_servers = { other = { command = \"x\" }, agent-hud = { command = \"/old\", enabled = false } }\n"
	store, cfgPath, binPath := newCodexStore(t, initial)
	mustWire(t, store, binPath)
	out := readCfg(t, cfgPath)

	if strings.Contains(out, "[mcp_servers") {
		t.Fatalf("must not append a section header for a table defined inline:\n%s", out)
	}
	if !strings.Contains(out, "# keep") || !strings.Contains(out, "other = { command = \"x\" }") {
		t.Fatalf("sibling entries and comments must survive:\n%s", out)
	}
	mcp := decodeCfg(t, "wire", out)["mcp_servers"].(map[string]any)["agent-hud"].(map[string]any)
	if mcp["command"] != binPath || mcp["enabled"] != nil {
		t.Fatalf("agent-hud entry = %#v, want command=%s and no enabled key", mcp, binPath)
	}

	// Unwire removes exactly the agent-hud entry and keeps the rest of the line.
	if _, err := store.Unwire("codex"); err != nil {
		t.Fatalf("Unwire: %v", err)
	}
	out = readCfg(t, cfgPath)
	doc := decodeCfg(t, "unwire", out)
	if _, exists := doc["mcp_servers"].(map[string]any)["agent-hud"]; exists {
		t.Fatalf("unwire must remove the inline agent-hud entry:\n%s", out)
	}
	if !strings.Contains(out, "other = { command = \"x\" }") || !strings.Contains(out, "# keep") {
		t.Fatalf("unwire must keep the sibling entry and comment:\n%s", out)
	}
}

func TestCodexWireDoesNotMistakeDeeperTableForDottedSibling(t *testing.T) {
	// [tui.0] shares the "tui" prefix; the provider must still land in [tui].
	initial := "[tui.0]\n0 = \"\"\n"
	store, cfgPath, binPath := newCodexStore(t, initial)
	mustWire(t, store, binPath)
	out := readCfg(t, cfgPath)
	doc := decodeCfg(t, "wire", out)

	prov, ok := doc["tui"].(map[string]any)["status_line_provider"].(map[string]any)
	if !ok || prov["server"] != "agent-hud" || prov["tool"] != "statusline" {
		t.Fatalf("tui.status_line_provider = %#v, want agent-hud/statusline\n%s", doc["tui"], out)
	}
	if inner, ok := doc["tui"].(map[string]any)["0"].(map[string]any); !ok || inner["0"] != "" {
		t.Fatalf("[tui.0] must be untouched, got %#v\n%s", doc["tui"], out)
	}
}

func TestCodexWireRefusesWhenAncestorIsNotATable(t *testing.T) {
	// features/mcp_servers/tui are scalars: there is no edit that installs our keys
	// without rewriting the user's document, so wire must refuse and leave the
	// file byte-identical with an error that names the culprit.
	for _, initial := range []string{
		"features = \"x\"\n",
		"mcp_servers = \"\"\n",
		"tui = 1\n",
		"mcp_servers = []\n",
	} {
		t.Run(initial, func(t *testing.T) {
			store, cfgPath, binPath := newCodexStore(t, initial)
			_, err := store.Wire("codex", binPath, true)
			if err == nil || errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("Wire must refuse, got %v", err)
			}
			if !strings.Contains(err.Error(), "non-table") {
				t.Fatalf("error should explain the non-table ancestor, got %v", err)
			}
			if got := readCfg(t, cfgPath); got != initial {
				t.Fatalf("refused wire must not touch the file:\ngot:\n%s", got)
			}
		})
	}
}

func TestCodexWireRefusesMultiLineInlineTable(t *testing.T) {
	// Not TOML 1.0, but lenient parsers accept it. The editor cannot restructure it
	// without reformatting, so it refuses rather than redefining the table.
	initial := "tui = {\n}\n"
	store, cfgPath, binPath := newCodexStore(t, initial)
	_, err := store.Wire("codex", binPath, true)
	if err == nil {
		t.Fatal("Wire must refuse a multi-line inline table")
	}
	if got := readCfg(t, cfgPath); got != initial {
		t.Fatalf("refused wire must not touch the file:\n%s", got)
	}
}

func TestCodexEditorPreservesMixedLineEndingsInsideStrings(t *testing.T) {
	// A CRLF document may legally contain a bare LF inside a multi-line string.
	// Rendering must give every line back its own terminator, not the dominant one.
	initial := "notes = \"\"\"\r\nline one\r\n\nline two\r\n\"\"\"\r\n[tui]\r\nstatus_line = []\r\n"
	store, cfgPath, binPath := newCodexStore(t, initial)
	mustWire(t, store, binPath)
	out := readCfg(t, cfgPath)

	if !strings.Contains(out, "notes = \"\"\"\r\nline one\r\n\nline two\r\n\"\"\"") {
		t.Fatalf("multi-line string bytes must survive verbatim:\n%q", out)
	}
	if !strings.HasSuffix(out, "args = [\"mcp\"]\r\n") {
		t.Fatalf("inserted lines must use the document's CRLF terminator:\n%q", out)
	}
	decodeCfg(t, "wire", out)
}
