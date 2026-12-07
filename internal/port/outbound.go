package port

import (
	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/domain/layout"
)

// Translator is the outbound localization port shared cleanly with the layout domain.
type Translator = layout.Translator

// HostNormalizer translates host-specific stdin JSON and terminal width into CanonicalState.
type HostNormalizer interface {
	ID() string
	DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int
	Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error)
}

// TargetEmitter serializes a LayoutIR into target-specific output (e.g., ANSI text).
type TargetEmitter interface {
	Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error)
}
