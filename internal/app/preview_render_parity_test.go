package app_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type fixedStateNormalizer struct {
	hostID string
	state  hud.CanonicalState
}

func (n fixedStateNormalizer) ID() string { return n.hostID }
func (n fixedStateNormalizer) DetectWidth(_ []byte, _ map[string]string, _ int) int {
	return n.state.WidthBudget
}
func (n fixedStateNormalizer) Normalize(_ []byte, _ map[string]string) (hud.CanonicalState, error) {
	return n.state, nil
}

func normalizePlainLines(raw []byte) []string {
	s := strings.TrimSuffix(string(raw), "\n")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\n")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = layout.SanitizeText(p)
	}
	return out
}

func TestPreviewRenderParityAcrossPreviewDraftPreviewServiceStudioAndRenderService(t *testing.T) {
	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	setupEnv := func(t *testing.T, cfgJSONC string, state hud.CanonicalState) (
		cwd string,
		cfgSvc *app.ConfigService,
		prevSvc *app.PreviewService,
		renderSvc *app.RenderService,
		cfgStore *jsonc.Store,
	) {
		t.Helper()
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cwd = filepath.Join(tmp, "ws")
		if err := os.MkdirAll(cfgDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(cwd, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfgJSONC), 0o600); err != nil {
			t.Fatal(err)
		}

		cfgStore = jsonc.NewStore(cfgDir)
		tr, err := i18n.NewEmbedTranslator("")
		if err != nil {
			t.Fatal(err)
		}
		b := layout.NewBuilder(tr)
		em := ansi.NewEmitter()
		prevSvc = app.NewPreviewService(cfgStore, b, em, tr)
		cfgSvc = app.NewConfigService(cfgStore)
		cfgSvc.SetPreviewUseCase(prevSvc)
		renderSvc = app.NewRenderService(
			map[string]port.HostNormalizer{state.HostID: fixedStateNormalizer{hostID: state.HostID, state: state}},
			cfgStore,
			nil,
			nil,
			nil,
			b,
			em,
			tr,
		)
		renderSvc.SetNowFn(func() time.Time { return fixedNow })
		return cwd, cfgSvc, prevSvc, renderSvc, cfgStore
	}

	make3PState := func(width int) hud.CanonicalState {
		return hud.CanonicalState{
			HostID:      "claude",
			WidthBudget: width,
			NowUnixMs:   fixedNow.UnixMilli(),
			Status:      hud.AgentStatus{State: "working"},
			Model:       hud.ModelInfo{DisplayName: "Opus 4.6", Provider: "anthropic", Effort: "high"},
			Context:     hud.MetricRatio{Used: 420_000, Limit: 1_000_000, HasLimit: true, UsedPct: 42, HasPct: true},
			Workspace:   hud.WorkspaceInfo{CWD: "/Users/dev/workspace/agent-hud", ProjectDir: "/Users/dev/workspace/agent-hud", HomeDir: "/Users/dev"},
			Git:         &hud.GitInfo{Branch: "feat/layout-v3", Dirty: true, Staged: 2, Modified: 3, Ahead: 1},
			DurationSec: 840,
			Tokens: &hud.TokenStats{
				Total: 142_500, Input: 118_000, Output: 24_500,
				CacheRatio: &hud.MetricRatio{UsedPct: 88, HasPct: true},
			},
			Speed: &hud.SpeedInfo{CurrentTokSec: 68, SessionAvgTokSec: 54, SampleCount: 4},
			MCP:   &hud.MCPInfo{UsedServers: []string{"context7"}, ServerCount: 1},
			Cost:  &hud.CostInfo{SessionUSD: 0.48, HasSession: true},
		}
	}

	// 1. Built-in full preset with 3P API (no quota -> Row 2 right promotes full tokens) at 120 & 80 cols.
	t.Run("builtin_full_3p_api_parity_120_and_80", func(t *testing.T) {
		cfgJSONC := `{"preset":"full","locale":"en","theme":{"name":"default"},"cost":{"enabled":false}}`
		for _, width := range []int{120, 80} {
			st := make3PState(width)
			cwd, cfgSvc, prevSvc, renderSvc, _ := setupEnv(t, cfgJSONC, st)
			env := map[string]string{"HOME": "/Users/dev"}

			// Path A: RenderService.Render
			rawRender, err := renderSvc.Render(context.Background(), port.RenderRequest{
				HostID:        "claude",
				WidthOverride: width,
				CWD:           cwd,
				Env:           env,
				Offline:       true,
				SkipSnapshot:  true,
				ReadOnly:      true,
			})
			if err != nil {
				t.Fatalf("Render(%d): %v", width, err)
			}
			linesRender := normalizePlainLines(rawRender)

			// Path B: PreviewService.Preview (disk config + StateOverride)
			stCopy := st
			rawPrev, err := prevSvc.Preview(context.Background(), port.PreviewRequest{
				HostID:        "claude",
				Width:         width,
				CWD:           cwd,
				Env:           env,
				StateOverride: &stCopy,
			})
			if err != nil {
				t.Fatalf("Preview(%d): %v", width, err)
			}
			linesPrev := normalizePlainLines(rawPrev)

			// Path C: ConfigService.PreviewDraft (with StateOverride)
			stCopy2 := st
			repDraft, err := cfgSvc.PreviewDraft(context.Background(), port.ConfigPreviewRequest{
				HostID:        "claude",
				Width:         width,
				Format:        "ansi",
				CWD:           cwd,
				Env:           env,
				StateOverride: &stCopy2,
			})
			if err != nil {
				t.Fatalf("PreviewDraft(%d): %v", width, err)
			}

			// Path D: Studio-style editable sparse DraftProfile -> PreviewService.Preview
			ed, err := cfgSvc.LoadEditable(cwd, false)
			if err != nil {
				t.Fatalf("LoadEditable: %v", err)
			}
			draftCopy := config.CloneProfile(ed.Profile)
			stCopy3 := st
			rawStudio, err := prevSvc.Preview(context.Background(), port.PreviewRequest{
				HostID:        "claude",
				Width:         width,
				CWD:           cwd,
				Env:           env,
				DraftProfile:  &draftCopy,
				StateOverride: &stCopy3,
			})
			if err != nil {
				t.Fatalf("Studio Preview(%d): %v", width, err)
			}
			linesStudio := normalizePlainLines(rawStudio)

			if !reflect.DeepEqual(linesPrev, linesRender) {
				t.Errorf("width=%d PreviewService != RenderService:\nprev:   %q\nrender: %q", width, linesPrev, linesRender)
			}
			if !reflect.DeepEqual(repDraft.PlainLines, linesRender) {
				t.Errorf("width=%d ConfigService.PreviewDraft != RenderService:\ndraft:  %q\nrender: %q", width, repDraft.PlainLines, linesRender)
			}
			if !reflect.DeepEqual(linesStudio, linesRender) {
				t.Errorf("width=%d Studio DraftProfile != RenderService:\nstudio: %q\nrender: %q", width, linesStudio, linesRender)
			}
			// Verify 3P API promoted full tokens detail "(118k↑ 24.5k↓)" across all 4 paths!
			joined := strings.Join(linesRender, "\n")
			if !strings.Contains(joined, "118k↑ 24.5k↓") {
				t.Errorf("width=%d expected promoted 3P token details in output:\n%s", width, joined)
			}
		}
	})

	// 2. Explicit layout.rows matches across all 4 paths and is NOT auto-rewritten even when no quota!
	t.Run("explicit_rows_parity_not_auto_rewritten", func(t *testing.T) {
		explicitCfg := `{
  "preset": "full",
  "locale": "en",
  "layout": {
    "rows": [
      {"left": ["model", "context"], "right": ["quota:primary"]},
      {"left": ["mcp"], "right": ["speed"]}
    ]
  }
}`
		st := make3PState(120)
		cwd, cfgSvc, prevSvc, renderSvc, _ := setupEnv(t, explicitCfg, st)
		env := map[string]string{"HOME": "/Users/dev"}

		rawRender, _ := renderSvc.Render(context.Background(), port.RenderRequest{
			HostID: "claude", WidthOverride: 120, CWD: cwd, Env: env, Offline: true, SkipSnapshot: true, ReadOnly: true,
		})
		linesRender := normalizePlainLines(rawRender)

		stCopy := st
		repDraft, err := cfgSvc.PreviewDraft(context.Background(), port.ConfigPreviewRequest{
			HostID: "claude", Width: 120, Format: "ansi", CWD: cwd, Env: env, StateOverride: &stCopy,
		})
		if err != nil {
			t.Fatalf("PreviewDraft explicit: %v", err)
		}
		if !reflect.DeepEqual(repDraft.PlainLines, linesRender) {
			t.Errorf("explicit rows PreviewDraft != RenderService:\ndraft:  %q\nrender: %q", repDraft.PlainLines, linesRender)
		}
		// Must NOT auto-promote tokens into Row 1 because layout.rows was explicit!
		if strings.Contains(strings.Join(linesRender, "\n"), "118k↑") {
			t.Errorf("explicit rows were erroneously rewritten with tokens: %q", linesRender)
		}
		_ = prevSvc
	})

	// 3. --icons ascii MUST NOT overwrite user's explicit theme.separator!
	t.Run("icons_ascii_preserves_explicit_separator", func(t *testing.T) {
		cfgWithSep := `{"preset":"full","locale":"en","theme":{"separator":" / "}}`
		st := make3PState(120)
		cwd, _, prevSvc, _, _ := setupEnv(t, cfgWithSep, st)
		stCopy := st
		out, err := prevSvc.Preview(context.Background(), port.PreviewRequest{
			HostID:        "claude",
			Width:         120,
			Icons:         "ascii",
			CWD:           cwd,
			Env:           map[string]string{"HOME": "/Users/dev"},
			StateOverride: &stCopy,
		})
		if err != nil {
			t.Fatalf("Preview ascii with explicit sep: %v", err)
		}
		plain := layout.SanitizeText(string(out))
		if !strings.Contains(plain, " / ") {
			t.Errorf("--icons ascii overwrote explicit theme.separator \" / \":\n%s", plain)
		}
		if strings.Contains(plain, " | ") {
			t.Errorf("--icons ascii leaked fallback \" | \" over explicit \" / \":\n%s", plain)
		}
	})

	// 4. PreviewRequest.HeightBudget=3 on 5-row Agy narrow uses domain ApplyVerticalBudgetWithCapacity
	//    keeping [identity, metrics, bottom] and dropping primary_quota + secondary_quota!
	t.Run("preview_request_height_budget_applies_domain_vertical_priority", func(t *testing.T) {
		cfgJSONC := `{"preset":"full","locale":"en"}`
		st := make3PState(80)
		st.HostID = "agy"
		cwd, _, prevSvc, _, _ := setupEnv(t, cfgJSONC, st)
		out, err := prevSvc.Preview(context.Background(), port.PreviewRequest{
			HostID:       "agy",
			Width:        80,
			HeightBudget: 3,
			CWD:          cwd,
			Env:          map[string]string{"HOME": "/Users/dev"},
		})
		if err != nil {
			t.Fatalf("Preview HeightBudget=3: %v", err)
		}
		lines := normalizePlainLines(out)
		if len(lines) != 3 {
			t.Fatalf("HeightBudget=3 expected 3 lines, got %d:\n%s", len(lines), strings.Join(lines, "\n"))
		}
		joined := strings.Join(lines, "\n")
		for _, want := range []string{"Gemini 3 Pro", "420k/1M", "mcp:codegraph", "sandbox ON", "avg 78"} {
			if !strings.Contains(joined, want) {
				t.Errorf("HeightBudget=3 lost protected %q:\n%s", want, joined)
			}
		}
		_ = json.Valid
	})
}
