package app

import (
	"context"

	"github.com/FlameMida/agent-hud/internal/port"
)

// PathService orchestrates user-level PATH inspection, installation, and reversible removal with redacted outputs.
type PathService struct {
	pathMgr port.PathConfigurator
}

var _ port.PathUseCase = (*PathService)(nil)

// NewPathService constructs a PathService backed by the shared PathConfigurator.
func NewPathService(pathMgr port.PathConfigurator) *PathService {
	return &PathService{pathMgr: pathMgr}
}

func (s *PathService) Status(_ context.Context, env map[string]string) (port.PathConfigReport, error) {
	rep := s.pathMgr.InspectPath(env)
	return RedactPathConfigReport(rep), nil
}

func (s *PathService) Install(ctx context.Context, env map[string]string, opts port.PathInstallOptions) (port.PathConfigReport, int, error) {
	rep, err := s.pathMgr.InstallPath(ctx, env, opts)
	redacted := RedactPathConfigReport(rep)
	if err != nil || !redacted.OK {
		return redacted, 1, err
	}
	return redacted, 0, nil
}

func (s *PathService) Uninstall(ctx context.Context, env map[string]string) (port.PathConfigReport, int, error) {
	rep, err := s.pathMgr.UninstallPath(ctx, env)
	redacted := RedactPathConfigReport(rep)
	if err != nil || !redacted.OK {
		return redacted, 1, err
	}
	return redacted, 0, nil
}
