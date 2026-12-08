package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
)

// DoctorService orchestrates environment, configuration, security, daemon, and smoke checks.
type DoctorService struct {
	version       string
	cfgStore      port.ConfigStore
	renderSvc     port.RenderUseCase
	settingsStore port.HostSettingsStore
	daemonProber  port.DaemonProber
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

// Diagnose runs diagnostic checks for the given hostFilter (any wireable host or "all") and workspace cwd.
func (s *DoctorService) Diagnose(ctx context.Context, hostFilter string, cwd string) (port.DoctorReport, error) {
	filter := strings.ToLower(strings.TrimSpace(hostFilter))
	if filter == "" {
		filter = "all"
	}

	var hostsToCheck []string
	switch filter {
	case "all":
		hostsToCheck = append([]string(nil), WireableHosts...)
	default:
		if !IsWireableHost(filter) {
			return port.DoctorReport{}, fmt.Errorf("invalid host filter %q (expected %s, or all)", hostFilter, WireableHostList)
		}
		hostsToCheck = []string{filter}
	}

	report := port.DoctorReport{
		BinaryVersion: s.version,
		ConfigValid:   true,
	}

	// 1. Validate configuration & capture any workspace security warnings.
	if s.cfgStore != nil {
		_, warnings, err := s.cfgStore.LoadEffective(cwd, "")
		if err != nil {
			report.ConfigValid = false
			report.ConfigError = err.Error()
		}
		report.SecurityWarnings = warnings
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
				Host:          st.Host,
				Detected:      st.Detected,
				Wired:         st.Wired,
				SettingsPath:  st.SettingsPath,
				Command:       st.Command,
				ForeignOwner:  st.ForeignOwner,
				StatusMessage: msg,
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
		check, _ := s.daemonProber.Probe(ctx)
		if check.Running && check.Version != "" && s.version != "" && check.Version != s.version {
			check.VersionMismatch = true
			check.Warning = fmt.Sprintf("running daemon version %s differs from binary %s", check.Version, s.version)
		} else if check.StaleSocket && check.Warning == "" {
			check.Warning = "stale daemon socket detected; it will self-heal on next daemon start"
		}
		report.Daemon = &check
	}

	// 4. Smoke-render check against EVERY targeted host.
	if s.renderSvc != nil {
		allSmokeOK := true
		for _, h := range hostsToCheck {
			req := port.RenderRequest{
				HostID:        h,
				RawStdin:      smokePayloadForHost(h),
				WidthOverride: 100,
				CWD:           cwd,
				SkipSnapshot:  true,
			}
			if h == "codex" {
				req.Format = "uitree"
			}
			out, err := s.renderSvc.Render(ctx, req)
			if err != nil || len(out) == 0 {
				allSmokeOK = false
				continue
			}
			if h == "codex" {
				trimmed := bytes.TrimSpace(out)
				if !json.Valid(trimmed) || bytes.Equal(trimmed, []byte("null")) {
					allSmokeOK = false
				}
			}
		}
		report.SmokeRenderOK = allSmokeOK
	}

	report.OK = report.ConfigValid && report.SmokeRenderOK
	return report, nil
}

func smokePayloadForHost(host string) []byte {
	switch host {
	case "pi":
		return []byte(`{"model":{"provider":"anthropic","id":"claude-sonnet-4","display_name":"SmokeCheck"},"context":{"used_tokens":1000,"max_tokens":100000,"used_percentage":1}}`)
	case "codex":
		return []byte(`{"app":{"cli_version":"0.174.0","display_mode":"standard"},"account":{"rate_limits":[]},"config":{"statusline_items":[]},"thread":{"id":"smoke","agent":{"state":"ready"},"model":{"provider":"openai","id":"gpt-5.4","display_name":"SmokeCheck"},"workspace":{},"usage":{"context":{"used_tokens":1000,"context_window_size":100000,"used_percentage":1}}}}`)
	case "kimi":
		return []byte(`{"model":"SmokeCheck","permissionMode":"manual","planMode":false,"contextUsage":0.01,"maxContextTokens":100000}`)
	case "qwen":
		return []byte(`{"session_id":"smoke","model":{"display_name":"SmokeCheck"},"workspace":{"current_dir":"/tmp"},"context_window":{"context_window_size":100000,"used_percentage":1}}`)
	case "cursor":
		return []byte(`{"session_id":"smoke","cwd":"/tmp","model":{"display_name":"SmokeCheck"},"workspace":{"current_dir":"/tmp"},"context_window":{"context_window_size":100000,"used_percentage":1}}`)
	case "grok":
		return []byte(`{"session_id":"smoke","cwd":"/tmp","model":{"display_name":"SmokeCheck"},"workspace":{"current_dir":"/tmp"},"context_window":{"context_window_size":100000,"used_percentage":1},"trigger":"state"}`)
	case "copilot":
		return []byte(`{"session_id":"smoke","cwd":"/tmp","model":{"display_name":"SmokeCheck"},"workspace":{"current_dir":"/tmp"},"context_window":{"context_window_size":100000,"used_percentage":1}}`)
	default:
		return []byte(`{"model":{"display_name":"SmokeCheck"}}`)
	}
}
