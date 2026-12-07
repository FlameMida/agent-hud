package i18n_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/domain/layout"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func TestDecoupledHudLocaleWithCJKWidthAndExternalPackFallback(t *testing.T) {
	customDir := t.TempDir()
	ptBR := `{"hud.ctx": "contexto"}`
	if err := os.WriteFile(filepath.Join(customDir, "pt-BR.json"), []byte(ptBR), 0o600); err != nil {
		t.Fatalf("write pt-BR.json: %v", err)
	}

	tr, err := i18n.NewEmbedTranslator(customDir)
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}

	// Verify environment tag normalization as well.
	if got := tr.ResolveLocale("auto", map[string]string{"LC_ALL": "zh_CN.UTF-8"}); got != "zh-CN" {
		t.Errorf("ResolveLocale(zh_CN.UTF-8) = %q, want zh-CN", got)
	}
	if got := tr.ResolveLocale("auto", map[string]string{"LANG": "ja_JP.UTF-8"}); got != "ja" {
		t.Errorf("ResolveLocale(ja_JP.UTF-8) = %q, want ja", got)
	}
	if got := tr.ResolveLocale("auto", map[string]string{"LANG": "ko_KR.UTF-8"}); got != "ko" {
		t.Errorf("ResolveLocale(ko_KR.UTF-8) = %q, want ko", got)
	}

	state := hud.CanonicalState{
		HostID: "claude",
		Status: hud.AgentStatus{State: "working"},
		Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
		Context: hud.MetricRatio{
			Used:     100_000,
			Limit:    1_000_000,
			HasLimit: true,
			UsedPct:  10,
			HasPct:   true,
		},
		Workspace: hud.WorkspaceInfo{ProjectName: "agent-hud"},
		Git:       &hud.GitInfo{Branch: "feat/i18n-cjk", Dirty: true},
		Quotas: []hud.QuotaBucket{
			{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}},
			{ID: "7d", Label: "7d", Ratio: hud.MetricRatio{UsedPct: 31, HasPct: true}},
		},
		Tokens: &hud.TokenStats{
			Total:      142_500,
			CacheRatio: &hud.MetricRatio{UsedPct: 88, HasPct: true},
		},
		Cost:        &hud.CostInfo{SessionUSD: 0.48, HasSession: true},
		DurationSec: 840,
		Agents:      &hud.AgentCounts{Running: 2, Total: 3},
		Tasks:       &hud.TaskCounts{Done: 3, Total: 5},
	}

	cases := []struct {
		hudLocale   string
		wantCtx     string
		wantTok     string
		wantWorking string
	}{
		{hudLocale: "en", wantCtx: "ctx", wantTok: "tok", wantWorking: "WORKING"},
		{hudLocale: "ja", wantCtx: "文脈", wantTok: "トークン", wantWorking: "実行中"},
		{hudLocale: "ko", wantCtx: "컨텍스트", wantTok: "토큰", wantWorking: "실행중"},
		{hudLocale: "pt-BR", wantCtx: "contexto", wantTok: "tok", wantWorking: "WORKING"},
	}

	builder := layout.NewBuilder(tr)
	emitter := ansi.NewEmitter()

	for _, tc := range cases {
		t.Run("hudLocale="+tc.hudLocale, func(t *testing.T) {
			// 1. Global Text("zh-CN", ...) must stay Simplified Chinese regardless of hudLocale.
			diagMsg := tr.Text("zh-CN", "hud.config_error_notice", nil)
			if !strings.Contains(diagMsg, "配置文件语法有误") {
				t.Errorf("Text(zh-CN, hud.config_error_notice) = %q, want Simplified Chinese message", diagMsg)
			}

			// 2. Build & emit at 80 columns with locale="zh-CN" and decoupled hudLocale.
			prof, err := config.PresetProfile("full")
			if err != nil {
				t.Fatalf("PresetProfile: %v", err)
			}
			prof.Locale = "zh-CN"
			prof.HUDLocale = tc.hudLocale

			ir := builder.Build(state, prof, 80)
			out, err := emitter.Emit(ir, prof.EffectiveTheme(), 80)
			if err != nil {
				t.Fatalf("Emit: %v", err)
			}

			plain := ansiRE.ReplaceAllString(string(out), "")
			if !strings.Contains(plain, tc.wantCtx) {
				t.Errorf("hudLocale=%s: expected ctx label %q in output:\n%s", tc.hudLocale, tc.wantCtx, plain)
			}
			if !strings.Contains(plain, tc.wantTok) {
				t.Errorf("hudLocale=%s: expected tok label %q in output:\n%s", tc.hudLocale, tc.wantTok, plain)
			}
			if !strings.Contains(plain, tc.wantWorking) {
				t.Errorf("hudLocale=%s: expected working label %q in output:\n%s", tc.hudLocale, tc.wantWorking, plain)
			}

			// 3. Every line visible width (with CJK double-wide chars) must be <= 80.
			for i, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
				if w := uniseg.StringWidth(line); w > 80 {
					t.Errorf("hudLocale=%s line %d visible width %d exceeds 80: %q", tc.hudLocale, i, w, line)
				}
			}
		})
	}
}
