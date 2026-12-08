package uitree_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func buildBenchLayoutIR() layout.LayoutIR {
	return layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows: []layout.RowNode{
			{
				Left: []layout.SegmentNode{
					{ID: "status", Spans: []layout.Span{{Kind: layout.SpanText, Text: "⚙ 运行中", Role: layout.RoleAccent, Bold: true}}},
					{ID: "model", Spans: []layout.Span{{Kind: layout.SpanText, Text: "GPT-6.2", Role: layout.RoleModel, Bold: true}}},
					{ID: "context", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "上下文 ", Role: layout.RoleMuted},
						{Kind: layout.SpanBar, Text: "█░░░░░░░░░", Role: layout.RoleOK},
						{Kind: layout.SpanText, Text: " ", Role: layout.RoleDefault},
						{Kind: layout.SpanText, Text: "10%", Role: layout.RoleOK},
						{Kind: layout.SpanText, Text: " (100k/1M)", Role: layout.RoleMuted},
					}},
					{ID: "project", Spans: []layout.Span{{Kind: layout.SpanLink, Text: "agent-hud", URL: "https://github.com/FlameMida/agent-hud", Role: layout.RoleProject}}},
					{ID: "git", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "⎇ main [+2 !3 ↑1]", Role: layout.RoleGit},
						{Kind: layout.SpanText, Text: " +48", Role: layout.RoleOK},
						{Kind: layout.SpanText, Text: " -12", Role: layout.RoleCritical},
					}},
				},
				Right: []layout.SegmentNode{
					{ID: "duration", Spans: []layout.Span{{Kind: layout.SpanText, Text: "14m", Role: layout.RoleMuted}}},
					{ID: "cost", Spans: []layout.Span{{Kind: layout.SpanText, Text: "$0.48", Role: layout.RoleNumber, Bold: true}}},
				},
			},
			{
				Left: []layout.SegmentNode{
					{ID: "quota", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "5小时 ", Role: layout.RoleMuted},
						{Kind: layout.SpanBar, Text: "███████░░░", Role: layout.RoleWarn},
						{Kind: layout.SpanText, Text: " ", Role: layout.RoleDefault},
						{Kind: layout.SpanText, Text: "75%", Role: layout.RoleWarn},
						{Kind: layout.SpanText, Text: " (1h42m)", Role: layout.RoleMuted},
						{Kind: layout.SpanText, Text: " │ ", Role: layout.RoleSeparator},
						{Kind: layout.SpanText, Text: "7天 ", Role: layout.RoleMuted},
						{Kind: layout.SpanBar, Text: "███░░░░░░░", Role: layout.RoleOK},
						{Kind: layout.SpanText, Text: " ", Role: layout.RoleDefault},
						{Kind: layout.SpanText, Text: "31%", Role: layout.RoleOK},
						{Kind: layout.SpanText, Text: " (4d)", Role: layout.RoleMuted},
					}},
					{ID: "cache", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "缓存 ", Role: layout.RoleMuted},
						{Kind: layout.SpanBar, Text: "████░", Role: layout.RoleOK},
						{Kind: layout.SpanText, Text: " ", Role: layout.RoleDefault},
						{Kind: layout.SpanText, Text: "88%", Role: layout.RoleOK},
					}},
					{ID: "tokens", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "令牌 ", Role: layout.RoleMuted},
						{Kind: layout.SpanText, Text: "142.5k", Role: layout.RoleNumber, Bold: true},
						{Kind: layout.SpanText, Text: " (118k↑ 24.5k↓)", Role: layout.RoleMuted},
					}},
				},
				Right: []layout.SegmentNode{
					{ID: "speed", Spans: []layout.Span{{Kind: layout.SpanText, Text: "68 tok/s", Role: layout.RoleAccent}}},
				},
			},
			{
				Left: []layout.SegmentNode{
					{ID: "tools", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "▸ Bash go test ./...", Role: layout.RoleAccent},
						{Kind: layout.SpanText, Text: " │ ✓ Read ×4", Role: layout.RoleMuted},
					}},
					{ID: "agents", Spans: []layout.Span{{Kind: layout.SpanText, Text: "子代理 2/3", Role: layout.RoleAccent}}},
					{ID: "tasks", Spans: []layout.Span{{Kind: layout.SpanText, Text: "任务 3/5", Role: layout.RoleOK}}},
					{ID: "mcp", Spans: []layout.Span{{Kind: layout.SpanText, Text: "mcp:3", Role: layout.RoleMuted}}},
				},
				Right: []layout.SegmentNode{
					{ID: "environment", Spans: []layout.Span{{Kind: layout.SpanText, Text: "sbx:on", Role: layout.RoleMuted}}},
					{ID: "memory", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "内存 ", Role: layout.RoleMuted},
						{Kind: layout.SpanText, Text: "78%", Role: layout.RoleWarn},
					}},
				},
			},
		},
	}
}

func BenchmarkEmit(b *testing.B) {
	em := uitree.NewEmitter()
	theme := config.DefaultTheme()
	ir := buildBenchLayoutIR()
	sample, err := em.Emit(ir, theme, 120)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(sample)))
	for b.Loop() {
		out, err := em.Emit(ir, theme, 120)
		if err != nil {
			b.Fatal(err)
		}
		if len(out) == 0 {
			b.Fatal("empty UiTree JSON")
		}
	}
}

func BenchmarkMeasureTree(b *testing.B) {
	em := uitree.NewEmitter()
	sample, err := em.Emit(buildBenchLayoutIR(), config.DefaultTheme(), 120)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(sample)))
	for b.Loop() {
		st, err := uitree.MeasureTree(sample)
		if err != nil || st.NonNullNodes == 0 {
			b.Fatalf("MeasureTree failed: %+v %v", st, err)
		}
	}
}
