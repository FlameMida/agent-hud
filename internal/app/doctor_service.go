package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

// DoctorService orchestrates environment, configuration, security, daemon, and smoke checks.
type DoctorService struct {
	version       string
	cfgStore      port.ConfigStore
	renderSvc     port.RenderUseCase
	settingsStore port.HostSettingsStore
	daemonProber  port.DaemonProber
	binInspector  port.BinaryInspector
	binEnv        map[string]string
	updateState   port.UpdateStateStore
}

// NewDoctorService constructs a DoctorService consuming port.HostSettingsStore directly.
func NewDoctorService(version string, cfgStore port.ConfigStore, renderSvc port.RenderUseCase, settingsStore port.HostSettingsStore) *DoctorService {
	return &DoctorService{
		version:       version,
		cfgStore:      cfgStore,
		renderSvc:     renderSvc,
		settingsStore: settingsStore,
	}
}

// SetDaemonProber injects a read-only companion daemon prober.
func (s *DoctorService) SetDaemonProber(p port.DaemonProber) {
	s.daemonProber = p
}

// SetBinaryInspector injects a read-only binary status inspector and environment map.
func (s *DoctorService) SetBinaryInspector(inspector port.BinaryInspector, env map[string]string) {
	s.binInspector = inspector
	s.binEnv = env
}

// SetUpdateStateStore injects a read-only cached update state store for zero-network diagnostics.
func (s *DoctorService) SetUpdateStateStore(store port.UpdateStateStore) {
	s.updateState = store
}

// Diagnose runs diagnostic checks for the given hostFilter ("claude", "agy", "pi", "codex", or "all") and workspace cwd.
func (s *DoctorService) Diagnose(ctx context.Context, hostFilter string, cwd string) (port.DoctorReport, error) {
	filter := strings.ToLower(strings.TrimSpace(hostFilter))
	if filter == "" {
		filter = "all"
	}

	var hostsToCheck []string
	switch filter {
	case "all":
		hostsToCheck = []string{"claude", "agy", "pi", "codex"}
	case "claude", "agy", "pi", "codex":
		hostsToCheck = []string{filter}
	default:
		return port.DoctorReport{}, fmt.Errorf("invalid host filter %q (expected claude, agy, pi, codex, or all)", hostFilter)
	}

	report := port.DoctorReport{
		BinaryVersion: s.version,
		Hosts:         make([]port.HostCheck, 0, len(hostsToCheck)),
		ConfigValid:   true,
	}
	if s.binInspector != nil {
		bs := s.binInspector.InspectBinary(s.version, s.binEnv)
		report.Binary = &bs
	}

	// 1. Validate configuration & capture any workspace security warnings.
	var effectiveProfile config.Profile
	var cfgLoadErr error
	if s.cfgStore != nil {
		prof, warnings, err := s.cfgStore.LoadEffective(cwd, "")
		effectiveProfile = prof
		cfgLoadErr = err
		if err != nil {
			report.ConfigValid = false
			report.ConfigError = err.Error()
		}
		report.SecurityWarnings = warnings
	}

	// 1b. Read-only cached self-update summary (strictly zero network and zero disk writes).
	if s.updateState != nil {
		policyHost := ""
		if filter != "all" {
			policyHost = filter
		}
		netPolicy := config.ResolveEffectiveNetworkPolicy(effectiveProfile, config.Profile{}, policyHost, s.binEnv, false, cfgLoadErr)
		st, hasSt := s.updateState.LoadState()
		latest := strings.TrimSpace(st.LatestVersion)
		updateAvailable := false
		if hasSt && latest != "" {
			if cmp, ok := semver.Compare(s.version, latest); ok && cmp < 0 {
				updateAvailable = true
			}
		}
		uc := port.UpdateCheck{
			Mode:            netPolicy.UpdateMode,
			Offline:         netPolicy.Offline,
			CurrentVersion:  s.version,
			LatestVersion:   latest,
			UpdateAvailable: updateAvailable,
			LastCheckUnix:   st.LastCheckUnix,
			NextAllowedUnix: st.NextAllowedUnix,
			LastAction:      st.LastAction,
			LastReason:      st.LastReason,
			LastError:       st.LastError,
		}
		report.Update = &uc
	}

	// 2. Inspect host wiring via port.HostSettingsStore.
	for _, h := range hostsToCheck {
		if s.settingsStore != nil {
			st, err := s.settingsStore.Inspect(h)
			if err != nil {
				report.Hosts = append(report.Hosts, port.HostCheck{
					Host:          h,
					Wired:         false,
					StatusMessage: err.Error(),
				})
				continue
			}
			msg := strings.TrimSpace(st.StatusMessage)
			if msg == "" {
				msg = "not wired"
				if st.Wired {
					msg = "wired"
				} else if st.ForeignOwner {
					msg = "foreign statusLine configured"
				}
			}
			report.Hosts = append(report.Hosts, port.HostCheck{
				Host:             st.Host,
				Detected:         st.Detected,
				Wired:            st.Wired,
				SettingsPath:     st.SettingsPath,
				Command:          st.Command,
				ForeignOwner:     st.ForeignOwner,
				Ownership:        st.Ownership,
				HooksWired:       st.HooksWired,
				HooksPath:        st.HooksPath,
				SkillPath:        st.SkillPath,
				SkillStatus:      st.SkillStatus,
				SkillError:       st.SkillError,
				WireStatePresent: st.WireStatePresent,
				WireStateDrift:   st.WireStateDrift,
				StatusMessage:    msg,
			})
		} else {
			report.Hosts = append(report.Hosts, port.HostCheck{
				Host:          h,
				Wired:         false,
				StatusMessage: "host settings store not configured",
			})
		}
	}

	// 3. Read-only companion daemon health probe (never spawns a daemon; warnings are non-blocking).
	if s.daemonProber != nil {
		check, probeErr := s.daemonProber.Probe(ctx)
		if check.Running && check.Version != "" && s.version != "" && check.Version != s.version {
			check.VersionMismatch = true
			check.Warning = fmt.Sprintf("running daemon version %s differs from binary %s", check.Version, s.version)
		} else if check.StaleSocket && check.Warning == "" {
			check.Warning = "stale daemon socket detected; it will self-heal on next daemon start"
		} else if probeErr != nil && strings.TrimSpace(check.Warning) == "" {
			check.Warning = fmt.Sprintf("daemon probe failed: %v", probeErr)
		}
		report.Daemon = &check
	}

	// 4. Smoke-render check against EVERY targeted host.
	if s.renderSvc != nil {
		allSmokeOK := true
		for _, h := range hostsToCheck {
			req := port.RenderRequest{
				HostID:        h,
				RawStdin:      smokePayloadForHost(h, cwd),
				WidthOverride: 100,
				CWD:           cwd,
				SkipSnapshot:  true,
				ReadOnly:      true,
			}
			if h == "codex" {
				req.Format = "uitree"
			}
			var out []byte
			var emitOK bool
			var err error
			if metaSvc, ok := s.renderSvc.(port.RenderWithMetaUseCase); ok {
				var res port.RenderResult
				res, err = metaSvc.RenderWithMeta(ctx, req)
				out = res.Output
				emitOK = res.EmitSucceeded
			} else {
				out, err = s.renderSvc.Render(ctx, req)
				emitOK = err == nil && len(out) > 0
			}
			if err != nil || !emitOK {
				allSmokeOK = false
				continue
			}
			if h == "codex" {
				if !isValidUiTreeJSON(out) {
					allSmokeOK = false
				}
			}
		}
		report.SmokeRenderOK = allSmokeOK
	}

	report.OK = report.ConfigValid && report.SmokeRenderOK
	return RedactDoctorReport(report), nil
}

func smokePayloadForHost(host, cwd string) []byte {
	switch host {
	case "pi":
		return []byte(`{"model":{"provider":"anthropic","id":"claude-sonnet-4","display_name":"SmokeCheck"},"context":{"used_tokens":1000,"max_tokens":100000,"used_percentage":1}}`)
	case "codex":
		doc := map[string]any{
			"app":     map[string]any{"cli_version": "0.174.0", "display_mode": "standard"},
			"account": map[string]any{"rate_limits": []any{}},
			"config":  map[string]any{"statusline_items": []any{}},
			"thread": map[string]any{
				"id":        "smoke",
				"name":      nil,
				"agent":     map[string]any{"state": "ready"},
				"model":     map[string]any{"provider": "openai", "id": "gpt-5.4", "display_name": "SmokeCheck"},
				"workspace": map[string]any{"cwd": cwd},
				"usage": map[string]any{
					"context": map[string]any{
						"used_tokens":         1000,
						"context_window_size": 100000,
						"used_percentage":     1,
					},
				},
			},
		}
		b, _ := json.Marshal(doc)
		return b
	default:
		return []byte(`{"model":{"display_name":"SmokeCheck"}}`)
	}
}
