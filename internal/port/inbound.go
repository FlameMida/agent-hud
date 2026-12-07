package port

import (
	"context"

	"github.com/maverick/agent-hud/internal/domain/config"
)

// RenderRequest carries host-provided input for a single HUD render pass.
type RenderRequest struct {
	HostID        string
	RawStdin      []byte
	Env           map[string]string
	WidthOverride int
	ConfigPath    string
	CWD           string
}

// RenderUseCase renders a normalized HUD statusline for a host.
type RenderUseCase interface {
	Render(ctx context.Context, req RenderRequest) ([]byte, error)
}

// PreviewRequest configures an offline HUD preview render.
type PreviewRequest struct {
	HostID    string
	Width     int
	Preset    string
	Locale    string
	HUDLocale string
	Icons     string
	Env       map[string]string
}

// PreviewUseCase renders a sample HUD preview for visual inspection.
type PreviewUseCase interface {
	Preview(ctx context.Context, req PreviewRequest) ([]byte, error)
}

// ConfigUseCase manages comment-preserving JSONC configuration operations.
type ConfigUseCase interface {
	Get(cwd, dotPath string) (string, error)
	Set(cwd string, project bool, assignments []string) error
	Unset(cwd string, project bool, keys []string) error
	Undo(cwd string, project bool) error
	Reset(cwd string, project bool) error
	Schema() []byte
}

// Ensure config import stays referenced for future inbound DTOs if needed.
var _ = config.SecurityWarning{}
