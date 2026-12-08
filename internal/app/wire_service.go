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
	if !IsWireableHost(h) {
		return port.WireResult{}, fmt.Errorf("invalid host %q (expected %s)", host, WireableHostList)
	}
	if s.store == nil {
		return port.WireResult{}, fmt.Errorf("host settings store unavailable")
	}
	return s.store.WireWithOptions(h, s.binaryPath, opts)
}

// Unwire removes agent-hud from host settings or restores any backed-up third-party statusLine.
func (s *WireService) Unwire(_ context.Context, host string) (port.UnwireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if !IsWireableHost(h) {
		return port.UnwireResult{}, fmt.Errorf("invalid host %q (expected %s)", host, WireableHostList)
	}
	if s.store == nil {
		return port.UnwireResult{}, fmt.Errorf("host settings store unavailable")
	}
	return s.store.Unwire(h)
}

// WireableHosts lists every host whose status line agent-hud can wire/unwire, in display order.
var WireableHosts = []string{"claude", "agy", "pi", "codex", "kimi", "qwen", "cursor", "grok", "copilot"}

// WireableHostList is the human-readable enumeration used in CLI error messages.
const WireableHostList = "claude, agy, pi, codex, kimi, qwen, cursor, grok, or copilot"

// IsWireableHost reports whether host is a wireable host identifier (case-insensitive).
func IsWireableHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	for _, candidate := range WireableHosts {
		if candidate == h {
			return true
		}
	}
	return false
}
