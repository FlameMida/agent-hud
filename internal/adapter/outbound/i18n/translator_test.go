package i18n_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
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
		Status: hud.AgentStatus{State: "confirm", PendingCount: 1},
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
		wantCache   string
		wantConfirm string
	}{
		{hudLocale: "en", wantCtx: "ctx", wantCache: "cache", wantConfirm: "CONFIRM"},
		{hudLocale: "ja", wantCtx: "ctx", wantCache: "キャッシュ", wantConfirm: "承認待ち"},
		{hudLocale: "ko", wantCtx: "ctx", wantCache: "캐시", wantConfirm: "승인대기"},
		{hudLocale: "pt-BR", wantCtx: "contexto", wantCache: "cache", wantConfirm: "CONFIRM"},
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
			if !strings.Contains(plain, "142.5k") {
				t.Errorf("hudLocale=%s: expected label-free token value 142.5k in output:\n%s", tc.hudLocale, plain)
			}
			if !strings.Contains(plain, tc.wantCache) {
				t.Errorf("hudLocale=%s: expected cache label %q in output:\n%s", tc.hudLocale, tc.wantCache, plain)
			}
			if !strings.Contains(plain, tc.wantConfirm) {
				t.Errorf("hudLocale=%s: expected confirm label %q in output:\n%s", tc.hudLocale, tc.wantConfirm, plain)
			}

			// Verify working status stays silent in rendered HUD.
			workingState := state
			workingState.Status = hud.AgentStatus{State: "working"}
			wOut, err := emitter.Emit(builder.Build(workingState, prof, 80), prof.EffectiveTheme(), 80)
			if err != nil {
				t.Fatalf("Emit working: %v", err)
			}
			wPlain := ansiRE.ReplaceAllString(string(wOut), "")
			for _, noisy := range []string{"WORKING", "実行中", "실행중", "运行中"} {
				if strings.Contains(wPlain, noisy) {
					t.Errorf("hudLocale=%s: silent working status leaked %q:\n%s", tc.hudLocale, noisy, wPlain)
				}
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

func TestFiveLanguageTUICatalogKeyParityAndNonEmpty(t *testing.T) {
	langs := []string{"en", "zh-CN", "zh-TW", "ja", "ko"}
	requiredKeys := []string{
		// Studio chrome & 7 sections
		"tui.title", "tui.scope.global", "tui.scope.project", "tui.dirty", "tui.saved",
		"tui.preview.title", "tui.preview.wide", "tui.preview.narrow", "tui.preview.uitree",
		"tui.preview.host", "tui.preview.motion_on", "tui.preview.motion_off",
		"tui.sec.1", "tui.sec.2", "tui.sec.3", "tui.sec.4", "tui.sec.5", "tui.sec.6", "tui.sec.7",
		"tui.sec.1.desc", "tui.sec.2.desc", "tui.sec.3.desc", "tui.sec.4.desc", "tui.sec.5.desc", "tui.sec.6.desc", "tui.sec.7.desc",
		// Layout composer & single-use palette
		"tui.layout.action_bar", "tui.layout.palette_title", "tui.layout.palette_used",
		"tui.layout.target_wide", "tui.layout.target_narrow", "tui.layout.row_label", "tui.layout.left", "tui.layout.right",
		// Fields & modals & project lock
		"tui.field.preset", "tui.field.locale", "tui.field.hud_locale",
		"tui.field.rows_target", "tui.field.padding_left", "tui.field.padding_right", "tui.field.padding_top",
		"tui.field.row_gap", "tui.field.align_mode", "tui.field.min_gap",
		"tui.field.path_style", "tui.field.path_depth", "tui.field.path_max_length",
		"tui.field.horizontal_padding", "tui.field.narrow_breakpoint", "tui.field.hide_segments",
		"tui.field.metric_scope", "tui.field.value_format", "tui.field.bar_style", "tui.field.bar_width",
		"tui.field.narrow_bar_width", "tui.field.bar_filled", "tui.field.bar_empty",
		"tui.field.theme_name", "tui.field.icons", "tui.field.separator", "tui.field.colors",
		"tui.opt.theme.default", "tui.opt.theme.tokyo-night", "tui.opt.theme.catppuccin-mocha",
		"tui.opt.theme.nord", "tui.opt.theme.minimal-mono", "tui.opt.theme.capsule",
		"tui.opt.align.between", "tui.opt.align.flow",
		"tui.opt.path.basename", "tui.opt.path.tail", "tui.opt.path.fish", "tui.opt.path.full",
		"tui.opt.reset_inherit",
		"tui.field.thresh_context", "tui.field.thresh_quota", "tui.field.thresh_memory",
		"tui.field.currency", "tui.field.fx_rate", "tui.field.show_daily", "tui.field.show_weekly",
		"tui.field.host_target", "tui.field.host_override_clear",
		"tui.field.custom_segments",
		"tui.project_lock.title", "tui.project_lock.body",
		"tui.modal.conflict.title", "tui.modal.conflict.body", "tui.modal.conflict.reload", "tui.modal.conflict.force", "tui.modal.conflict.cancel",
		"tui.modal.quit.title", "tui.modal.quit.body", "tui.modal.quit.save", "tui.modal.quit.discard", "tui.modal.quit.cancel",
		"tui.modal.help.title", "tui.modal.help.body",
		"tui.footer",
		// All 18 built-in module names
		"module.status", "module.model", "module.context", "module.project", "module.git",
		"module.duration", "module.cost", "module.quota", "module.cache", "module.tokens",
		"module.speed", "module.tools", "module.agents", "module.tasks", "module.mcp",
		"module.environment", "module.session", "module.memory",
		// All 10 semantic color slots
		"color.ok", "color.warn", "color.critical", "color.model", "color.project",
		"color.git", "color.muted", "color.accent", "color.separator", "color.number",
		// Setup wizard
		"wizard.title", "wizard.step.1", "wizard.step.2", "wizard.step.3", "wizard.step.4", "wizard.step.5",
		"wizard.step.1.desc", "wizard.step.2.desc", "wizard.step.3.desc", "wizard.step.4.desc", "wizard.step.5.desc",
		"wizard.skip_to_studio", "wizard.footer", "wizard.done",
		"wizard.host.detected", "wizard.host.not_detected", "wizard.host.wired", "wizard.host.foreign",
		"wizard.foreign_confirm.title", "wizard.foreign_confirm.body", "wizard.foreign_confirm.accept", "wizard.foreign_confirm.decline",
		// Inspect popup
		"inspect.title", "inspect.empty.title", "inspect.empty.desc",
		"inspect.polling.on", "inspect.polling.off", "inspect.age",
		"inspect.quota.note", "inspect.quota.stale",
		"inspect.filter.0", "inspect.filter.1", "inspect.filter.2", "inspect.filter.3", "inspect.filter.4", "inspect.filter.5",
		"inspect.sec.summary", "inspect.sec.tools", "inspect.sec.tasks", "inspect.sec.agents", "inspect.sec.quota", "inspect.sec.env",
		"inspect.footer",
	}

	catalogs := make(map[string]map[string]string, len(langs))
	for _, lang := range langs {
		raw, err := os.ReadFile(filepath.Join("locales", lang+".json"))
		if err != nil {
			t.Fatalf("read locales/%s.json: %v", lang, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("parse locales/%s.json: %v", lang, err)
		}
		catalogs[lang] = m
		for _, reqKey := range requiredKeys {
			val, ok := m[reqKey]
			if !ok || strings.TrimSpace(val) == "" {
				t.Errorf("locale %s missing or empty required key %q", lang, reqKey)
			}
		}
		for k, v := range m {
			if strings.TrimSpace(v) == "" {
				t.Errorf("locale %s has empty value for key %q", lang, k)
			}
		}
	}

	// Verify exact key parity across all 5 language files.
	enKeys := make([]string, 0, len(catalogs["en"]))
	for k := range catalogs["en"] {
		enKeys = append(enKeys, k)
	}
	sort.Strings(enKeys)

	for _, lang := range langs[1:] {
		m := catalogs[lang]
		for _, k := range enKeys {
			if _, ok := m[k]; !ok {
				t.Errorf("locale %s missing key %q present in en.json", lang, k)
			}
		}
		for k := range m {
			if _, ok := catalogs["en"][k]; !ok {
				t.Errorf("locale %s has extra key %q missing in en.json", lang, k)
			}
		}
	}
}

func TestFiveLanguagePhase2KeysAlignedAndQuotaNoteUpdated(t *testing.T) {
	langs := []string{"en", "zh-CN", "zh-TW", "ja", "ko"}
	phase2Keys := []string{
		"inspect.quota.note",
		"inspect.label.speed",
		"inspect.label.cost_source",
		"sync.status.updated",
		"sync.status.skipped",
		"sync.status.offline",
		"sync.status.failed",
		"tui.field.offline",
		"tui.field.cost_source",
	}
	forbiddenOldCopy := map[string][]string{
		"en":    {"zero network polling"},
		"zh-CN": {"零云端轮询", "零网络轮询"},
		"zh-TW": {"零雲端輪詢", "零網路輪詢"},
		"ja":    {"外部通信なし"},
		"ko":    {"네트워크 폴링 없음"},
	}

	catalogs := make(map[string]map[string]string, len(langs))
	for _, lang := range langs {
		raw, err := os.ReadFile(filepath.Join("locales", lang+".json"))
		if err != nil {
			t.Fatalf("read locales/%s.json: %v", lang, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("parse locales/%s.json: %v", lang, err)
		}
		catalogs[lang] = m

		for _, key := range phase2Keys {
			if strings.TrimSpace(m[key]) == "" {
				t.Errorf("locale %s missing or empty Phase 2 key %q", lang, key)
			}
		}

		note := m["inspect.quota.note"]
		for _, old := range forbiddenOldCopy[lang] {
			if strings.Contains(strings.ToLower(note), strings.ToLower(old)) {
				t.Errorf("locale %s inspect.quota.note still contains outdated zero-network wording %q: %q", lang, old, note)
			}
		}
		if !strings.Contains(note, "behavior.offline") || !strings.Contains(note, "AGENT_HUD_OFFLINE") {
			t.Errorf("locale %s inspect.quota.note must document behavior.offline and AGENT_HUD_OFFLINE toggle: %q", lang, note)
		}
	}

	// Exact 100% key parity across all 5 locale files.
	for _, lang := range langs[1:] {
		if len(catalogs[lang]) != len(catalogs["en"]) {
			t.Errorf("locale %s key count %d != en key count %d", lang, len(catalogs[lang]), len(catalogs["en"]))
		}
		for k := range catalogs["en"] {
			if _, ok := catalogs[lang][k]; !ok {
				t.Errorf("locale %s missing key %q present in en.json", lang, k)
			}
		}
	}
}

func TestLazyLocaleLoadingConcurrentRaceSafe(t *testing.T) {
	customDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(customDir, "fr.json"), []byte(`{"hud.ctx":"contexte"}`), 0o600); err != nil {
		t.Fatalf("write fr.json: %v", err)
	}
	tr, err := i18n.NewEmbedTranslator(customDir)
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}

	langs := []string{"en", "zh-CN", "zh-TW", "ja", "ko", "fr", "fr-CA", "unknown"}
	done := make(chan struct{}, len(langs)*4)
	for _, lang := range langs {
		for g := 0; g < 4; g++ {
			l := lang
			go func() {
				defer func() { done <- struct{}{} }()
				got := tr.Text(l, "hud.ctx", nil)
				if got == "" || got == "hud.ctx" {
					t.Errorf("Text(%q, hud.ctx) = %q, want resolved label", l, got)
				}
				if l == "fr" || l == "fr-CA" {
					if got != "contexte" {
						t.Errorf("Text(%q, hud.ctx) = %q, want contexte", l, got)
					}
				}
			}()
		}
	}
	for i := 0; i < len(langs)*4; i++ {
		<-done
	}
}

func TestMemoryOnlyTranslatorZeroWaitWhileCustomPackBlocks(t *testing.T) {
	customDir := t.TempDir()
	jaPath := filepath.Join(customDir, "ja.json")
	if err := os.WriteFile(jaPath, []byte(`{"hud.ctx":"CUSTOM_JA_CTX"}`), 0o600); err != nil {
		t.Fatalf("write ja.json: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var readCalls atomic.Int32

	tr, err := i18n.NewEmbedTranslatorWithReadFile(customDir, func(path string) ([]byte, error) {
		n := readCalls.Add(1)
		if n == 1 {
			close(entered)
			<-release
		}
		return os.ReadFile(path)
	})
	if err != nil {
		t.Fatalf("NewEmbedTranslatorWithReadFile: %v", err)
	}

	var memCap port.MemoryOnlyTranslator = tr

	// Launch a blocking custom-pack load for "ja".
	blockedDone := make(chan string, 1)
	go func() {
		blockedDone <- tr.Text("ja", "hud.ctx", nil)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for custom pack read to start blocking")
	}

	// While custom pack read is actively blocked, MemoryOnlyView MUST return immediately without lock wait or disk IO.
	memRes := make(chan string, 1)
	go func() {
		memTr := memCap.MemoryOnlyView()
		memRes <- memTr.Text("ja", "hud.ctx", nil) + "|" + memTr.HUD("en", "zh-CN", "hud.ctx", nil) + "|" + memTr.Text("ja", "hud.cache", nil) + "|" + memTr.HUD("en", "zh-CN", "hud.cache", nil)
	}()

	select {
	case got := <-memRes:
		if got != "ctx|ctx|キャッシュ|缓存" {
			t.Fatalf("MemoryOnlyView while custom blocked = %q, want %q", got, "ctx|ctx|キャッシュ|缓存")
		}
	case <-time.After(150 * time.Millisecond):
		close(release)
		t.Fatal("MemoryOnlyView blocked waiting for external custom pack lock/read")
	}

	if gotCalls := readCalls.Load(); gotCalls != 1 {
		close(release)
		t.Fatalf("MemoryOnlyView triggered external file read: readCalls=%d, want 1", gotCalls)
	}

	// Unblock external custom pack and confirm it completes and publishes to snapshot.
	close(release)
	if got := <-blockedDone; got != "CUSTOM_JA_CTX" {
		t.Fatalf("blocked Text(ja) = %q, want CUSTOM_JA_CTX", got)
	}
	if got := memCap.MemoryOnlyView().Text("ja", "hud.ctx", nil); got != "CUSTOM_JA_CTX" {
		t.Fatalf("MemoryOnlyView after publish = %q, want CUSTOM_JA_CTX from atomic snapshot", got)
	}
	if gotCalls := readCalls.Load(); gotCalls != 1 {
		t.Fatalf("post-publish MemoryOnlyView triggered disk read: readCalls=%d, want 1", gotCalls)
	}
}

func TestFiveLocaleParityForPhase3TUIKeys(t *testing.T) {
	langs := []string{"en", "zh-CN", "zh-TW", "ja", "ko"}
	phase3Keys := []string{
		"tui.field.theme_name",
		"tui.opt.theme.default",
		"tui.opt.theme.tokyo-night",
		"tui.opt.theme.catppuccin-mocha",
		"tui.opt.theme.nord",
		"tui.opt.theme.minimal-mono",
		"tui.opt.theme.capsule",
		"tui.opt.reset_inherit",
		"tui.field.padding_left",
		"tui.field.padding_right",
		"tui.field.padding_top",
		"tui.field.row_gap",
		"tui.field.align_mode",
		"tui.field.min_gap",
		"tui.field.path_style",
		"tui.field.path_depth",
		"tui.field.path_max_length",
		"tui.opt.align.between",
		"tui.opt.align.flow",
		"tui.opt.path.basename",
		"tui.opt.path.tail",
		"tui.opt.path.fish",
		"tui.opt.path.full",
	}

	catalogs := make(map[string]map[string]string, len(langs))
	for _, lang := range langs {
		raw, err := os.ReadFile(filepath.Join("locales", lang+".json"))
		if err != nil {
			t.Fatalf("read locales/%s.json: %v", lang, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("parse locales/%s.json: %v", lang, err)
		}
		catalogs[lang] = m
		for _, k := range phase3Keys {
			if strings.TrimSpace(m[k]) == "" {
				t.Errorf("locale %s missing or empty Phase 3 TUI key %q", lang, k)
			}
		}
	}

	// Verify 100% identical key set across all 5 locales.
	for _, lang := range langs[1:] {
		if len(catalogs[lang]) != len(catalogs["en"]) {
			t.Errorf("locale %s key count = %d, want %d (en)", lang, len(catalogs[lang]), len(catalogs["en"]))
		}
		for k := range catalogs["en"] {
			if _, ok := catalogs[lang][k]; !ok {
				t.Errorf("locale %s missing key %q", lang, k)
			}
		}
		for k := range catalogs[lang] {
			if _, ok := catalogs["en"][k]; !ok {
				t.Errorf("locale %s has extra key %q", lang, k)
			}
		}
	}
}

func TestResolveLocaleAutoEnvLanguageListTraditionalChineseAndSystemFallback(t *testing.T) {
	customDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(customDir, "pt-BR.json"), []byte(`{"hud.ctx":"contexto"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := i18n.NewEmbedTranslator(customDir)
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}

	cases := []struct {
		name string
		cfg  string
		env  map[string]string
		want string
	}{
		{"auto_env_falls_to_lang_ja", "auto", map[string]string{"AGENT_HUD_LOCALE": "auto", "LANG": "ja_JP.UTF-8"}, "ja"},
		{"auto_env_falls_to_system_locale_zh_cn", "auto", map[string]string{"AGENT_HUD_LOCALE": "AUTO", "AGENT_HUD_SYSTEM_LOCALE": "zh-CN"}, "zh-CN"},
		{"posix_and_unknown_penetrate_to_language_ja", "auto", map[string]string{"LC_ALL": "C.UTF-8", "LANG": "zz_ZZ.UTF-8", "LANGUAGE": "ja_JP"}, "ja"},
		{"language_list_zh_tw_first", "auto", map[string]string{"LANGUAGE": "zh_TW:zh_CN:en"}, "zh-TW"},
		{"language_list_skips_empty_auto_posix", "auto", map[string]string{"LANGUAGE": ":auto:C:C.UTF-8:POSIX.UTF-8:ja_JP.UTF-8:en"}, "ja"},
		{"language_list_skips_unknown_to_ko", "auto", map[string]string{"LANGUAGE": "zz_ZZ:ko_KR.UTF-8"}, "ko"},
		{"language_list_hits_custom_pt_br", "auto", map[string]string{"LANGUAGE": "pt_BR:zh_CN"}, "pt-BR"},
		{"lang_custom_pt_br_beats_system_locale", "auto", map[string]string{"LANG": "pt_BR.UTF-8", "AGENT_HUD_SYSTEM_LOCALE": "zh-CN"}, "pt-BR"},
		{"system_locale_zh_hant_hk", "auto", map[string]string{"AGENT_HUD_SYSTEM_LOCALE": "zh-Hant-HK"}, "zh-TW"},
		{"system_locale_zh_hans_sg", "auto", map[string]string{"AGENT_HUD_SYSTEM_LOCALE": "zh-Hans-SG"}, "zh-CN"},
		{"lang_ja_beats_system_locale_zh_cn", "auto", map[string]string{"LANG": "ja_JP.UTF-8", "AGENT_HUD_SYSTEM_LOCALE": "zh-CN"}, "ja"},
		{"empty_env_defaults_en", "auto", map[string]string{}, "en"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tr.ResolveLocale(tc.cfg, tc.env); got != tc.want {
				t.Errorf("ResolveLocale(%q, %v) = %q, want %q", tc.cfg, tc.env, got, tc.want)
			}
		})
	}

	// Diskless MemoryOnlyView().ResolveLocale must perform ZERO disk reads!
	t.Run("memory_only_view_zero_disk_reads", func(t *testing.T) {
		trNoDisk, err := i18n.NewEmbedTranslatorWithReadFile(customDir, func(p string) ([]byte, error) {
			t.Fatalf("MemoryOnlyView triggered unexpected disk read: %s", p)
			return nil, os.ErrPermission
		})
		if err != nil {
			t.Fatal(err)
		}
		mem := trNoDisk.MemoryOnlyView()
		got := mem.ResolveLocale("auto", map[string]string{
			"LC_ALL":   "C.UTF-8",
			"LANG":     "zz_ZZ.UTF-8",
			"LANGUAGE": "ja_JP",
		})
		if got != "ja" {
			t.Fatalf("MemoryOnlyView().ResolveLocale = %q, want ja", got)
		}
	})
}

func TestFiveLanguageCLICatalogKeyParityAndNonEmpty(t *testing.T) {
	langs := []string{"en", "zh-CN", "zh-TW", "ja", "ko"}
	requiredCLIKeys := []string{
		"cli.help.tagline", "cli.help.usage",
		"cli.help.group.core", "cli.help.group.lifecycle", "cli.help.group.other",
		"cli.help.available_commands", "cli.help.flags", "cli.help.global_flags", "cli.help.more_info",
		"cli.help.cmd.setup", "cli.help.cmd.config", "cli.help.cmd.inspect", "cli.help.cmd.preview",
		"cli.help.cmd.doctor", "cli.help.cmd.update", "cli.help.cmd.init", "cli.help.cmd.wire",
		"cli.help.cmd.unwire", "cli.help.cmd.path", "cli.help.cmd.sync", "cli.help.cmd.uninstall",
		"cli.help.cmd.version", "cli.help.cmd.completion", "cli.help.cmd.help",
		"cli.flag.help", "cli.flag.verbose", "cli.flag.popup", "cli.flag.version", "cli.flag.json",
		"cli.err.invalid_args", "cli.err.run_help_hint", "cli.err.unknown_command",
		"cli.out.update.updated_arrow", "cli.out.update.up_to_date", "cli.out.update.available",
		"cli.out.update.folded_all", "cli.out.update.failed_prefix",
		"cli.out.doctor.title", "cli.out.doctor.fix_title", "cli.out.doctor.sec.env", "cli.out.doctor.sec.hosts",
		"cli.out.path.ready", "cli.out.init.detect_title", "cli.out.wire.wired", "cli.out.wire.unwired",
		"cli.out.sync.title", "cli.out.uninstall.plan_title", "cli.out.config.scope_global",
	}

	catalogs := make(map[string]map[string]string, len(langs))
	for _, lang := range langs {
		raw, err := os.ReadFile(filepath.Join("locales", lang+".json"))
		if err != nil {
			t.Fatalf("read locales/%s.json: %v", lang, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("parse locales/%s.json: %v", lang, err)
		}
		catalogs[lang] = m
		for _, reqKey := range requiredCLIKeys {
			if strings.TrimSpace(m[reqKey]) == "" {
				t.Errorf("locale %s missing or empty CLI key %q", lang, reqKey)
			}
		}
	}

	for _, lang := range langs[1:] {
		if len(catalogs[lang]) != len(catalogs["en"]) {
			t.Errorf("locale %s key count = %d, want %d (en)", lang, len(catalogs[lang]), len(catalogs["en"]))
		}
		for k := range catalogs["en"] {
			if _, ok := catalogs[lang][k]; !ok {
				t.Errorf("locale %s missing key %q present in en.json", lang, k)
			}
		}
		for k := range catalogs[lang] {
			if _, ok := catalogs["en"][k]; !ok {
				t.Errorf("locale %s has extra key %q missing in en.json", lang, k)
			}
		}
	}
}

func TestCustomLocaleExceeding2MiBIgnoredWithoutOOM(t *testing.T) {
	const limit = 2 << 20

	customDir := t.TempDir()
	// 1. Oversized (2 MiB + 1) override for an embedded locale (ja) starting with valid JSON prefix.
	prefix := `{"hud.ctx":"OVERSIZED_JA_CTX"}`
	oversized := prefix + strings.Repeat(" ", limit-len(prefix)+1)
	if len(oversized) != limit+1 {
		t.Fatalf("oversized len = %d, want %d", len(oversized), limit+1)
	}
	if err := os.WriteFile(filepath.Join(customDir, "ja.json"), []byte(oversized), 0o600); err != nil {
		t.Fatalf("write oversized ja.json: %v", err)
	}

	// 2. Oversized (2 MiB + 1) custom-only locale (pt-BR) should fall back to built-in en.
	ptPrefix := `{"hud.ctx":"OVERSIZED_PT_CTX"}`
	ptOversized := ptPrefix + strings.Repeat(" ", limit-len(ptPrefix)+1)
	if err := os.WriteFile(filepath.Join(customDir, "pt-BR.json"), []byte(ptOversized), 0o600); err != nil {
		t.Fatalf("write oversized pt-BR.json: %v", err)
	}

	// 3. Exact 2 MiB custom locale (fr) must still load cleanly.
	frPrefix := `{"hud.ctx":"EXACT_2MIB_FR_CTX"}`
	frExact := frPrefix + strings.Repeat(" ", limit-len(frPrefix))
	if len(frExact) != limit {
		t.Fatalf("frExact len = %d, want %d", len(frExact), limit)
	}
	if err := os.WriteFile(filepath.Join(customDir, "fr.json"), []byte(frExact), 0o600); err != nil {
		t.Fatalf("write exact fr.json: %v", err)
	}

	tr, err := i18n.NewEmbedTranslator(customDir)
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}

	if got := tr.Text("ja", "hud.ctx", nil); got == "OVERSIZED_JA_CTX" || got != "ctx" {
		t.Fatalf("oversized ja.json was not ignored: got %q, want built-in \"ctx\"", got)
	}
	if got := tr.Text("pt-BR", "hud.ctx", nil); got == "OVERSIZED_PT_CTX" || got != "ctx" {
		t.Fatalf("oversized pt-BR.json was not ignored: got %q, want built-in en \"ctx\"", got)
	}
	if got := tr.Text("fr", "hud.ctx", nil); got != "EXACT_2MIB_FR_CTX" {
		t.Fatalf("exact 2 MiB fr.json failed to load: got %q, want EXACT_2MIB_FR_CTX", got)
	}
}
