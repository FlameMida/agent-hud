package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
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
func (s *WireService) Wire(ctx context.Context, host string, replace bool) (port.WireResult, error) {
	return s.WireWithOptions(ctx, host, port.WireOptions{Replace: replace})
}

// WireWithOptions validates the target host and applies host wiring options.
func (s *WireService) WireWithOptions(_ context.Context, host string, opts port.WireOptions) (port.WireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h != "claude" && h != "agy" && h != "pi" && h != "codex" {
		return port.WireResult{}, fmt.Errorf("invalid host %q (expected claude, agy, pi, or codex)", host)
	}
	if s.store == nil {
		return port.WireResult{}, fmt.Errorf("host settings store unavailable")
	}
	return s.store.WireWithOptions(h, s.binaryPath, opts)
}

// Unwire removes agent-hud from host settings or restores any backed-up third-party statusLine.
func (s *WireService) Unwire(_ context.Context, host string) (port.UnwireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h != "claude" && h != "agy" && h != "pi" && h != "codex" {
		return port.UnwireResult{}, fmt.Errorf("invalid host %q (expected claude, agy, pi, or codex)", host)
	}
	if s.store == nil {
		return port.UnwireResult{}, fmt.Errorf("host settings store unavailable")
	}
	return s.store.Unwire(h)
}
