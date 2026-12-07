package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/maverick/agent-hud/internal/port"
)

// WireService coordinates safe host statusLine wiring and backup restoration.
type WireService struct {
	store      port.HostSettingsStore
	binaryPath string
}

// NewWireService constructs a WireService targeting the stable binaryPath.
func NewWireService(store port.HostSettingsStore, binaryPath string) *WireService {
	return &WireService{
		store:      store,
		binaryPath: binaryPath,
	}
}

// Wire validates the target host and binds the stable agent-hud binary into host settings.
func (s *WireService) Wire(_ context.Context, host string, replace bool) (port.WireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h != "claude" && h != "agy" {
		return port.WireResult{}, fmt.Errorf("invalid host %q (expected claude or agy)", host)
	}
	if s.store == nil {
		return port.WireResult{}, fmt.Errorf("host settings store unavailable")
	}
	return s.store.Wire(h, s.binaryPath, replace)
}

// Unwire removes agent-hud from host settings or restores any backed-up third-party statusLine.
func (s *WireService) Unwire(_ context.Context, host string) (port.UnwireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h != "claude" && h != "agy" {
		return port.UnwireResult{}, fmt.Errorf("invalid host %q (expected claude or agy)", host)
	}
	if s.store == nil {
		return port.UnwireResult{}, fmt.Errorf("host settings store unavailable")
	}
	return s.store.Unwire(h)
}
