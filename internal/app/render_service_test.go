package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubNormalizer struct {
	id    string
	width int
	state hud.CanonicalState
	err   error
}

func (s stubNormalizer) ID() string { return s.id }
func (s stubNormalizer) DetectWidth(_ []byte, _ map[string]string, _ int) int {
	return s.width
}
func (s stubNormalizer) Normalize(_ []byte, _ map[string]string) (hud.CanonicalState, error) {
	return s.state, s.err
}

type stubEmitter struct {
	lastIR    layout.LayoutIR
	lastWidth int
	out       []byte
}

func (e *stubEmitter) Emit(ir layout.LayoutIR, _ config.ThemeSpec, widthBudget int) ([]byte, error) {
	e.lastIR = ir
	e.lastWidth = widthBudget
	return e.out, nil
}

func TestRenderServiceDegradesGracefullyOnNormalizerError(t *testing.T) {
	em := &stubEmitter{out: []byte("ok\n")}
	svc := app.NewRenderService(map[string]port.HostNormalizer{
		"claude": stubNormalizer{
			id:    "claude",
			width: 100,
			state: hud.CanonicalState{HostID: "claude"},
			err:   errors.New("malformed stdin"),
		},
	}, nil, nil, nil, nil, nil, em, nil)

	out, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:   "claude",
		RawStdin: []byte("{bad"),
	})
	if err != nil {
		t.Fatalf("Render should degrade instead of failing, got err: %v", err)
	}
	if len(out) == 0 {
		t.Fatalf("expected emitted fallback output, got empty")
	}
	if em.lastWidth != 100 {
		t.Fatalf("expected width budget 100, got %d", em.lastWidth)
	}
}

func TestAgentHUDLocaleAutoDoesNotOverrideConfiguredLocaleAcrossServices(t *testing.T) {
	makeStdin := func() []byte {
		raw, _ := json.Marshal(map[string]any{
			"model": map[string]any{"id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
			"context_window": map[string]any{
				"context_window_size": 200_000,
				"used_percentage":     25.0,
				"current_usage": map[string]any{
					"input_tokens":            10_000,
					"cache_read_input_tokens": 40_000,
				},
			},
		})
		return raw
	}

	// (a) Normal RenderService.Render + InspectService with Translator: config locale="ko" + AGENT_HUD_LOCALE="auto", LANG="ja_JP.UTF-8" -> "ko".
	t.Run("a_normal_render_and_inspect_with_translator_prefer_configured_ko", func(t *testing.T) {
		tr, err := i18n.NewEmbedTranslator("")
		if err != nil {
			t.Fatal(err)
		}
		prof, _ := config.PresetProfile("full")
		prof.Locale = "ko"
		prof.HUDLocale = "inherit"

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: prof},
			nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		env := map[string]string{"AGENT_HUD_LOCALE": "auto", "LANG": "ja_JP.UTF-8"}
		out, err := svc.Render(context.Background(), port.RenderRequest{
			HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: t.TempDir(), Env: env,
		})
		if err != nil {
			t.Fatal(err)
		}
		plain := stripTestANSI(string(out))
		if !strings.Contains(plain, "캐시") {
			t.Fatalf("Render with config=ko + AGENT_HUD_LOCALE=auto expected Korean label 캐시, got:\n%s", plain)
		}

		inspectSvc := app.NewInspectService(nil, nil, nil, nil)
		inspectSvc.SetConfigStore(staticConfigStore{profile: prof})
		inspectSvc.SetTranslator(tr)
		rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{HostID: "claude", CWD: t.TempDir(), Env: env})
		if err != nil {
			t.Fatal(err)
		}
		if rep.EffectiveLocale != "ko" {
			t.Fatalf("Inspect EffectiveLocale = %q, want ko", rep.EffectiveLocale)
		}
	})

	// (b) InspectService without Translator (tr == nil) fallback loop.
	t.Run("b_inspect_without_translator_fallback_loop", func(t *testing.T) {
		profKo, _ := config.PresetProfile("full")
		profKo.Locale = "ko"
		svcKo := app.NewInspectService(nil, nil, nil, nil)
		svcKo.SetConfigStore(staticConfigStore{profile: profKo})
		repKo, err := svcKo.Inspect(context.Background(), port.InspectRequest{
			HostID: "claude", CWD: t.TempDir(),
			Env: map[string]string{"AGENT_HUD_LOCALE": "auto", "LANG": "ja_JP.UTF-8"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if repKo.EffectiveLocale != "ko" {
			t.Fatalf("no-translator Inspect (cfg=ko, AGENT_HUD_LOCALE=auto) = %q, want ko", repKo.EffectiveLocale)
		}

		profAuto, _ := config.PresetProfile("full")
		profAuto.Locale = "auto"
		svcAuto := app.NewInspectService(nil, nil, nil, nil)
		svcAuto.SetConfigStore(staticConfigStore{profile: profAuto})
		repJa, err := svcAuto.Inspect(context.Background(), port.InspectRequest{
			HostID: "claude", CWD: t.TempDir(),
			Env: map[string]string{
				"AGENT_HUD_LOCALE": "auto",
				"LC_ALL":           "C.UTF-8",
				"LANG":             "zz_ZZ.UTF-8",
				"LANGUAGE":         "ja_JP",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if repJa.EffectiveLocale != "ja" {
			t.Fatalf("no-translator Inspect (cfg=auto, LC_ALL=C.UTF-8, LANG=zz_ZZ, LANGUAGE=ja_JP) = %q, want ja", repJa.EffectiveLocale)
		}
	})

	// (c) Warm RenderFallback keeps cached locale="ko" despite AGENT_HUD_LOCALE="auto", LC_ALL="en_US.UTF-8".
	t.Run("c_warm_render_fallback_preserves_cached_ko", func(t *testing.T) {
		tr, _ := i18n.NewEmbedTranslator("")
		prof, _ := config.PresetProfile("full")
		prof.Locale = "ko"
		prof.HUDLocale = "inherit"
		ws := t.TempDir()

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: prof},
			nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		if _, err := svc.Render(context.Background(), port.RenderRequest{
			HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: ws,
		}); err != nil {
			t.Fatal(err)
		}
		fbOut, err := svc.RenderFallback(port.RenderRequest{
			HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: ws,
			Env: map[string]string{"AGENT_HUD_LOCALE": "auto", "LC_ALL": "en_US.UTF-8"},
		})
		if err != nil {
			t.Fatal(err)
		}
		plain := stripTestANSI(string(fbOut))
		if !strings.Contains(plain, "캐시") {
			t.Fatalf("warm RenderFallback should preserve cached ko (캐시), got:\n%s", plain)
		}
	})

	// (d) Cold diskless RenderFallback: zero disk reads & penetrates auto/POSIX/unknown to "ja".
	t.Run("d_cold_diskless_render_fallback_zero_disk_reads_and_ja", func(t *testing.T) {
		customDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(customDir, "pt-BR.json"), []byte(`{"hud.ctx":"contexto"}`), 0o600)
		tr, err := i18n.NewEmbedTranslatorWithReadFile(customDir, func(p string) ([]byte, error) {
			t.Fatalf("cold RenderFallback performed unexpected disk read: %s", p)
			return nil, os.ErrPermission
		})
		if err != nil {
			t.Fatal(err)
		}
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			nil, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		fbOut, err := svc.RenderFallback(port.RenderRequest{
			HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: t.TempDir(),
			Env: map[string]string{
				"AGENT_HUD_LOCALE": "auto",
				"LC_ALL":           "C.UTF-8",
				"LANG":             "zz_ZZ.UTF-8",
				"LANGUAGE":         "ja_JP",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		plain := stripTestANSI(string(fbOut))
		if !strings.Contains(plain, "キャッシュ") {
			t.Fatalf("cold RenderFallback expected Japanese label キャッシュ, got:\n%s", plain)
		}
	})

	// (e) Mid-render config reload via SetTestAfterCollectHook: ja -> ko with AGENT_HUD_LOCALE=auto, LC_ALL=en_US.UTF-8 -> final frame uses "ko".
	t.Run("e_mid_render_config_reload_picks_reloaded_ko", func(t *testing.T) {
		cfgDir := t.TempDir()
		ws := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		if err := os.WriteFile(cfgPath, []byte(`{"preset":"full","locale":"ja","hudLocale":"inherit"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgStore := jsonc.NewStore(cfgDir)
		tr, _ := i18n.NewEmbedTranslator("")

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			cfgStore, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		hookRan := false
		svc.SetTestAfterCollectHook(func() {
			hookRan = true
			_ = os.WriteFile(cfgPath, []byte(`{"preset":"full","locale":"ko","hudLocale":"inherit"}`), 0o600)
		})

		out, err := svc.Render(context.Background(), port.RenderRequest{
			HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: ws,
			Env: map[string]string{"AGENT_HUD_LOCALE": "auto", "LC_ALL": "en_US.UTF-8"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !hookRan {
			t.Fatal("SetTestAfterCollectHook did not execute")
		}
		plain := stripTestANSI(string(out))
		if !strings.Contains(plain, "캐시") {
			t.Fatalf("reloaded Render expected Korean label 캐시, got:\n%s", plain)
		}
	})

	// (f) Placeholder & unknown-catalog AGENT_HUD_LOCALE penetration across services, plus custom external pack pt-BR.
	t.Run("f_placeholder_and_unknown_agent_hud_locale_penetrate_and_custom_pack_works", func(t *testing.T) {
		customDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(customDir, "pt-BR.json"), []byte(`{"hud.ctx":"contexto","hud.cache":"cache-pt"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		tr, err := i18n.NewEmbedTranslator(customDir)
		if err != nil {
			t.Fatal(err)
		}
		prof, _ := config.PresetProfile("full")
		prof.Locale = "ko"
		prof.HUDLocale = "inherit"

		for _, badVal := range []string{"C.UTF-8", "zz_ZZ.UTF-8"} {
			env := map[string]string{"AGENT_HUD_LOCALE": badVal, "LANG": "ja_JP.UTF-8"}
			ws := t.TempDir()
			svc := app.NewRenderService(
				map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
				staticConfigStore{profile: prof},
				nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
			)
			out, err := svc.Render(context.Background(), port.RenderRequest{
				HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: ws, Env: env,
			})
			if err != nil {
				t.Fatal(err)
			}
			if plain := stripTestANSI(string(out)); !strings.Contains(plain, "캐시") {
				t.Fatalf("Render AGENT_HUD_LOCALE=%q expected ko (캐시), got:\n%s", badVal, plain)
			}
			fbOut, err := svc.RenderFallback(port.RenderRequest{
				HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: ws, Env: env,
			})
			if err != nil {
				t.Fatal(err)
			}
			if plain := stripTestANSI(string(fbOut)); !strings.Contains(plain, "캐시") {
				t.Fatalf("warm RenderFallback AGENT_HUD_LOCALE=%q expected ko (캐시), got:\n%s", badVal, plain)
			}

			insTr := app.NewInspectService(nil, nil, nil, nil)
			insTr.SetConfigStore(staticConfigStore{profile: prof})
			insTr.SetTranslator(tr)
			r1, _ := insTr.Inspect(context.Background(), port.InspectRequest{HostID: "claude", CWD: ws, Env: env})
			if r1.EffectiveLocale != "ko" {
				t.Fatalf("Inspect(tr) AGENT_HUD_LOCALE=%q = %q, want ko", badVal, r1.EffectiveLocale)
			}

			insNoTr := app.NewInspectService(nil, nil, nil, nil)
			insNoTr.SetConfigStore(staticConfigStore{profile: prof})
			r2, _ := insNoTr.Inspect(context.Background(), port.InspectRequest{HostID: "claude", CWD: ws, Env: env})
			if r2.EffectiveLocale != "ko" {
				t.Fatalf("Inspect(no-tr) AGENT_HUD_LOCALE=%q = %q, want ko", badVal, r2.EffectiveLocale)
			}
		}

		// Custom external pack pt-BR with AGENT_HUD_LOCALE="pt-BR" MUST activate "pt-BR"!
		svcCustom := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: prof},
			nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		outPt, err := svcCustom.Render(context.Background(), port.RenderRequest{
			HostID: "claude", RawStdin: makeStdin(), WidthOverride: 140, CWD: t.TempDir(),
			Env: map[string]string{"AGENT_HUD_LOCALE": "pt-BR"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if plain := stripTestANSI(string(outPt)); !strings.Contains(plain, "contexto") {
			t.Fatalf("Render AGENT_HUD_LOCALE=pt-BR expected custom pack label contexto, got:\n%s", plain)
		}
		insCustom := app.NewInspectService(nil, nil, nil, nil)
		insCustom.SetConfigStore(staticConfigStore{profile: prof})
		insCustom.SetTranslator(tr)
		rPt, _ := insCustom.Inspect(context.Background(), port.InspectRequest{
			HostID: "claude", CWD: t.TempDir(), Env: map[string]string{"AGENT_HUD_LOCALE": "pt-BR"},
		})
		if rPt.EffectiveLocale != "pt-BR" {
			t.Fatalf("Inspect(tr) AGENT_HUD_LOCALE=pt-BR = %q, want pt-BR", rPt.EffectiveLocale)
		}
	})
}
