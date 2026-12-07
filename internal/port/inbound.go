package port

import "context"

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
