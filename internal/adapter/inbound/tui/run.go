package tui

import (
	"context"
	"io"

	tea "charm.land/bubbletea/v2"
)

// RunStudio starts the full-screen Bubble Tea v2 Config Studio program.
func RunStudio(ctx context.Context, deps Deps, opts StudioOptions, in io.Reader, out io.Writer) (openWizard bool, err error) {
	model, err := NewStudioModel(deps, opts)
	if err != nil {
		return false, err
	}
	progOpts := []tea.ProgramOption{tea.WithContext(ctx)}
	if in != nil {
		progOpts = append(progOpts, tea.WithInput(in))
	}
	if out != nil {
		progOpts = append(progOpts, tea.WithOutput(out))
	}
	p := tea.NewProgram(model, progOpts...)
	finalModel, err := p.Run()
	if err != nil {
		return false, err
	}
	if sm, ok := finalModel.(*StudioModel); ok {
		return sm.OpenWizardRequested(), nil
	}
	return model.OpenWizardRequested(), nil
}
