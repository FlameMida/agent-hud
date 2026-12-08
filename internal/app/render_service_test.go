package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubNormalizer struct {
	id    string
	width int
	state hud.CanonicalState
	err   error
}

func (s stubNormalizer) ID() string { return s.id }
func (s stubNormalizer) DetectWidth(_ []byte, _ map[string]string, _ int) int {
	return s.width
}
func (s stubNormalizer) Normalize(_ []byte, _ map[string]string) (hud.CanonicalState, error) {
	return s.state, s.err
}

type stubEmitter struct {
	lastIR    layout.LayoutIR
	lastWidth int
	out       []byte
}

func (e *stubEmitter) Emit(ir layout.LayoutIR, _ config.ThemeSpec, widthBudget int) ([]byte, error) {
	e.lastIR = ir
	e.lastWidth = widthBudget
	return e.out, nil
}

func TestRenderServiceDegradesGracefullyOnNormalizerError(t *testing.T) {
	em := &stubEmitter{out: []byte("ok\n")}
	svc := app.NewRenderService(map[string]port.HostNormalizer{
		"claude": stubNormalizer{
			id:    "claude",
			width: 100,
			state: hud.CanonicalState{HostID: "claude"},
			err:   errors.New("malformed stdin"),
		},
	}, nil, nil, nil, nil, nil, em, nil)

	out, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:   "claude",
		RawStdin: []byte("{bad"),
	})
	if err != nil {
		t.Fatalf("Render should degrade instead of failing, got err: %v", err)
	}
	if len(out) == 0 {
		t.Fatalf("expected emitted fallback output, got empty")
	}
	if em.lastWidth != 100 {
		t.Fatalf("expected width budget 100, got %d", em.lastWidth)
	}
}
