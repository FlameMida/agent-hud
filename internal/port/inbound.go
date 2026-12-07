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
