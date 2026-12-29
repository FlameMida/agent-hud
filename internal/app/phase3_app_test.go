package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

var phase3AnsiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func stripPhase3ANSI(s string) string {
	return phase3AnsiRE.ReplaceAllString(s, "")
}

type phase3CountingConfigStore struct {
	port.ConfigStore
	loadCalls atomic.Int32
}

func (c *phase3CountingConfigStore) LoadEffective(cwd, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	c.loadCalls.Add(1)
	return c.ConfigStore.LoadEffective(cwd, overridePath)
}

type fixedEmitter struct {
	out []byte
	err error
}

func (f fixedEmitter) Format() string { return "uitree" }
func (f fixedEmitter) Emit(_ layout.LayoutIR, _ config.ThemeSpec, _ int) ([]byte, error) {
	return f.out, f.err
}

type spyTranscriptCollector struct {
	called atomic.Int32
}

func (s *spyTranscriptCollector) Name() string         { return "transcript" }
func (s *spyTranscriptCollector) RequiredBy() []string { return []string{"tools", "agents", "tasks"} }
func (s *spyTranscriptCollector) Collect(_ context.Context, _ *hud.CanonicalState) error {
	s.called.Add(1)
	return nil
}

func TestRenderServiceRealWidthPiSlotAndRenderFallbackZeroDiskZeroAppLock(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	wsA := filepath.Join(tmp, "wsA")
	wsB := filepath.Join(tmp, "wsB")
	wsSpace := filepath.Join(tmp, "repo ")
	wsNoSpace := filepath.Join(tmp, "repo")
	customLocDir := filepath.Join(tmp, "locales")
	dirs := []string{cfgDir, wsA, wsB, wsNoSpace, customLocDir}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, wsSpace)
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Workspace A sets capsule + paddingLeft=6.
	if err := os.WriteFile(filepath.Join(wsA, ".agent-hud.jsonc"), []byte(`{
		"theme": {"name": "capsule"},
		"layout": {"paddingLeft": 6}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Trailing-space dir sets minimal-mono + paddingLeft=8; non-space dir sets default + paddingLeft=2.
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(filepath.Join(wsSpace, ".agent-hud.jsonc"), []byte(`{
		"theme": {"name": "minimal-mono"},
		"layout": {"paddingLeft": 8}
	}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Custom locale pack that will block during RenderFallback test.
	if err := os.WriteFile(filepath.Join(customLocDir, "ja.json"), []byte(`{"hud.ctx":"BLOCKED_JA"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	enteredRead := make(chan struct{})
	releaseRead := make(chan struct{})
	var readCalls atomic.Int32
	tr, err := i18n.NewEmbedTranslatorWithReadFile(customLocDir, func(path string) ([]byte, error) {
		if readCalls.Add(1) == 1 {
			close(enteredRead)
			<-releaseRead
		}
		return os.ReadFile(path)
	})
	if err != nil {
		t.Fatal(err)
	}

	cfgStore := &phase3CountingConfigStore{ConfigStore: jsonc.NewStore(cfgDir)}
	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"pi":     pi.NewNormalizer(),
		"codex":  codex.NewNormalizer(),
	}
	svc := app.NewRenderService(hosts, cfgStore, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())

	ctx := context.Background()
	claudeStdin := []byte(`{
		"cwd": "` + filepath.ToSlash(wsB) + `",
		"model": {"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
		"context_window": {"context_window_size": 200000, "used_percentage": 40}
	}`)

	// 1. Real width parity: Claude COLUMNS=104 vs WidthOverride=100 (<110 narrow -> top=0, padL=1, w<=99 <= 100),
	//    and wide COLUMNS=124 (120 >= 110 -> padL=2, w<=118 <= 120).
	resCols, err := svc.RenderWithMeta(ctx, port.RenderRequest{
		HostID:       "claude",
		RawStdin:     claudeStdin,
		Env:          map[string]string{"COLUMNS": "104"},
		SkipSnapshot: true,
		ReadOnly:     true,
	})
	if err != nil || !resCols.EmitSucceeded {
		t.Fatalf("Render COLUMNS=104 failed: err=%v emitOK=%v", err, resCols.EmitSucceeded)
	}
	resOverride, err := svc.RenderWithMeta(ctx, port.RenderRequest{
		HostID:        "claude",
		RawStdin:      claudeStdin,
		WidthOverride: 100,
		SkipSnapshot:  true,
		ReadOnly:      true,
	})
	if err != nil || !resOverride.EmitSucceeded {
		t.Fatalf("Render WidthOverride=100 failed: err=%v emitOK=%v", err, resOverride.EmitSucceeded)
	}
	if string(resCols.Output) != string(resOverride.Output) {
		t.Fatalf("COLUMNS=104 and WidthOverride=100 outputs diverged:\nCOLS:\n%q\nOVR:\n%q", string(resCols.Output), string(resOverride.Output))
	}
	plain100 := stripPhase3ANSI(string(resCols.Output))
	lines100 := strings.Split(strings.TrimSuffix(plain100, "\n"), "\n")
	if len(lines100) < 1 || lines100[0] == "" {
		t.Fatalf("expected default paddingTop=0 content on first line without leading blank, got lines=%q", lines100)
	}
	if !strings.HasPrefix(lines100[0], " ") || strings.HasPrefix(lines100[0], "  ") {
		t.Fatalf("expected 1-space narrow left indent at 100 cols (<110), got %q", lines100[0])
	}
	for _, l := range lines100 {
		if w := uniseg.StringWidth(l); w > 99 {
			t.Fatalf("line width %d > 99 (100 - padR=1): %q", w, l)
		}
	}

	resWide120, err := svc.RenderWithMeta(ctx, port.RenderRequest{
		HostID:       "claude",
		RawStdin:     claudeStdin,
		Env:          map[string]string{"COLUMNS": "124"},
		SkipSnapshot: true,
		ReadOnly:     true,
	})
	if err != nil || !resWide120.EmitSucceeded {
		t.Fatalf("Render COLUMNS=124 failed: err=%v emitOK=%v", err, resWide120.EmitSucceeded)
	}
	lines120 := strings.Split(strings.TrimSuffix(stripPhase3ANSI(string(resWide120.Output)), "\n"), "\n")
	if len(lines120) < 1 || !strings.HasPrefix(lines120[0], "  ") {
		t.Fatalf("expected 2-space wide left indent at 120 cols (>=110), got %q", lines120)
	}
	for _, l := range lines120 {
		if w := uniseg.StringWidth(l); w > 118 {
			t.Fatalf("wide line width %d > 118 (120 - padR=2): %q", w, l)
		}
	}

	// 2. Claude COLUMNS=4 returns empty byte stream with EmitSucceeded=true.
	resCols4, err := svc.RenderWithMeta(ctx, port.RenderRequest{
		HostID:       "claude",
		RawStdin:     claudeStdin,
		Env:          map[string]string{"COLUMNS": "4"},
		SkipSnapshot: true,
		ReadOnly:     true,
	})
	if err != nil || !resCols4.EmitSucceeded || len(resCols4.Output) != 0 {
		t.Fatalf("Claude COLUMNS=4: want empty output + EmitSucceeded=true, got len=%d emitOK=%v err=%v", len(resCols4.Output), resCols4.EmitSucceeded, err)
	}

	// 3. Pi below/above suppresses paddingTop by default; explicit hostOverrides.pi.layout.paddingTop=1 restores it.
	piBelowStdin := []byte(`{"surface":"below","terminal_width":100,"model":{"display_name":"Sonnet 4.5"},"context":{"used_tokens":10000,"max_tokens":200000,"used_percentage":5}}`)
	resPiBelow, err := svc.RenderWithMeta(ctx, port.RenderRequest{
		HostID:       "pi",
		RawStdin:     piBelowStdin,
		SkipSnapshot: true,
		ReadOnly:     true,
	})
	if err != nil || !resPiBelow.EmitSucceeded {
		t.Fatalf("Pi below render failed: err=%v emitOK=%v", err, resPiBelow.EmitSucceeded)
	}
	if strings.HasPrefix(string(resPiBelow.Output), "\n") {
		t.Fatalf("Pi surface=below should suppress paddingTop=0 by default, got %q", string(resPiBelow.Output))
	}
	if resPiBelow.HudNormalHeight != 2 {
		t.Fatalf("Pi surface=below HudNormalHeight = %d, want 2", resPiBelow.HudNormalHeight)
	}

	// Now write explicit hostOverrides.pi.layout.paddingTop=1 in global config and verify top blank line is restored.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{
		"hostOverrides": {
			"pi": {"layout": {"paddingTop": 1}}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	resPiExplicit, err := svc.RenderWithMeta(ctx, port.RenderRequest{
		HostID:       "pi",
		RawStdin:     piBelowStdin,
		SkipSnapshot: true,
		ReadOnly:     true,
	})
	if err != nil || !resPiExplicit.EmitSucceeded {
		t.Fatalf("Pi below explicit paddingTop=1 failed: %v", err)
	}
	if !strings.HasPrefix(string(resPiExplicit.Output), "\n") {
		t.Fatalf("explicit hostOverrides.pi.layout.paddingTop=1 must restore top blank line, got %q", string(resPiExplicit.Output))
	}
	if resPiExplicit.HudNormalHeight != 3 {
		t.Fatalf("Pi below explicit paddingTop=1 HudNormalHeight = %d, want 3", resPiExplicit.HudNormalHeight)
	}
	// Reset global config for fallback isolation tests.
	_ = os.Remove(filepath.Join(cfgDir, "config.jsonc"))

	// 4. Uncommitted PrepareRender on wsA MUST NOT pollute lastKnownProfiles; committed wsSpace MUST NOT collide with wsNoSpace or wsB.
	prepA, err := svc.PrepareRender(ctx, port.RenderRequest{
		HostID:   "claude",
		CWD:      wsA,
		RawStdin: []byte(`{"cwd":"` + filepath.ToSlash(wsA) + `","model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil || !prepA.EmitSucceeded {
		t.Fatalf("PrepareRender wsA failed: %v", err)
	}
	// Intentionally DO NOT call prepA.Commit()!
	fbAUncommitted, err := svc.RenderFallback(port.RenderRequest{
		HostID:   "claude",
		CWD:      wsA,
		RawStdin: []byte(`{"cwd":"` + filepath.ToSlash(wsA) + `","model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil {
		t.Fatalf("RenderFallback wsA uncommitted: %v", err)
	}
	if strings.Contains(string(fbAUncommitted), "\x1b[48;2;") {
		t.Fatalf("uncommitted PrepareRender polluted RenderFallback with capsule background: %q", string(fbAUncommitted))
	}

	// Commit wsA via Render, then verify wsB does NOT inherit wsA's capsule/paddingLeft=6.
	if _, err := svc.Render(ctx, port.RenderRequest{
		HostID:       "claude",
		CWD:          wsA,
		RawStdin:     []byte(`{"cwd":"` + filepath.ToSlash(wsA) + `","model":{"display_name":"Opus 4.6"}}`),
		SkipSnapshot: true,
		ReadOnly:     true,
	}); err != nil {
		t.Fatalf("Render wsA: %v", err)
	}
	// Also warm wsSpace (paddingLeft=8) on POSIX (Win32 strips trailing spaces from directory names).
	if runtime.GOOS != "windows" {
		if _, err := svc.Render(ctx, port.RenderRequest{
			HostID:       "claude",
			CWD:          wsSpace,
			RawStdin:     []byte(`{"cwd":"` + filepath.ToSlash(wsSpace) + `","model":{"display_name":"Opus 4.6"}}`),
			SkipSnapshot: true,
			ReadOnly:     true,
		}); err != nil {
			t.Fatalf("Render wsSpace: %v", err)
		}
	}

	// Verify wsNoSpace does NOT get wsSpace's 8-space indent, and wsB does NOT get wsA's capsule!
	fbB, err := svc.RenderFallback(port.RenderRequest{
		HostID:   "claude",
		CWD:      wsB,
		RawStdin: []byte(`{"cwd":"` + filepath.ToSlash(wsB) + `","model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil {
		t.Fatalf("RenderFallback wsB: %v", err)
	}
	if strings.Contains(string(fbB), "\x1b[48;2;") {
		t.Fatalf("RenderFallback wsB leaked wsA capsule theme: %q", string(fbB))
	}
	fbNoSpace, err := svc.RenderFallback(port.RenderRequest{
		HostID:   "claude",
		CWD:      wsNoSpace,
		RawStdin: []byte(`{"cwd":"` + filepath.ToSlash(wsNoSpace) + `","model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil {
		t.Fatalf("RenderFallback wsNoSpace: %v", err)
	}
	noSpaceLines := strings.Split(strings.TrimSuffix(stripPhase3ANSI(string(fbNoSpace)), "\n"), "\n")
	if len(noSpaceLines) < 1 || !strings.HasPrefix(noSpaceLines[0], "  ") || strings.HasPrefix(noSpaceLines[0], "        ") {
		t.Fatalf("RenderFallback wsNoSpace expected 2-space indent (not wsSpace paddingLeft=8): %q", noSpaceLines)
	}

	// 5. RenderFallback zero disk IO & zero application lock wait under:
	//    - held Profile write lock
	//    - blocked custom locale pack read
	//    - existing ~/.claude/settings.json with effortLevel=xhigh
	//    - numeric timezone offset "+08:00"
	fakeHome := filepath.Join(tmp, "home")
	if err := os.MkdirAll(filepath.Join(fakeHome, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeHome, ".claude", "settings.json"), []byte(`{"effortLevel":"xhigh"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Start blocked custom locale read on "ja".
	locDone := make(chan struct{})
	go func() {
		_ = tr.Text("ja", "hud.ctx", nil)
		close(locDone)
	}()
	select {
	case <-enteredRead:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for custom locale read block")
	}

	// Hold Profile write-side lock simultaneously!
	unlockProfile := app.LockProfileWriteForTest(svc)
	loadsBefore := cfgStore.loadCalls.Load()
	readsBefore := readCalls.Load()

	fbDone := make(chan []byte, 1)
	go func() {
		out, _ := svc.RenderFallback(port.RenderRequest{
			HostID: "claude",
			CWD:    wsB,
			Env: map[string]string{
				"HOME":             fakeHome,
				"AGENT_HUD_LOCALE": "ja",
				"COLUMNS":          "104",
			},
			RawStdin: []byte(`{
				"model": {"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
				"context_window": {"context_window_size": 200000, "used_percentage": 40},
				"rate_limits": {"five_hour": {"used_percentage": 50, "resets_at": "2026-12-14T20:00:00+08:00"}}
			}`),
		})
		fbDone <- out
	}()

	var fbOut []byte
	select {
	case fbOut = <-fbDone:
	case <-time.After(200 * time.Millisecond):
		unlockProfile()
		close(releaseRead)
		t.Fatal("RenderFallback blocked on application lock (profileWriteMu or translator custom pack read)")
	}
	unlockProfile()
	close(releaseRead)
	<-locDone

	if cfgStore.loadCalls.Load() != loadsBefore {
		t.Fatalf("RenderFallback called cfgStore.LoadEffective: before=%d after=%d", loadsBefore, cfgStore.loadCalls.Load())
	}
	if readCalls.Load() != readsBefore {
		t.Fatalf("RenderFallback triggered external locale file read: before=%d after=%d", readsBefore, readCalls.Load())
	}
	plainFB := stripPhase3ANSI(string(fbOut))
	if strings.Contains(plainFB, "xhigh") {
		t.Fatalf("RenderFallback read ~/.claude/settings.json (found xhigh): %q", plainFB)
	}
	if !strings.Contains(plainFB, "Opus 4.6") {
		t.Fatalf("RenderFallback missing model output: %q", plainFB)
	}

	// 6. Real Codex RenderFallback MUST use DisklessNormalizer (ZERO config.toml reads) AND
	//    reconcile context through shared pure ResolvePhysicalContextWindow + ReconcileContextBudget!
	var codexCfgReads atomic.Int32
	codexNorm := codex.NewNormalizer(codex.WithConfigFileReader(func(path string) ([]byte, error) {
		codexCfgReads.Add(1)
		<-releaseRead
		return nil, os.ErrNotExist
	}))
	codexSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codexNorm},
		cfgStore, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
	)
	codexOut, codexErr := codexSvc.RenderFallback(port.RenderRequest{
		HostID: "codex",
		RawStdin: []byte(`{
			"thread": {
				"id": "thr-fb",
				"model": {"id": "gpt-5.4", "display_name": "GPT-5.4"},
				"usage": {"context": {"used_tokens": 100000, "context_window_size": 258400}}
			}
		}`),
		WidthOverride: 140,
		CWD:           wsB,
		Format:        "ansi",
		Env:           map[string]string{"CODEX_HOME": tmp},
	})
	if codexErr != nil {
		t.Fatalf("Codex RenderFallback failed: %v", codexErr)
	}
	if codexCfgReads.Load() != 0 {
		t.Fatalf("Codex RenderFallback read config.toml (%d times), want 0!", codexCfgReads.Load())
	}
	if plainCodex := stripPhase3ANSI(string(codexOut)); !strings.Contains(plainCodex, "39% 100k/258.4k") {
		t.Fatalf("Codex RenderFallback reconciled context mismatch (want 39%% 100k/258.4k), got:\n%s", plainCodex)
	}
}

func TestPreviewServiceWorkspaceInvalidParityAndCLIThemePrecedence(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	wsBad := filepath.Join(tmp, "ws-bad")
	wsGood := filepath.Join(tmp, "ws-good")
	for _, d := range []string{cfgDir, wsBad, wsGood} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Global config: nord theme + explicit model color #FF5500 + codex hostOverride capsule.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{
		"theme": {
			"name": "nord",
			"colors": {
				"model": "#FF5500"
			}
		},
		"hostOverrides": {
			"codex": {
				"theme": {"name": "capsule"}
			}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Broken workspace config triggers ErrWorkspaceConfigInvalid.
	if err := os.WriteFile(filepath.Join(wsBad, ".agent-hud.jsonc"), []byte(`{ "layout": { "paddingLeft": null } }`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, _ := i18n.NewEmbedTranslator("")
	builder := layout.NewBuilder(tr)
	ansiEm := ansi.NewEmitter()
	uiEm := uitree.NewEmitter()

	previewSvc := app.NewPreviewService(cfgStore, builder, ansiEm, tr)
	previewSvc.SetNamedEmitter("uitree", uiEm)
	renderSvc := app.NewRenderService(map[string]port.HostNormalizer{"claude": claude.NewNormalizer()}, cfgStore, nil, nil, nil, builder, ansiEm, tr)

	ctx := context.Background()
	// 1. ErrWorkspaceConfigInvalid parity: both Preview and Render retain global nord + #FF5500 (RGB 255;85;0 and nord project #8fbcbb = 143;188;187).
	prevBad, err := previewSvc.Preview(ctx, port.PreviewRequest{HostID: "claude", CWD: wsBad, Width: 120})
	if err != nil {
		t.Fatalf("Preview wsBad: %v", err)
	}
	rendBad, err := renderSvc.Render(ctx, port.RenderRequest{
		HostID:        "claude",
		CWD:           wsBad,
		WidthOverride: 120,
		RawStdin:      []byte(`{"model":{"display_name":"Opus 4.6"},"context_window":{"context_window_size":200000,"used_percentage":10}}`),
		SkipSnapshot:  true,
		ReadOnly:      true,
	})
	if err != nil {
		t.Fatalf("Render wsBad: %v", err)
	}
	for label, out := range map[string]string{"preview": string(prevBad), "render": string(rendBad)} {
		if !strings.Contains(out, "38;2;255;85;0") {
			t.Fatalf("%s on invalid workspace lost global explicit model color #FF5500:\n%q", label, out)
		}
		if !strings.Contains(out, "38;2;143;188;187") {
			t.Fatalf("%s on invalid workspace lost global nord project color #8fbcbb:\n%q", label, out)
		}
	}

	// 2. CLI req.Theme="nord" overrides hostOverrides.codex.theme.name="capsule" while preserving global theme.colors.model="#FF5500".
	outCodexUI, err := previewSvc.Preview(ctx, port.PreviewRequest{
		HostID: "codex",
		CWD:    wsGood,
		Format: "uitree",
		Width:  120,
		Theme:  "nord",
	})
	if err != nil {
		t.Fatalf("Preview codex --theme nord: %v", err)
	}
	sUI := string(outCodexUI)
	if strings.Contains(sUI, "[GPT-5.4]") {
		t.Fatalf("CLI --theme nord must override hostOverrides.codex capsule (found [GPT-5.4]):\n%s", sUI)
	}
	if !strings.Contains(strings.ToUpper(sUI), "#FF5500") {
		t.Fatalf("CLI --theme nord must preserve global explicit theme.colors.model #FF5500:\n%s", sUI)
	}
	if !strings.Contains(strings.ToUpper(sUI), "#A3BE8C") {
		t.Fatalf("CLI --theme nord should use nord palette #A3BE8C:\n%s", sUI)
	}

	// Invalid req.Theme must fail.
	if _, err := previewSvc.Preview(ctx, port.PreviewRequest{HostID: "claude", Theme: "not-a-theme"}); err == nil {
		t.Fatal("expected error for invalid PreviewRequest.Theme")
	}
}

func initGitRepoWithBranch(t *testing.T, dir, branch string) {
	t.Helper()
	cmds := [][]string{
		{"git", "init", "-b", branch},
		{"git", "config", "user.email", "test@local"},
		{"git", "config", "user.name", "Tester"},
		{"git", "commit", "--allow-empty", "-m", "init"},
	}
	for _, args := range cmds {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %q failed: %v\n%s", args, dir, err, string(out))
		}
	}
}

func TestInspectServiceRelativeAbsIdentityHMACAndNoWorkspaceLocale(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cacheDir := filepath.Join(tmp, "cache")
	sensDirA := filepath.Join(tmp, "a@example.com", "repo")
	sensDirB := filepath.Join(tmp, "b@example.com", "repo")
	sensDirSpace := filepath.Join(tmp, "a@example.com", "repo ")
	sensDirs := []string{cfgDir, cacheDir, sensDirA, sensDirB}
	if runtime.GOOS != "windows" {
		sensDirs = append(sensDirs, sensDirSpace)
	}
	for _, d := range sensDirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Global config: locale=en, custom:d = pwd.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{
		"locale": "en",
		"layout": {
			"rows": [
				{"left": ["status", "model", "project", "git"], "right": ["environment"]},
				{"left": ["custom:d"]}
			]
		},
		"customSegments": {
			"d": {"command": "pwd", "label": "dir", "timeoutMs": 1000, "cacheTtlMs": 5000}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// sensDirA: git branch main, 2 rule files, workspace locale zh-CN.
	initGitRepoWithBranch(t, sensDirA, "main")
	_ = os.WriteFile(filepath.Join(sensDirA, "CLAUDE.md"), []byte("#1\n"), 0o600)
	_ = os.WriteFile(filepath.Join(sensDirA, "AGENTS.md"), []byte("#2\n"), 0o600)
	_ = os.WriteFile(filepath.Join(sensDirA, ".agent-hud.jsonc"), []byte(`{"locale":"zh-CN"}`), 0o600)

	// sensDirSpace: git branch feat-space, 1 rule file (POSIX only; Win32 strips trailing spaces).
	if runtime.GOOS != "windows" {
		initGitRepoWithBranch(t, sensDirSpace, "feat-space")
		_ = os.WriteFile(filepath.Join(sensDirSpace, "CLAUDE.md"), []byte("#1\n"), 0o600)
	}

	// sensDirB: workspace locale ja (must NEVER bleed into sensDirA or NoWorkspace inspect!).
	_ = os.WriteFile(filepath.Join(sensDirB, ".agent-hud.jsonc"), []byte(`{"locale":"ja"}`), 0o600)

	cfgStore := jsonc.NewStore(cfgDir)
	fc := cache.NewFileCache(cacheDir)
	roCache := cache.NewReadOnlyCacheStore(fc)
	sessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	tr, _ := i18n.NewEmbedTranslator("")
	builder := layout.NewBuilder(tr)
	gitCol := git.NewCollector(fc, 2*time.Second)
	wsCol := workspace.NewCollector(fc)
	spyTr := &spyTranscriptCollector{}

	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"agy":    agy.NewNormalizer(),
		"codex":  codex.NewNormalizer(),
	}
	renderSvc := app.NewRenderService(hosts, cfgStore, []port.Collector{gitCol, wsCol}, nil, nil, builder, ansi.NewEmitter(), tr)
	renderSvc.SetNamedEmitter("uitree", uitree.NewEmitter())
	renderSvc.SetSessionSnapshotStore(sessionSnap)
	renderSvc.SetCustomSegmentRunner(custom.NewRunner(fc))

	ctx := context.Background()
	// 1. Writable Claude render in sensDirA with sensitive transcript_path & custom:d (direct exec + cache hit).
	claudeRaw, _ := json.Marshal(map[string]any{
		"session_id":      "sess-sens-a",
		"cwd":             sensDirA,
		"transcript_path": "/Users/dev@example.com/session.jsonl",
		"model":           map[string]any{"display_name": "Opus 4.6"},
	})
	if _, err := renderSvc.Render(ctx, port.RenderRequest{HostID: "claude", CWD: sensDirA, RawStdin: claudeRaw}); err != nil {
		t.Fatalf("Claude render sensDirA: %v", err)
	}
	// Second render hits custom disk cache.
	if _, err := renderSvc.Render(ctx, port.RenderRequest{HostID: "claude", CWD: sensDirA, RawStdin: claudeRaw}); err != nil {
		t.Fatalf("Claude render sensDirA cache hit: %v", err)
	}

	// Assert persisted snapshot & custom cache contain ZERO plaintext emails.
	for _, sub := range []string{filepath.Join(cacheDir, "sessions"), filepath.Join(cacheDir, "buckets", "custom"), filepath.Join(cacheDir, "custom")} {
		entries, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			raw, _ := os.ReadFile(filepath.Join(sub, ent.Name()))
			for _, secret := range []string{"a@example.com", "dev@example.com"} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("persisted file %s leaked %q:\n%s", ent.Name(), secret, string(raw))
				}
			}
		}
	}

	inspectSvc := app.NewInspectService(sessionSnap, []port.Collector{gitCol, wsCol, spyTr}, nil, nil)
	inspectSvc.SetConfigStore(cfgStore)
	inspectSvc.SetReadOnlyCacheStore(roCache)
	inspectSvc.SetTranslator(tr)

	// Same dir sensDirA -> HMAC verified, skips redacted TranscriptPath, report has zero email & zero CWDDigest.
	repOK, err := inspectSvc.Inspect(ctx, port.InspectRequest{HostID: "claude", SessionID: "sess-sens-a", CWD: sensDirA})
	if err != nil {
		t.Fatalf("Inspect sensDirA: %v", err)
	}
	if spyTr.called.Load() != 0 {
		t.Fatalf("Inspect probed redacted TranscriptPath! spyTr calls=%d", spyTr.called.Load())
	}
	if repOK.State.Env == nil || repOK.State.Env.RuleFiles != 2 {
		t.Fatalf("Inspect sensDirA expected 2 rule files, got %+v", repOK.State.Env)
	}
	if repOK.State.Git == nil || repOK.State.Git.Branch != "main" {
		t.Fatalf("Inspect sensDirA expected branch main, got %+v", repOK.State.Git)
	}
	if repOK.EffectiveLocale != "zh-CN" {
		t.Fatalf("Inspect sensDirA EffectiveLocale = %q, want zh-CN", repOK.EffectiveLocale)
	}
	repJSON, _ := json.Marshal(repOK)
	if strings.Contains(string(repJSON), "a@example.com") || strings.Contains(string(repJSON), "dev@example.com") || strings.Contains(string(repJSON), "cwdDigest") {
		t.Fatalf("InspectReport leaked secret or cwdDigest:\n%s", string(repJSON))
	}

	// Different dir sensDirB -> HMAC rejected (fail-closed: EffectiveLocale falls back to global "en", NOT "ja"!).
	repWrong, err := inspectSvc.Inspect(ctx, port.InspectRequest{HostID: "claude", SessionID: "sess-sens-a", CWD: sensDirB})
	if err != nil {
		t.Fatalf("Inspect sensDirB: %v", err)
	}
	if repWrong.EffectiveLocale != "en" {
		t.Fatalf("Inspect sensDirB (HMAC rejected) EffectiveLocale = %q, want global en (must NOT read sensDirB ja)", repWrong.EffectiveLocale)
	}

	// 2. Trailing-space directory sensDirSpace (feat-space, 1 rule) vs sensDirA (main, 2 rules).
	if runtime.GOOS != "windows" {
		spaceRaw, _ := json.Marshal(map[string]any{
			"session_id": "sess-space",
			"cwd":        sensDirSpace,
			"model":      map[string]any{"display_name": "Opus 4.6"},
		})
		if _, err := renderSvc.Render(ctx, port.RenderRequest{HostID: "claude", CWD: sensDirSpace, RawStdin: spaceRaw}); err != nil {
			t.Fatalf("Render sensDirSpace: %v", err)
		}
		repSpace, err := inspectSvc.Inspect(ctx, port.InspectRequest{HostID: "claude", SessionID: "sess-space", CWD: sensDirSpace})
		if err != nil {
			t.Fatalf("Inspect sensDirSpace: %v", err)
		}
		if repSpace.State.Git == nil || repSpace.State.Git.Branch != "feat-space" {
			t.Fatalf("Inspect sensDirSpace branch = %+v, want feat-space", repSpace.State.Git)
		}
		if repSpace.State.Env == nil || repSpace.State.Env.RuleFiles != 1 {
			t.Fatalf("Inspect sensDirSpace RuleFiles = %+v, want 1", repSpace.State.Env)
		}
	}

	// 3. Two instances sharing cacheDir starting at projA (1 rule) & projB (2 rules + locale=ja) rendering CWD=".".
	projA := filepath.Join(tmp, "projA")
	projB := filepath.Join(tmp, "projB")
	for _, d := range []string{projA, projB} {
		_ = os.MkdirAll(d, 0o700)
	}
	_ = os.WriteFile(filepath.Join(projA, "CLAUDE.md"), []byte("#A\n"), 0o600)
	_ = os.WriteFile(filepath.Join(projB, "CLAUDE.md"), []byte("#B1\n"), 0o600)
	_ = os.WriteFile(filepath.Join(projB, "AGENTS.md"), []byte("#B2\n"), 0o600)
	_ = os.WriteFile(filepath.Join(projB, ".agent-hud.jsonc"), []byte(`{"locale":"ja"}`), 0o600)

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	if err := os.Chdir(projA); err != nil {
		t.Fatal(err)
	}
	outA, err := renderSvc.Render(ctx, port.RenderRequest{
		HostID:   "claude",
		CWD:      ".",
		RawStdin: []byte(`{"session_id":"sess-dot-a","cwd":".","model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil {
		t.Fatalf("Render dot in projA: %v", err)
	}
	if !strings.Contains(stripPhase3ANSI(string(outA)), "rules:1") {
		t.Fatalf("projA dot render missing rules:1 count: %s", stripPhase3ANSI(string(outA)))
	}
	// Check persisted snapshot saved absolute projA!
	snapDotA, ok := sessionSnap.LoadLatest("claude", "sess-dot-a")
	if !ok || !filepath.IsAbs(snapDotA.CWD) || filepath.Base(snapDotA.CWD) != "projA" {
		t.Fatalf("sess-dot-a snapshot should persist absolute projA, got %+v", snapDotA)
	}

	// Relative sensitive path saved in projA then inspected from projB with same relative path -> rejected!
	relSensA := filepath.Join(projA, "a@example.com", "repo")
	relSensB := filepath.Join(projB, "a@example.com", "repo")
	_ = os.MkdirAll(relSensA, 0o700)
	_ = os.MkdirAll(relSensB, 0o700)
	_ = os.WriteFile(filepath.Join(relSensB, ".agent-hud.jsonc"), []byte(`{"locale":"ja"}`), 0o600)
	if _, err := renderSvc.Render(ctx, port.RenderRequest{
		HostID:   "claude",
		CWD:      "a@example.com/repo",
		RawStdin: []byte(`{"session_id":"sess-rel-sens","cwd":"a@example.com/repo","model":{"display_name":"Opus 4.6"}}`),
	}); err != nil {
		t.Fatalf("Render relative sens in projA: %v", err)
	}

	if err := os.Chdir(projB); err != nil {
		t.Fatal(err)
	}
	outB, err := renderSvc.Render(ctx, port.RenderRequest{
		HostID:   "claude",
		CWD:      ".",
		RawStdin: []byte(`{"session_id":"sess-dot-b","cwd":".","model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil {
		t.Fatalf("Render dot in projB: %v", err)
	}
	plainB := stripPhase3ANSI(string(outB))
	if !strings.Contains(plainB, "rules:2") || strings.Contains(plainB, "rules:1") {
		t.Fatalf("projB dot render should see rules:2 (not projA cached rules:1): %s", plainB)
	}

	// Inspecting projA's "." snapshot from projB must NOT read projB's locale="ja"!
	repDotAFromB, err := inspectSvc.Inspect(ctx, port.InspectRequest{HostID: "claude", SessionID: "sess-dot-a", CWD: "."})
	if err != nil {
		t.Fatalf("Inspect sess-dot-a from projB: %v", err)
	}
	if repDotAFromB.EffectiveLocale != "en" {
		t.Fatalf("Inspect sess-dot-a from projB read projB locale: got %q, want en", repDotAFromB.EffectiveLocale)
	}

	// Inspecting projA's relative sensitive snapshot from projB with same relative path MUST reject!
	repRelFromB, err := inspectSvc.Inspect(ctx, port.InspectRequest{HostID: "claude", SessionID: "sess-rel-sens", CWD: "a@example.com/repo"})
	if err != nil {
		t.Fatalf("Inspect sess-rel-sens from projB: %v", err)
	}
	if repRelFromB.EffectiveLocale != "en" {
		t.Fatalf("Inspect relative sensitive from projB leaked projB locale: got %q, want en", repRelFromB.EffectiveLocale)
	}

	// Legacy relative-path snapshot directly on disk -> fail-closed skips projB dir & locale.
	_ = sessionSnap.SaveIfChanged(port.SessionSnapshot{
		HostID:    "claude",
		SessionID: "sess-legacy-rel",
		CWD:       ".",
		State:     hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{CWD: "."}},
	}, time.Now().UTC())
	repLegacy, err := inspectSvc.Inspect(ctx, port.InspectRequest{HostID: "claude", SessionID: "sess-legacy-rel", CWD: projB})
	if err != nil {
		t.Fatalf("Inspect legacy relative: %v", err)
	}
	if repLegacy.EffectiveLocale != "en" || (repLegacy.State.Env != nil && repLegacy.State.Env.RuleFiles > 0) {
		t.Fatalf("legacy relative snapshot must fail-closed (no projB supplement or locale): locale=%q env=%+v", repLegacy.EffectiveLocale, repLegacy.State.Env)
	}

	// 4. NoWorkspace=true snapshot inspected from projB (locale=ja) -> EffectiveLocale must stay global "en"!
	_ = sessionSnap.SaveIfChanged(port.SessionSnapshot{
		HostID:      "codex",
		SessionID:   "sess-no-ws",
		NoWorkspace: true,
		State:       hud.CanonicalState{HostID: "codex"},
	}, time.Now().UTC())
	repNoWS, err := inspectSvc.Inspect(ctx, port.InspectRequest{HostID: "codex", SessionID: "sess-no-ws", CWD: projB})
	if err != nil {
		t.Fatalf("Inspect NoWorkspace: %v", err)
	}
	if repNoWS.EffectiveLocale != "en" {
		t.Fatalf("NoWorkspace inspect EffectiveLocale = %q, want global en", repNoWS.EffectiveLocale)
	}
	if repNoWS.State.Env != nil && repNoWS.State.Env.RuleFiles > 0 {
		t.Fatalf("NoWorkspace inspect borrowed caller projB workspace: %+v", repNoWS.State.Env)
	}
}

func TestDoctorServiceSevenSmokeStatesAndFrozenRootUiTreeProtocol(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")
	builder := layout.NewBuilder(tr)
	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"agy":    agy.NewNormalizer(),
		"pi":     pi.NewNormalizer(),
		"codex":  codex.NewNormalizer(),
	}

	makeDoctor := func(cfgDir string, ansiEm, uiEm port.TargetEmitter) *app.DoctorService {
		cfgStore := jsonc.NewStore(cfgDir)
		renderSvc := app.NewRenderService(hosts, cfgStore, nil, nil, nil, builder, ansiEm, tr)
		if uiEm != nil {
			renderSvc.SetNamedEmitter("uitree", uiEm)
		}
		return app.NewDoctorService("v2.0.0-test", cfgStore, renderSvc, nil)
	}

	// State 1: Default full non-empty passes for all 4 hosts.
	t.Run("1_default_full_non_empty", func(t *testing.T) {
		doc := makeDoctor(t.TempDir(), ansi.NewEmitter(), uitree.NewEmitter())
		rep, err := doc.Diagnose(ctx, "all", t.TempDir())
		if err != nil || !rep.SmokeRenderOK || !rep.OK {
			t.Fatalf("default full smoke failed: err=%v rep=%+v", err, rep)
		}
	})

	// States 2 & 3: layout.rows=[["duration"]] triggers legal ANSI empty frame AND Codex legal "null".
	t.Run("2_and_3_legal_empty_ansi_and_codex_null", func(t *testing.T) {
		cfgDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{
			"layout": { "rows": [["duration"]] }
		}`), 0o600); err != nil {
			t.Fatal(err)
		}
		doc := makeDoctor(cfgDir, ansi.NewEmitter(), uitree.NewEmitter())
		rep, err := doc.Diagnose(ctx, "all", t.TempDir())
		if err != nil || !rep.SmokeRenderOK || !rep.OK {
			t.Fatalf("legal empty layout (duration-only) should pass SmokeRenderOK & OK: err=%v rep=%+v", err, rep)
		}
	})

	// State 4: Codex legal JSON string root ("ok").
	t.Run("4_codex_legal_string_root", func(t *testing.T) {
		doc := makeDoctor(t.TempDir(), ansi.NewEmitter(), fixedEmitter{out: []byte(`"ok"`)})
		rep, err := doc.Diagnose(ctx, "codex", t.TempDir())
		if err != nil || !rep.SmokeRenderOK || !rep.OK {
			t.Fatalf("legal string root \"ok\" must pass: err=%v rep=%+v", err, rep)
		}
	})

	// State 5: Failing emitter or nil emitter -> EmitSucceeded=false -> SmokeRenderOK=false.
	t.Run("5a_failing_emitter", func(t *testing.T) {
		doc := makeDoctor(t.TempDir(), ansi.NewEmitter(), fixedEmitter{err: errors.New("boom")})
		rep, err := doc.Diagnose(ctx, "codex", t.TempDir())
		if err != nil || rep.SmokeRenderOK || rep.OK {
			t.Fatalf("failing emitter must fail SmokeRenderOK: err=%v rep=%+v", err, rep)
		}
	})
	t.Run("5b_nil_emitter", func(t *testing.T) {
		doc := makeDoctor(t.TempDir(), nil, nil)
		rep, err := doc.Diagnose(ctx, "claude", t.TempDir())
		if err != nil || rep.SmokeRenderOK || rep.OK {
			t.Fatalf("nil emitter must fail SmokeRenderOK: err=%v rep=%+v", err, rep)
		}
	})

	// State 6: Invalid JSON "{bad".
	t.Run("6_invalid_json", func(t *testing.T) {
		doc := makeDoctor(t.TempDir(), ansi.NewEmitter(), fixedEmitter{out: []byte(`{bad`)})
		rep, err := doc.Diagnose(ctx, "codex", t.TempDir())
		if err != nil || rep.SmokeRenderOK || rep.OK {
			t.Fatalf("invalid JSON must fail SmokeRenderOK: err=%v rep=%+v", err, rep)
		}
	})

	// State 7: All 12 frozen root protocol violations MUST be rejected.
	invalidRoots := []struct {
		name string
		body string
	}{
		{"bool_true", `true`},
		{"nonexistent_bar", `{"type":"bar"}`},
		{"row_missing_props_children", `{"type":"row"}`},
		{"unknown_type", `{"type":"unknown"}`},
		{"box_missing_gap", `{"type":"box","props":{},"children":[]}`},
		{"box_bad_direction", `{"type":"box","props":{"gap":0,"direction":"bad"},"children":[]}`},
		{"box_col_with_row_only_wrap", `{"type":"box","props":{"gap":0,"wrap":"wrap"},"children":[]}`},
		{"badge_empty_children", `{"type":"badge","children":[]}`},
		{"icon_invalid_name", `{"type":"icon","props":{"name":"invalid"}}`},
		{"row_gap_exceeds_js_safe_int", `{"type":"row","props":{"gap":9007199254740992},"children":[]}`},
		{"row_gap_huge_exponent_dos_guard", `{"type":"row","props":{"gap":1e10000000},"children":[]}`},
		{"list_with_null_child", `{"type":"list","children":[null]}`},
		{"link_file_scheme", `{"type":"link","props":{"href":"file:///tmp/x"},"children":[]}`},
	}
	for _, tc := range invalidRoots {
		t.Run("7_invalid_"+tc.name, func(t *testing.T) {
			doc := makeDoctor(t.TempDir(), ansi.NewEmitter(), fixedEmitter{out: []byte(tc.body)})
			rep, err := doc.Diagnose(ctx, "codex", t.TempDir())
			if err != nil || rep.SmokeRenderOK || rep.OK {
				t.Fatalf("invalid root %s (%s) must be rejected: err=%v rep=%+v", tc.name, tc.body, err, rep)
			}
		})
	}
}

func TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	wsDir := filepath.Join(tmp, "ws")
	for _, d := range []string{cfgDir, wsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	builder := layout.NewBuilder(tr)
	ansiEm := ansi.NewEmitter()
	hosts := map[string]port.HostNormalizer{
		"agy":    agy.NewNormalizer(),
		"claude": claude.NewNormalizer(),
	}
	renderSvc := app.NewRenderService(hosts, cfgStore, nil, nil, nil, builder, ansiEm, tr)
	previewSvc := app.NewPreviewService(cfgStore, builder, ansiEm, tr)
	cfgSvc := app.NewConfigService(cfgStore)
	ctx := context.Background()

	cases := []struct {
		host  string
		stdin string
	}{
		{
			host:  "agy",
			stdin: `{"cwd":"` + filepath.ToSlash(wsDir) + `","terminal_width":120,"model":{"display_name":"Gemini 4"},"context":{"used_tokens":10000,"max_tokens":1000000,"used_percentage":1}}`,
		},
		{
			host:  "claude",
			stdin: `{"cwd":"` + filepath.ToSlash(wsDir) + `","model":{"id":"claude-opus-4-6","display_name":"Opus 4.6"},"context_window":{"context_window_size":200000,"used_percentage":40}}`,
		},
	}

	for _, tc := range cases {
		res, err := renderSvc.RenderWithMeta(ctx, port.RenderRequest{
			HostID:        tc.host,
			CWD:           wsDir,
			RawStdin:      []byte(tc.stdin),
			WidthOverride: 120,
			SkipSnapshot:  true,
			ReadOnly:      true,
		})
		if err != nil || !res.EmitSucceeded {
			t.Fatalf("render %s failed: err=%v emitOK=%v", tc.host, err, res.EmitSucceeded)
		}
		if strings.HasPrefix(string(res.Output), "\n") {
			t.Errorf("render %s output unexpectedly starts with leading blank line: %q", tc.host, string(res.Output))
		}
		firstLine := strings.Split(stripPhase3ANSI(strings.TrimSuffix(string(res.Output), "\n")), "\n")[0]
		if strings.TrimSpace(firstLine) == "" {
			t.Errorf("render %s first line is blank, want statusline body: %q", tc.host, string(res.Output))
		}

		prevOut, err := previewSvc.Preview(ctx, port.PreviewRequest{
			HostID: tc.host,
			CWD:    wsDir,
			Width:  120,
		})
		if err != nil {
			t.Fatalf("preview %s failed: %v", tc.host, err)
		}
		if strings.HasPrefix(string(prevOut), "\n") {
			t.Errorf("preview %s output unexpectedly starts with leading blank line: %q", tc.host, string(prevOut))
		}
		prevFirst := strings.Split(stripPhase3ANSI(strings.TrimSuffix(string(prevOut), "\n")), "\n")[0]
		if strings.TrimSpace(prevFirst) == "" {
			t.Errorf("preview %s first line is blank, want statusline body: %q", tc.host, string(prevOut))
		}
	}

	gotPadTop, err := cfgSvc.Get("", "layout.paddingTop")
	if err != nil {
		t.Fatalf("ConfigService.Get layout.paddingTop: %v", err)
	}
	if gotPadTop != "0" {
		t.Errorf("ConfigService.Get(\"\", \"layout.paddingTop\") = %q, want \"0\"", gotPadTop)
	}
}

func TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"layout":{"paddingTop":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	hosts := map[string]port.HostNormalizer{
		"agy": agy.NewNormalizer(),
		"pi":  pi.NewNormalizer(),
	}
	svc := app.NewRenderService(hosts, cfgStore, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr)
	ctx := context.Background()

	agyStdin := []byte(`{"terminal_width":120,"model":{"display_name":"Gemini 4"},"context":{"used_tokens":10000,"max_tokens":1000000,"used_percentage":1}}`)
	piFooterStdin := []byte(`{"surface":"footer","terminal_width":120,"model":{"display_name":"Sonnet 4.5"},"context":{"used_tokens":10000,"max_tokens":200000,"used_percentage":5}}`)
	piBelowStdin := []byte(`{"surface":"below","terminal_width":120,"model":{"display_name":"Sonnet 4.5"},"context":{"used_tokens":10000,"max_tokens":200000,"used_percentage":5}}`)

	resAgy, err := svc.RenderWithMeta(ctx, port.RenderRequest{HostID: "agy", RawStdin: agyStdin, SkipSnapshot: true, ReadOnly: true})
	if err != nil || !resAgy.EmitSucceeded {
		t.Fatalf("agy explicit paddingTop=1 failed: err=%v emitOK=%v", err, resAgy.EmitSucceeded)
	}
	if !strings.HasPrefix(string(resAgy.Output), "\n") || resAgy.HudNormalHeight != 3 {
		t.Errorf("agy explicit paddingTop=1: prefixNL=%v HudNormalHeight=%d, want true / 3 (out=%q)",
			strings.HasPrefix(string(resAgy.Output), "\n"), resAgy.HudNormalHeight, string(resAgy.Output))
	}

	resPiFooter, err := svc.RenderWithMeta(ctx, port.RenderRequest{HostID: "pi", RawStdin: piFooterStdin, SkipSnapshot: true, ReadOnly: true})
	if err != nil || !resPiFooter.EmitSucceeded {
		t.Fatalf("pi footer explicit paddingTop=1 failed: err=%v emitOK=%v", err, resPiFooter.EmitSucceeded)
	}
	if !strings.HasPrefix(string(resPiFooter.Output), "\n") || resPiFooter.HudNormalHeight != 3 {
		t.Errorf("pi footer explicit paddingTop=1: prefixNL=%v HudNormalHeight=%d, want true / 3 (out=%q)",
			strings.HasPrefix(string(resPiFooter.Output), "\n"), resPiFooter.HudNormalHeight, string(resPiFooter.Output))
	}

	resPiBelow, err := svc.RenderWithMeta(ctx, port.RenderRequest{HostID: "pi", RawStdin: piBelowStdin, SkipSnapshot: true, ReadOnly: true})
	if err != nil || !resPiBelow.EmitSucceeded {
		t.Fatalf("pi below global paddingTop=1 failed: err=%v emitOK=%v", err, resPiBelow.EmitSucceeded)
	}
	if strings.HasPrefix(string(resPiBelow.Output), "\n") || resPiBelow.HudNormalHeight != 2 {
		t.Errorf("pi below without host override should suppress global paddingTop=1: prefixNL=%v HudNormalHeight=%d, want false / 2 (out=%q)",
			strings.HasPrefix(string(resPiBelow.Output), "\n"), resPiBelow.HudNormalHeight, string(resPiBelow.Output))
	}

	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"layout":{"paddingTop":1},"hostOverrides":{"pi":{"layout":{"paddingTop":1}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	resPiBelowExplicit, err := svc.RenderWithMeta(ctx, port.RenderRequest{HostID: "pi", RawStdin: piBelowStdin, SkipSnapshot: true, ReadOnly: true})
	if err != nil || !resPiBelowExplicit.EmitSucceeded {
		t.Fatalf("pi below hostOverride paddingTop=1 failed: err=%v emitOK=%v", err, resPiBelowExplicit.EmitSucceeded)
	}
	if !strings.HasPrefix(string(resPiBelowExplicit.Output), "\n") || resPiBelowExplicit.HudNormalHeight != 3 {
		t.Errorf("pi below hostOverride paddingTop=1: prefixNL=%v HudNormalHeight=%d, want true / 3 (out=%q)",
			strings.HasPrefix(string(resPiBelowExplicit.Output), "\n"), resPiBelowExplicit.HudNormalHeight, string(resPiBelowExplicit.Output))
	}
}
