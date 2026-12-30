package app_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubRenderNormalizer struct{}

func (stubRenderNormalizer) ID() string { return "claude" }
func (stubRenderNormalizer) Normalize(_ []byte, _ map[string]string) (hud.CanonicalState, error) {
	return hud.CanonicalState{
		HostID: "claude",
		Model:  hud.ModelInfo{DisplayName: "Sonnet 4"},
		Status: hud.AgentStatus{State: "ready"},
	}, nil
}
func (stubRenderNormalizer) DetectWidth(_ []byte, _ map[string]string, _ int) int { return 120 }

type stubRenderConfigStore struct {
	profile config.Profile
	loadErr error
}

func (s *stubRenderConfigStore) LoadEffective(_, _ string) (config.Profile, []config.SecurityWarning, error) {
	return config.CloneProfile(s.profile), nil, s.loadErr
}
func (s *stubRenderConfigStore) Set(_ bool, _ string, _ map[string]string) error { return nil }
func (s *stubRenderConfigStore) Unset(_ bool, _ string, _ []string) error        { return nil }
func (s *stubRenderConfigStore) Undo(_ bool, _ string) error                     { return nil }
func (s *stubRenderConfigStore) Reset(_ bool, _ string) error                    { return nil }
func (s *stubRenderConfigStore) SchemaJSON() []byte                              { return nil }
func (s *stubRenderConfigStore) LoadEditable(_ bool, _ string) (port.EditableConfig, error) {
	return port.EditableConfig{}, nil
}
func (s *stubRenderConfigStore) SaveDraft(_ bool, _ string, _, _ config.Profile, _ string, _ bool) (string, error) {
	return "", nil
}

type captureNoticeEmitter struct {
	mu     sync.Mutex
	lastIR layout.LayoutIR
}

func (e *captureNoticeEmitter) Emit(ir layout.LayoutIR, _ config.ThemeSpec, _ int) ([]byte, error) {
	e.mu.Lock()
	e.lastIR = ir
	e.mu.Unlock()
	if ir.Notice != "" {
		return []byte("HUD\n" + ir.Notice + "\n"), nil
	}
	return []byte("HUD\n"), nil
}

func (e *captureNoticeEmitter) LastNotice() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastIR.Notice
}

type stubHotUpdateStateStore struct {
	mu     sync.Mutex
	state  port.UpdateState
	exists bool
	active bool
}

func (s *stubHotUpdateStateStore) TryLock() (func(), bool, error) { return func() {}, true, nil }
func (s *stubHotUpdateStateStore) AcquireLockWithWait(_ context.Context, _ time.Duration) (func(), bool, error) {
	return func() {}, true, nil
}
func (s *stubHotUpdateStateStore) LoadState() (port.UpdateState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.exists
}
func (s *stubHotUpdateStateStore) LoadStateChecked() (port.UpdateState, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.exists, nil
}
func (s *stubHotUpdateStateStore) SaveState(st port.UpdateState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = st
	s.exists = true
	return nil
}
func (s *stubHotUpdateStateStore) IsPendingAttemptActive(_ *port.PendingUpdateAttempt, _ int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}
func (s *stubHotUpdateStateStore) StageDir() string { return "" }

type spyBackgroundUpdateTrigger struct {
	mu    sync.Mutex
	calls []port.BackgroundUpdateRequest
}

func (s *spyBackgroundUpdateTrigger) TriggerUpdate(req port.BackgroundUpdateRequest) error {
	s.mu.Lock()
	s.calls = append(s.calls, req)
	s.mu.Unlock()
	return nil
}

func (s *spyBackgroundUpdateTrigger) Calls() []port.BackgroundUpdateRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]port.BackgroundUpdateRequest(nil), s.calls...)
}

func TestRenderService_TrustedTriggerDebounceAutoSilenceAndNotifyPrecedence(t *testing.T) {
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}

	baseNow := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	newSvc := func(prof config.Profile, loadErr error, version string, st port.UpdateState, hasSt bool) (*app.RenderService, *captureNoticeEmitter, *spyBackgroundUpdateTrigger, *time.Time) {
		cfgStore := &stubRenderConfigStore{profile: prof, loadErr: loadErr}
		emitter := &captureNoticeEmitter{}
		updStore := &stubHotUpdateStateStore{state: st, exists: hasSt}
		updTrig := &spyBackgroundUpdateTrigger{}
		curNow := baseNow

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": stubRenderNormalizer{}},
			cfgStore,
			nil, nil, nil,
			layout.NewBuilder(tr),
			emitter,
			tr,
		)
		svc.SetNowFn(func() time.Time { return curNow })
		svc.SetUpdateSupport(version, updStore, updTrig)
		return svc, emitter, updTrig, &curNow
	}

	t.Run("20_rapid_renders_debounced_to_1_trigger_within_60s_and_carries_host", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Update.Mode = "auto"
		svc, _, trig, curNow := newSvc(prof, nil, "2.0.2", port.UpdateState{}, false)

		for i := 0; i < 20; i++ {
			*curNow = baseNow.Add(time.Duration(i) * time.Second)
			if _, err := svc.Render(context.Background(), port.RenderRequest{
				HostID: "claude",
				CWD:    "/tmp/proj",
			}); err != nil {
				t.Fatalf("Render %d: %v", i, err)
			}
		}
		calls := trig.Calls()
		if len(calls) != 1 {
			t.Fatalf("20 rapid renders triggered %d times, want 1 (60s debounce)", len(calls))
		}
		if calls[0].HostID != "claude" {
			t.Fatalf("TriggerUpdate HostID = %q, want claude", calls[0].HostID)
		}

		// Advance past 60s debounce window -> triggers a second time.
		*curNow = baseNow.Add(61 * time.Second)
		if _, err := svc.Render(context.Background(), port.RenderRequest{
			HostID: "claude",
			CWD:    "/tmp/proj",
		}); err != nil {
			t.Fatalf("Render after 61s: %v", err)
		}
		if got := len(trig.Calls()); got != 2 {
			t.Fatalf("after 61s debounce window triggered %d times, want 2", got)
		}
	})

	t.Run("auto_mode_silent_zero_notice", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Update.Mode = "auto"
		svc, emitter, _, _ := newSvc(prof, nil, "2.0.2", port.UpdateState{
			LatestVersion: "2.0.3",
			LastCheckUnix: baseNow.Unix(),
		}, true)

		res, err := svc.RenderWithMeta(context.Background(), port.RenderRequest{HostID: "claude"})
		if err != nil {
			t.Fatalf("RenderWithMeta: %v", err)
		}
		if res.HudHasNotice || emitter.LastNotice() != "" {
			t.Fatalf("mode=auto must emit zero notice, got HudHasNotice=%v Notice=%q", res.HudHasNotice, emitter.LastNotice())
		}
	})

	t.Run("notify_mode_shows_localized_notice_and_preserves_config_recovery_warning", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "zh-CN"
		prof.HUDLocale = "zh-CN"
		prof.Update.Mode = "notify"

		st := port.UpdateState{
			LatestVersion: "2.0.3",
			LastCheckUnix: baseNow.Unix(),
		}

		// Normal config -> shows localized v2.0.3 + agent-hud update notice.
		svc, emitter, _, _ := newSvc(prof, nil, "2.0.2", st, true)
		res, err := svc.RenderWithMeta(context.Background(), port.RenderRequest{HostID: "claude"})
		if err != nil {
			t.Fatalf("RenderWithMeta notify: %v", err)
		}
		notice := emitter.LastNotice()
		if !res.HudHasNotice {
			t.Fatalf("mode=notify with update available must set HudHasNotice=true, notice=%q", notice)
		}
		if !strings.Contains(notice, "v2.0.3") || !strings.Contains(notice, "agent-hud update") {
			t.Fatalf("mode=notify notice = %q, want localized v2.0.3 and agent-hud update", notice)
		}
		if !strings.Contains(notice, "新版本") {
			t.Fatalf("zh-CN notify notice = %q, want localized Chinese text", notice)
		}

		// ErrConfigRecoveredFromUndo -> higher-priority config recovery warning MUST NOT be overwritten!
		svcUndo, emitterUndo, trigUndo, _ := newSvc(prof, port.ErrConfigRecoveredFromUndo, "2.0.2", st, true)
		resUndo, err := svcUndo.RenderWithMeta(context.Background(), port.RenderRequest{HostID: "claude"})
		if err != nil {
			t.Fatalf("RenderWithMeta undo: %v", err)
		}
		undoNotice := emitterUndo.LastNotice()
		if !resUndo.HudHasNotice {
			t.Fatalf("ErrConfigRecoveredFromUndo must set HudHasNotice=true")
		}
		if strings.Contains(undoNotice, "v2.0.3") || !strings.Contains(undoNotice, "doctor --fix") {
			t.Fatalf("ErrConfigRecoveredFromUndo notice overwritten by update notice: got %q", undoNotice)
		}
		if len(trigUndo.Calls()) != 0 {
			t.Fatalf("config error must suppress background update trigger, got %d", len(trigUndo.Calls()))
		}
	})

	t.Run("mcp_prepare_render_discard_zero_trigger_and_commit_once", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Update.Mode = "auto"
		svc, _, trig, _ := newSvc(prof, nil, "2.0.2", port.UpdateState{}, false)

		// Discarded PrepareRender -> ZERO trigger and does not consume debounce window.
		_, err := svc.PrepareRender(context.Background(), port.RenderRequest{HostID: "claude"})
		if err != nil {
			t.Fatalf("PrepareRender discarded: %v", err)
		}
		if got := len(trig.Calls()); got != 0 {
			t.Fatalf("discarded PrepareRender triggered %d times, want 0", got)
		}

		// Winning PrepareRender + Commit -> triggers ONCE.
		prep, err := svc.PrepareRender(context.Background(), port.RenderRequest{HostID: "claude"})
		if err != nil {
			t.Fatalf("PrepareRender winning: %v", err)
		}
		if got := len(trig.Calls()); got != 0 {
			t.Fatalf("before Commit() triggered %d times, want 0", got)
		}
		prep.Commit()
		if got := len(trig.Calls()); got != 1 {
			t.Fatalf("after Commit() triggered %d times, want 1", got)
		}
	})

	t.Run("gates_readonly_offline_host_offline_dev_ipc_config_and_cooldown_zero_trigger", func(t *testing.T) {
		trueVal := true

		cases := []struct {
			name    string
			profFn  func() config.Profile
			version string
			state   port.UpdateState
			hasSt   bool
			req     port.RenderRequest
		}{
			{
				name: "ReadOnly",
				profFn: func() config.Profile {
					p, _ := config.PresetProfile("full")
					return p
				},
				version: "2.0.2",
				req:     port.RenderRequest{HostID: "claude", ReadOnly: true},
			},
			{
				name: "RequestOffline",
				profFn: func() config.Profile {
					p, _ := config.PresetProfile("full")
					return p
				},
				version: "2.0.2",
				req:     port.RenderRequest{HostID: "claude", Offline: true},
			},
			{
				name: "EnvOffline",
				profFn: func() config.Profile {
					p, _ := config.PresetProfile("full")
					return p
				},
				version: "2.0.2",
				req:     port.RenderRequest{HostID: "claude", Env: map[string]string{"AGENT_HUD_OFFLINE": "1"}},
			},
			{
				name: "HostOverrideOffline",
				profFn: func() config.Profile {
					p, _ := config.PresetProfile("full")
					p.HostOverrides = map[string]*config.Profile{
						"claude": {Behavior: config.BehaviorSpec{Offline: &trueVal}},
					}
					return p
				},
				version: "2.0.2",
				req:     port.RenderRequest{HostID: "claude"},
			},
			{
				name: "DevBuild",
				profFn: func() config.Profile {
					p, _ := config.PresetProfile("full")
					return p
				},
				version: "dev",
				req:     port.RenderRequest{HostID: "claude"},
			},
			{
				name: "IPCNonDefaultConfigPath",
				profFn: func() config.Profile {
					p, _ := config.PresetProfile("full")
					return p
				},
				version: "2.0.2",
				req: port.RenderRequest{
					HostID:              "claude",
					ConfigPath:          "/tmp/ipc-custom.jsonc",
					IsCLIExplicitConfig: false,
				},
			},
			{
				name: "CooldownActive",
				profFn: func() config.Profile {
					p, _ := config.PresetProfile("full")
					return p
				},
				version: "2.0.2",
				state: port.UpdateState{
					LastCheckUnix: baseNow.Unix() - 60,
				},
				hasSt: true,
				req:   port.RenderRequest{HostID: "claude"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				svc, _, trig, _ := newSvc(tc.profFn(), nil, tc.version, tc.state, tc.hasSt)
				if _, err := svc.Render(context.Background(), tc.req); err != nil {
					t.Fatalf("Render(%s): %v", tc.name, err)
				}
				if got := len(trig.Calls()); got != 0 {
					t.Fatalf("%s triggered %d times, want 0", tc.name, got)
				}
			})
		}
	})
}
