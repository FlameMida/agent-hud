package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func buildTestAgyDBForCLI(t *testing.T, dbPath string) {
	t.Helper()
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 CLI not available")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	// Load independent T04 fixture gen_orchestrator_planner.bin so agydb would produce TokenBreakdown & CtxMax=512_000 if ever read!
	fixturePath := filepath.Join("..", "..", "outbound", "collector", "agydb", "testdata", "gen_orchestrator_planner.bin")
	rawBlob, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read agydb fixture: %v", err)
	}
	var hexBuf strings.Builder
	const hexChars = "0123456789ABCDEF"
	for _, b := range rawBlob {
		hexBuf.WriteByte(hexChars[b>>4])
		hexBuf.WriteByte(hexChars[b&0x0f])
	}
	sql := "PRAGMA journal_mode=WAL;\n" +
		"CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);\n" +
		"CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);\n" +
		"INSERT INTO gen_metadata(idx, data) VALUES(1, X'" + hexBuf.String() + "');\n"
	cmd := exec.Command(sqliteBin, dbPath)
	cmd.Stdin = strings.NewReader(sql)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sqlite3 seed failed: %v\n%s", err, string(out))
	}
}

func TestT06InspectZeroAgyDBDiscoveryBeforeT07Gate(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	cacheDir := filepath.Join(tmp, "cache")
	dataDir := filepath.Join(tmp, "data")
	agyCLIDir := filepath.Join(tmp, "agy-cli")
	wsDir := filepath.Join(tmp, "ws")
	for _, d := range []string{home, cfgDir, cacheDir, dataDir, agyCLIDir, wsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	buildTestAgyDBForCLI(t, filepath.Join(agyCLIDir, "conversations", "conv-t06-zero.db"))

	env := map[string]string{
		"HOME":                       home,
		"XDG_CONFIG_HOME":            cfgDir,
		"XDG_CACHE_HOME":             cacheDir,
		"XDG_DATA_HOME":              dataDir,
		"ANTIGRAVITY_CLI_CONFIG_DIR": agyCLIDir,
	}
	actualCacheDir := paths.CacheDir(env)

	// Seed a legacy v0 snapshot (no privacyPolicy) under the exact paths.CacheDir(env).
	now := time.Now().UTC()
	snapStore := cache.NewSessionSnapshotStoreWithClock(actualCacheDir, func() time.Time { return now })
	if err := snapStore.SaveIfChanged(port.SessionSnapshot{
		SchemaVersion:  1,
		CapturedAtUnix: now.Unix(),
		HostID:         "agy",
		SessionID:      "conv-t06-zero",
		CWD:            wsDir,
		State: hud.CanonicalState{
			HostID: "agy",
			Model:  hud.ModelInfo{ID: "gemini-4-neon", DisplayName: "Gemini 4 Neon"},
			Workspace: hud.WorkspaceInfo{
				CWD:            wsDir,
				SessionID:      "conv-t06-zero",
				ConversationID: "conv-t06-zero",
			},
			Context: hud.MetricRatio{UsedPct: 45, HasPct: true, UsedUnknown: true, PctSource: "host"},
		},
	}, now); err != nil {
		t.Fatal(err)
	}

	// Verify DB directory files before Inspect.
	convDir := filepath.Join(agyCLIDir, "conversations")
	beforeEntries, err := os.ReadDir(convDir)
	if err != nil {
		t.Fatal(err)
	}

	runner := cli.NewDefaultRunner(env)
	var out, errBuf bytes.Buffer
	code := runner.Run(context.Background(), []string{"inspect", "--host", "agy", "--session", "conv-t06-zero", "--json"}, strings.NewReader(""), &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("inspect --json exit=%d stderr=%s", code, errBuf.String())
	}

	var dto struct {
		HostID    string `json:"hostId"`
		SessionID string `json:"sessionId"`
		State     struct {
			ContextDiagnostics *hud.ContextDiagnostics `json:"contextDiagnostics"`
		} `json:"state"`
	}
	if err := json.Unmarshal(out.Bytes(), &dto); err != nil {
		t.Fatalf("unmarshal inspect JSON: %v\n%s", err, out.String())
	}
	if dto.HostID != "agy" || dto.SessionID != "conv-t06-zero" {
		t.Fatalf("unexpected inspect header: %+v", dto)
	}
	// In T06 (before T07's Inspect privacy gate lands), Inspect MUST NOT run agydb!
	// Therefore TokenBreakdown (from agy_db) MUST be nil and EffectiveLimitSource MUST NOT be "agy_db"!
	if dto.State.ContextDiagnostics != nil {
		if dto.State.ContextDiagnostics.TokenBreakdown != nil {
			t.Fatalf("T06 Inspect leaked live agydb TokenBreakdown before T07 gate: %+v", dto.State.ContextDiagnostics.TokenBreakdown)
		}
		if strings.HasPrefix(dto.State.ContextDiagnostics.EffectiveLimitSource, "agy_db") {
			t.Fatalf("T06 Inspect used agy_db before T07 gate: %+v", dto.State.ContextDiagnostics)
		}
	}

	afterEntries, err := os.ReadDir(convDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeEntries) != len(afterEntries) {
		t.Fatalf("Inspect mutated conversations/ directory: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}

	// T07 positive control via real CLI render -> inspect: authorized snapshot saved by `render`
	// ALLOWS live agydb discovery in `agent-hud inspect --json`!
	renderEnv := make(map[string]string, len(env)+1)
	for k, v := range env {
		renderEnv[k] = v
	}
	renderEnv["PWD"] = wsDir
	renderPayload, _ := json.Marshal(map[string]any{
		"conversation_id": "conv-t06-zero",
		"model":           map[string]any{"id": "orchestrator", "display_name": "Orchestrator"},
		"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 24.0},
	})
	var renderOut, renderErr bytes.Buffer
	rCode := runner.Run(context.Background(), []string{"render", "--host", "agy", "--width", "140"}, bytes.NewReader(renderPayload), &renderOut, &renderErr, renderEnv)
	if rCode != 0 {
		t.Fatalf("render exit=%d stderr=%s", rCode, renderErr.String())
	}

	var authOut, authErr bytes.Buffer
	aCode := runner.Run(context.Background(), []string{"inspect", "--host", "agy", "--session", "conv-t06-zero", "--json"}, strings.NewReader(""), &authOut, &authErr, renderEnv)
	if aCode != 0 {
		t.Fatalf("authorized inspect exit=%d stderr=%s", aCode, authErr.String())
	}
	var authDTO struct {
		HostID    string `json:"hostId"`
		SessionID string `json:"sessionId"`
		State     struct {
			ContextDiagnostics *hud.ContextDiagnostics `json:"contextDiagnostics"`
		} `json:"state"`
	}
	if err := json.Unmarshal(authOut.Bytes(), &authDTO); err != nil {
		t.Fatalf("unmarshal authorized inspect JSON: %v\n%s", err, authOut.String())
	}
	if authDTO.State.ContextDiagnostics == nil || authDTO.State.ContextDiagnostics.EffectiveLimitSource != "agy_db_orchestrator" ||
		authDTO.State.ContextDiagnostics.TokenBreakdown == nil || authDTO.State.ContextDiagnostics.TokenBreakdown.MCP != 12_000 {
		t.Fatalf("T07 authorized CLI Inspect failed to discover live agydb: %+v", authDTO.State.ContextDiagnostics)
	}
}
