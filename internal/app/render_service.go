package app

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

// RenderService orchestrates host normalization, layout construction, and emission.
type RenderService struct {
	hosts      map[string]port.HostNormalizer
	emitter    port.TargetEmitter
	theme      config.ThemeSpec
	thresholds config.ThresholdsSpec
}

// NewRenderService constructs a RenderService with explicit port dependencies.
func NewRenderService(hosts map[string]port.HostNormalizer, emitter port.TargetEmitter) *RenderService {
	return &RenderService{
		hosts:      hosts,
		emitter:    emitter,
		theme:      config.DefaultTheme(),
		thresholds: config.DefaultThresholds(),
	}
}

// Render executes a single HUD render pass and degrades gracefully on input errors.
func (s *RenderService) Render(_ context.Context, req port.RenderRequest) ([]byte, error) {
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	norm := s.hosts[hostID]

	widthBudget := req.WidthOverride
	if widthBudget <= 0 {
		if norm != nil {
			widthBudget = norm.DetectWidth(req.RawStdin, req.Env, 0)
		} else {
			widthBudget = 120
		}
	}

	state := hud.CanonicalState{
		HostID:      hostID,
		WidthBudget: widthBudget,
	}
	if norm != nil {
		if normalized, err := norm.Normalize(req.RawStdin, req.Env); err == nil {
			state = normalized
		} else {
			state = normalized
		}
	}
	state.WidthBudget = widthBudget

	ir := s.buildMinimalIR(state)
	if s.emitter == nil {
		return nil, nil
	}
	out, err := s.emitter.Emit(ir, s.theme, widthBudget)
	if err != nil {
		return nil, nil
	}
	return out, nil
}

func (s *RenderService) buildMinimalIR(state hud.CanonicalState) layout.LayoutIR {
	var left []layout.SegmentNode

	modelName := state.Model.DisplayName
	if modelName == "" {
		modelName = "model:--"
	}
	left = append(left, layout.SegmentNode{
		ID: "model",
		Spans: []layout.Span{{
			Kind: layout.SpanText,
			Text: modelName,
			Role: layout.RoleModel,
		}},
	})

	if state.Context.HasPct || state.Context.HasLimit {
		role := thresholdRole(state.Context.UsedPct, s.thresholds.Context)
		left = append(left, layout.SegmentNode{
			ID: "context",
			Spans: []layout.Span{
				{Kind: layout.SpanText, Text: "ctx ", Role: layout.RoleMuted},
				{Kind: layout.SpanText, Text: fmt.Sprintf("%.0f%%", math.Round(state.Context.UsedPct)), Role: role},
			},
		})
	}

	if state.Workspace.ProjectName != "" {
		left = append(left, layout.SegmentNode{
			ID: "project",
			Spans: []layout.Span{{
				Kind: layout.SpanText,
				Text: state.Workspace.ProjectName,
				Role: layout.RoleProject,
			}},
		})
	}

	if state.Git != nil && state.Git.Branch != "" {
		left = append(left, layout.SegmentNode{
			ID: "git",
			Spans: []layout.Span{{
				Kind: layout.SpanText,
				Text: "⎇ " + state.Git.Branch,
				Role: layout.RoleGit,
			}},
		})
	}

	var row2 []layout.SegmentNode
	if len(state.Quotas) > 0 {
		var qSpans []layout.Span
		for i, q := range state.Quotas {
			if i > 0 {
				qSpans = append(qSpans, layout.Span{Kind: layout.SpanText, Text: " ", Role: layout.RoleMuted})
			}
			role := thresholdRole(q.Ratio.UsedPct, s.thresholds.Quota)
			qSpans = append(qSpans,
				layout.Span{Kind: layout.SpanText, Text: q.Label + " ", Role: layout.RoleMuted},
				layout.Span{Kind: layout.SpanText, Text: fmt.Sprintf("%.0f%%", math.Round(q.Ratio.UsedPct)), Role: role},
			)
		}
		row2 = append(row2, layout.SegmentNode{ID: "quota", Spans: qSpans})
	}

	var row3 []layout.SegmentNode
	if state.Session != nil && state.Session.Title != "" {
		row3 = append(row3, layout.SegmentNode{
			ID: "session",
			Spans: []layout.Span{{
				Kind: layout.SpanText,
				Text: "▸ " + state.Session.Title,
				Role: layout.RoleMuted,
			}},
		})
	}

	rows := []layout.RowNode{{Left: left}}
	if len(row2) > 0 {
		rows = append(rows, layout.RowNode{Left: row2})
	}
	if len(row3) > 0 {
		rows = append(rows, layout.RowNode{Left: row3})
	}

	return layout.LayoutIR{
		Rows: rows,
	}
}

func thresholdRole(pct float64, pair config.ThresholdPair) layout.ColorRole {
	if pair.Critical > 0 && pct >= pair.Critical {
		return layout.RoleCritical
	}
	if pair.Warn > 0 && pct >= pair.Warn {
		return layout.RoleWarn
	}
	return layout.RoleOK
}
