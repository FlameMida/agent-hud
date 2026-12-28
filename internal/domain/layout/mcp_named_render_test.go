package layout_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func renderSingleMCPRow(state hud.CanonicalState, prof config.Profile, width int) (string, *layout.SegmentNode) {
	b := layout.NewBuilder(nil)
	ir := b.Build(state, prof, width)
	for _, row := range ir.Rows {
		for _, seg := range append(append([]layout.SegmentNode(nil), row.Left...), row.Right...) {
			if seg.ID == "mcp" {
				var sb strings.Builder
				for _, sp := range seg.Spans {
					sb.WriteString(sp.Text)
				}
				cp := seg
				return sb.String(), &cp
			}
		}
	}
	return "", nil
}

func makeMCPTestProfile(retentionSec int) config.Profile {
	p, _ := config.PresetProfile("full")
	p.Layout.Rows = []config.RowSpec{{Left: []string{"mcp"}}}
	p.Layout.Narrow.Rows = []config.RowSpec{{Left: []string{"mcp"}}}
	p.ExplicitWideRows = true
	p.ExplicitNarrowRows = true
	p.ProvenanceResolved = true
	p.Behavior.ActivityRetentionSec = &retentionSec
	return p
}

func TestMCPNamedPriorityExpiryAndRedaction(t *testing.T) {
	prof5 := makeMCPTestProfile(5)

	t.Run("5-tier priority: error > active > used > configured > count", func(t *testing.T) {
		baseNow := int64(103_000)
		// 1. Error wins over active, used, configured, count.
		stErr := hud.CanonicalState{
			HostID:    "agy",
			NowUnixMs: baseNow,
			Tools: []hud.ToolChip{
				{ID: "t-run", Name: "mcp:codegraph", Running: true, IsMCP: true, Category: "mcp"},
				{ID: "t-err", Name: "mcp:blender", Running: false, CompletedAtUnixMs: 100_000, HasError: true, IsMCP: true, Category: "mcp"},
			},
			MCP: &hud.MCPInfo{
				ServerCount:       3,
				UsedServers:       []string{"context7", "blender"},
				ConfiguredServers: []string{"blender", "context7", "github"},
			},
		}
		txt, seg := renderSingleMCPRow(stErr, prof5, 120)
		if txt != "⚠ mcp:blender err" {
			t.Fatalf("error tier = %q, want %q", txt, "⚠ mcp:blender err")
		}
		if seg == nil || len(seg.Spans) == 0 || seg.Spans[0].Role != layout.RoleCritical || !seg.Spans[0].Bold {
			t.Fatalf("error tier span styling = %+v, want RoleCritical+Bold", seg)
		}

		// 2. Active running wins over used, configured, count.
		stActive := hud.CanonicalState{
			HostID:    "agy",
			NowUnixMs: baseNow,
			Tools: []hud.ToolChip{
				{ID: "t-run", Name: "mcp:codegraph", Running: true, IsMCP: true, Category: "mcp"},
			},
			MCP: &hud.MCPInfo{
				ServerCount:       3,
				UsedServers:       []string{"context7", "blender"},
				ConfiguredServers: []string{"blender", "context7", "github"},
			},
		}
		txt, seg = renderSingleMCPRow(stActive, prof5, 120)
		if txt != "▸ mcp:codegraph" {
			t.Fatalf("active tier = %q, want %q", txt, "▸ mcp:codegraph")
		}
		if seg == nil || len(seg.Spans) == 0 || seg.Spans[0].Role != layout.RoleAccent || !seg.Spans[0].Bold {
			t.Fatalf("active tier span styling = %+v, want RoleAccent+Bold", seg)
		}

		// 3. Used wins over configured & count; wide shows up to 2, narrow shows 1 +N.
		stUsed := hud.CanonicalState{
			HostID:    "claude",
			NowUnixMs: baseNow,
			MCP: &hud.MCPInfo{
				ServerCount:       3,
				UsedServers:       []string{"context7", "blender"},
				ConfiguredServers: []string{"alpha", "beta", "gamma"},
			},
		}
		txtWide, segWide := renderSingleMCPRow(stUsed, prof5, 120)
		if txtWide != "mcp:context7, blender" {
			t.Fatalf("used tier wide = %q, want %q", txtWide, "mcp:context7, blender")
		}
		if segWide == nil || len(segWide.Spans) < 2 || segWide.Spans[0].Role != layout.RoleMuted || segWide.Spans[1].Role != layout.RoleNumber {
			t.Fatalf("used tier span styling = %+v, want RoleMuted + RoleNumber", segWide)
		}
		txtNarrow, _ := renderSingleMCPRow(stUsed, prof5, 80)
		if txtNarrow != "mcp:context7 +1" {
			t.Fatalf("used tier narrow = %q, want %q", txtNarrow, "mcp:context7 +1")
		}

		// 4. Configured wins over count; wide shows 2 +N, narrow shows 1 +N.
		stCfg := hud.CanonicalState{
			HostID:    "claude",
			NowUnixMs: baseNow,
			MCP: &hud.MCPInfo{
				ServerCount:       3,
				ConfiguredServers: []string{"blender", "context7", "github"},
			},
		}
		txtCfgWide, segCfg := renderSingleMCPRow(stCfg, prof5, 120)
		if txtCfgWide != "mcp:blender, context7 +1" {
			t.Fatalf("configured tier wide = %q, want %q", txtCfgWide, "mcp:blender, context7 +1")
		}
		if segCfg == nil || len(segCfg.Spans) == 0 || segCfg.Spans[0].Role != layout.RoleMuted {
			t.Fatalf("configured tier span styling = %+v, want RoleMuted", segCfg)
		}
		txtCfgNarrow, _ := renderSingleMCPRow(stCfg, prof5, 80)
		if txtCfgNarrow != "mcp:blender +2" {
			t.Fatalf("configured tier narrow = %q, want %q", txtCfgNarrow, "mcp:blender +2")
		}

		// 5. Count-only fallback when no names exist.
		stCount := hud.CanonicalState{
			HostID:    "pi",
			NowUnixMs: baseNow,
			MCP:       &hud.MCPInfo{ServerCount: 2},
		}
		txtCount, _ := renderSingleMCPRow(stCount, prof5, 120)
		if txtCount != "mcp:2" {
			t.Fatalf("count fallback = %q, want %q", txtCount, "mcp:2")
		}
	})

	t.Run("embedded secret redaction before truncation", func(t *testing.T) {
		st := hud.CanonicalState{
			HostID:    "claude",
			NowUnixMs: 103_000,
			Tools: []hud.ToolChip{
				{
					ID:                "t-sec",
					Name:              "mcp__sk-ant-dummy123456__find",
					Running:           false,
					CompletedAtUnixMs: 100_000,
					HasError:          true,
					IsMCP:             true,
					Category:          "mcp",
				},
			},
			MCP: &hud.MCPInfo{
				UsedServers:       []string{"sk-ant-dummy123456", "dev@example.com"},
				ConfiguredServers: []string{"agy-0123456789ab", "very-long-server-name-for-truncation-test"},
			},
		}
		txt, _ := renderSingleMCPRow(st, prof5, 120)
		for _, secret := range []string{"sk-ant", "dummy123456", "dev@example.com", "agy-0123456789ab"} {
			if strings.Contains(txt, secret) {
				t.Fatalf("renderMCP leaked sensitive token %q in %q", secret, txt)
			}
		}
		if !strings.Contains(txt, "***") {
			t.Fatalf("expected redacted placeholder *** in %q", txt)
		}

		// Verify long safe server name truncates cleanly to 16 cols (wide) and 12 cols (narrow).
		stLong := hud.CanonicalState{
			HostID: "claude",
			MCP: &hud.MCPInfo{
				UsedServers: []string{"super-long-enterprise-mcp-server"},
			},
		}
		wideTxt, _ := renderSingleMCPRow(stLong, prof5, 120)
		if wideName := strings.TrimPrefix(wideTxt, "mcp:"); layout.MeasureVisibleWidth(wideName) > 16 {
			t.Fatalf("wide MCP name %q exceeded 16 cols (got %d)", wideName, layout.MeasureVisibleWidth(wideName))
		}
		narrowTxt, _ := renderSingleMCPRow(stLong, prof5, 80)
		if narrowName := strings.TrimPrefix(narrowTxt, "mcp:"); layout.MeasureVisibleWidth(narrowName) > 12 {
			t.Fatalf("narrow MCP name %q exceeded 12 cols (got %d)", narrowName, layout.MeasureVisibleWidth(narrowName))
		}
	})

	t.Run("activityRetentionSec 0/5/60s expiry and recovery", func(t *testing.T) {
		mkState := func(nowMs int64) hud.CanonicalState {
			return hud.CanonicalState{
				HostID:    "claude",
				NowUnixMs: nowMs,
				Tools: []hud.ToolChip{
					{ID: "err-1", Name: "mcp:blender", Running: false, CompletedAtUnixMs: 100_000, HasError: true, IsMCP: true, Category: "mcp"},
				},
				Activity: &hud.ActivitySummary{MCPCompleted: 1, MCPErrors: 1},
				MCP: &hud.MCPInfo{
					ServerCount:       2,
					ErrorCount:        1,
					UsedServers:       []string{"blender"},
					ConfiguredServers: []string{"blender", "context7"},
				},
			}
		}

		// retention = 0 -> immediate expiry at T=100s
		txt0, _ := renderSingleMCPRow(mkState(100_000), makeMCPTestProfile(0), 120)
		if txt0 != "mcp:blender" {
			t.Fatalf("retention=0 at T=100s got %q, want %q", txt0, "mcp:blender")
		}

		// retention = 5 -> red at T=104.9s, recovers at T=105.0s
		txt5Active, _ := renderSingleMCPRow(mkState(104_900), makeMCPTestProfile(5), 120)
		if txt5Active != "⚠ mcp:blender err" {
			t.Fatalf("retention=5 at T=104.9s got %q, want %q", txt5Active, "⚠ mcp:blender err")
		}
		txt5Expired, _ := renderSingleMCPRow(mkState(105_000), makeMCPTestProfile(5), 120)
		if txt5Expired != "mcp:blender" {
			t.Fatalf("retention=5 at T=105.0s got %q, want %q", txt5Expired, "mcp:blender")
		}

		// retention = 60 -> red at T=159.9s, recovers at T=160.0s
		txt60Active, _ := renderSingleMCPRow(mkState(159_900), makeMCPTestProfile(60), 120)
		if txt60Active != "⚠ mcp:blender err" {
			t.Fatalf("retention=60 at T=159.9s got %q, want %q", txt60Active, "⚠ mcp:blender err")
		}
		txt60Expired, _ := renderSingleMCPRow(mkState(160_000), makeMCPTestProfile(60), 120)
		if txt60Expired != "mcp:blender" {
			t.Fatalf("retention=60 at T=160.0s got %q, want %q", txt60Expired, "mcp:blender")
		}
	})
}
