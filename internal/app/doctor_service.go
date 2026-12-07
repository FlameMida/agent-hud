package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/maverick/agent-hud/internal/port"
)

// HostInspector is an optional read-only hook for inspecting host settings wiring.
type HostInspector interface {
	InspectHost(host string) (port.HostCheck, error)
}

// DoctorService orchestrates environment, configuration, security, and smoke checks.
type DoctorService struct {
	version   string
	cfgStore  port.ConfigStore
	renderSvc port.RenderUseCase
	inspector HostInspector
}

// NewDoctorService constructs a DoctorService.
func NewDoctorService(version string, cfgStore port.ConfigStore, renderSvc port.RenderUseCase, inspector HostInspector) *DoctorService {
	return &DoctorService{
		version:   version,
		cfgStore:  cfgStore,
		renderSvc: renderSvc,
		inspector: inspector,
	}
}

// Diagnose runs diagnostic checks for the given hostFilter ("claude", "agy", or "all") and workspace cwd.
func (s *DoctorService) Diagnose(ctx context.Context, hostFilter string, cwd string) (port.DoctorReport, error) {
	filter := strings.ToLower(strings.TrimSpace(hostFilter))
	if filter == "" {
		filter = "all"
	}

	var hostsToCheck []string
	switch filter {
	case "all":
		hostsToCheck = []string{"claude", "agy"}
	case "claude", "agy":
		hostsToCheck = []string{filter}
	default:
		return port.DoctorReport{}, fmt.Errorf("invalid host filter %q (expected claude, agy, or all)", hostFilter)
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

	// 2. Inspect host statusLine wiring when an inspector is attached.
	for _, h := range hostsToCheck {
		if s.inspector != nil {
			chk, err := s.inspector.InspectHost(h)
			if err != nil {
				chk = port.HostCheck{
					Host:          h,
					Wired:         false,
					StatusMessage: err.Error(),
				}
			}
			report.Hosts = append(report.Hosts, chk)
		} else {
			report.Hosts = append(report.Hosts, port.HostCheck{
				Host:          h,
				Wired:         false,
				StatusMessage: "host inspector not configured",
			})
		}
	}

	// 3. Smoke-render check against the first target host.
	if s.renderSvc != nil {
		smokeHost := hostsToCheck[0]
		out, err := s.renderSvc.Render(ctx, port.RenderRequest{
			HostID:        smokeHost,
			RawStdin:      []byte(`{"model":{"display_name":"SmokeCheck"}}`),
			WidthOverride: 100,
			CWD:           cwd,
		})
		report.SmokeRenderOK = err == nil && len(out) > 0
	}

	report.OK = report.ConfigValid && report.SmokeRenderOK
	return report, nil
}
