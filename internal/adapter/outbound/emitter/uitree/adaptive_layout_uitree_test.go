package uitree_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func assertOnlyProtocolKeys(t *testing.T, raw []byte) {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("invalid UiTree JSON: %v", err)
	}
	allowedTop := map[string]bool{"type": true, "props": true, "children": true}
	allowedPropsByType := map[string]map[string]bool{
		"row":  {"gap": true, "wrap": true, "justify": true},
		"col":  {"gap": true},
		"text": {"color": true, "weight": true},
		"link": {"href": true},
	}
	var walk func(node any)
	walk = func(node any) {
		m, ok := node.(map[string]any)
		if !ok {
			return
		}
		for k := range m {
			if !allowedTop[k] {
				t.Fatalf("non-protocol UiTree key %q in %s", k, string(raw[:min(len(raw), 400)]))
			}
		}
		typ, _ := m["type"].(string)
		if p, ok := m["props"].(map[string]any); ok {
			allowedProps := allowedPropsByType[typ]
			for pk := range p {
				if !allowedProps[pk] {
					t.Fatalf("non-protocol UiTree prop %q on type %q in %s", pk, typ, string(raw[:min(len(raw), 400)]))
				}
			}
		}
		if kids, ok := m["children"].([]any); ok {
			for _, k := range kids {
				walk(k)
			}
		}
	}
	walk(v)
}

func assertNoOrphanSeparatorsInTree(t *testing.T, raw []byte) {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	isSep := func(n any) bool {
		m, ok := n.(map[string]any)
		if !ok || m["type"] != "text" {
			return false
		}
		txt := flattenUiTreeNodeText(m)
		return txt == "·" || txt == "." || txt == "│" || txt == "|"
	}
	var walk func(node any)
	walk = func(node any) {
		m, ok := node.(map[string]any)
		if !ok {
			return
		}
		kids, _ := m["children"].([]any)
		if m["type"] == "row" && len(kids) > 0 {
			if isSep(kids[0]) {
				t.Fatalf("leading orphan separator in row: %s", string(raw[:min(len(raw), 400)]))
			}
			if isSep(kids[len(kids)-1]) {
				t.Fatalf("trailing orphan separator in row: %s", string(raw[:min(len(raw), 400)]))
			}
			for i := 1; i < len(kids); i++ {
				if isSep(kids[i-1]) && isSep(kids[i]) {
					t.Fatalf("consecutive orphan separators in row: %s", string(raw[:min(len(raw), 400)]))
				}
			}
		}
		for _, k := range kids {
			walk(k)
		}
	}
	walk(v)
}

func TestAdaptiveUiTreeCompactGroupsAndVersionGate(t *testing.T) {
	em := uitree.NewEmitter()
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}
	b := layout.NewBuilder(tr)

	t.Run("empty_theme_defaults_to_gap2_zero_separator_nodes", func(t *testing.T) {
		ir := layout.LayoutIR{
			HostVersion: "0.174.0",
			Rows: []layout.RowNode{{
				Left: []layout.SegmentNode{
					{ID: "model", Spans: []layout.Span{{Kind: layout.SpanText, Text: "GPT-5.4", Role: layout.RoleModel}}},
					{ID: "project", Spans: []layout.Span{{Kind: layout.SpanText, Text: "~/repo", Role: layout.RoleProject}}},
				},
			}},
		}
		raw, err := em.Emit(ir, config.ThemeSpec{}, 120)
		if err != nil {
			t.Fatalf("Emit empty theme: %v", err)
		}
		assertOnlyProtocolKeys(t, raw)
		assertNoOrphanSeparatorsInTree(t, raw)
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatal(err)
		}
		props, _ := root["props"].(map[string]any)
		if gap, _ := props["gap"].(float64); gap != 2 {
			t.Fatalf("empty theme default gap = %v, want 2 (json=%s)", props["gap"], string(raw))
		}
		kids, _ := root["children"].([]any)
		if len(kids) != 2 {
			t.Fatalf("expected 2 segment nodes with zero separator nodes, got %d (json=%s)", len(kids), string(raw))
		}
	})

	t.Run("layered_gaps_main_2_intra_0_compact_group_1_dot_and_hidden_segment", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "zh-CN"
		st := hud.CanonicalState{
			HostID:      "codex",
			Session:     &hud.SessionMeta{HostVersion: "0.174.0"},
			Status:      hud.AgentStatus{State: "working"},
			Model:       hud.ModelInfo{DisplayName: "GPT-5.4"},
			Context:     hud.MetricRatio{Used: 420_000, Limit: 1_000_000, HasLimit: true, UsedPct: 42, HasPct: true},
			Workspace:   hud.WorkspaceInfo{HomeDir: "/Users/maverick", ProjectDir: "/Users/maverick/workspace/agent-hud"},
			Git:         &hud.GitInfo{Branch: "main", Dirty: true},
			DurationSec: 840,
			Tokens:      &hud.TokenStats{Total: 142500, Input: 118000, Output: 24500, CacheRatio: &hud.MetricRatio{UsedPct: 88, HasPct: true}},
			Quotas: []hud.QuotaBucket{
				{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 31, HasPct: true}, ResetInSec: 9600},
				{ID: "7d", Ratio: hud.MetricRatio{UsedPct: 48, HasPct: true}, ResetInSec: 4 * 86400},
			},
			Tools:    []hud.ToolChip{{ID: "t1", Name: "bash", Target: "go test", Running: true, DurationMs: 500}},
			Activity: &hud.ActivitySummary{ToolsCompleted: 4},
			Agents:   &hud.AgentCounts{Running: 1, Total: 2},
			Tasks:    &hud.TaskCounts{Done: 2, Total: 3},
			MCP:      &hud.MCPInfo{UsedServers: []string{"codegraph"}, ServerCount: 1},
			Env:      &hud.EnvInfo{SandboxKnown: true, SandboxOn: true, RuleFiles: 2, HookCount: 1},
			Speed:    &hud.SpeedInfo{CurrentTokSec: 84, SessionAvgTokSec: 71, SampleCount: 3},
		}
		ir := b.Build(st, prof, 120)
		raw, err := em.Emit(ir, prof.EffectiveTheme(), 120)
		if err != nil {
			t.Fatalf("Emit codex 0.174.0: %v", err)
		}
		assertOnlyProtocolKeys(t, raw)
		assertNoOrphanSeparatorsInTree(t, raw)
		s := string(raw)

		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatal(err)
		}
		if root["type"] != "col" {
			t.Fatalf("codex 0.174.0 root = %v, want col", root["type"])
		}
		rows, _ := root["children"].([]any)
		if len(rows) != 4 {
			t.Fatalf("expected 4 rows in col, got %d: %s", len(rows), s)
		}

		// Row 0 left has main segments [model, project, git] -> gap==2 with zero separator nodes!
		row0 := rows[0].(map[string]any)
		row0Left := row0["children"].([]any)[0].(map[string]any)
		if g, _ := row0Left["props"].(map[string]any)["gap"].(float64); g != 2 {
			t.Fatalf("row0 left main gap = %v, want 2: %s", g, s)
		}
		if len(row0Left["children"].([]any)) != 3 {
			t.Fatalf("row0 left expected 3 main segment nodes without separators, got %d: %s", len(row0Left["children"].([]any)), s)
		}

		// Row 2 left has compact group [tools, agents, tasks] -> gap==1 with "·" separator nodes!
		row2 := rows[2].(map[string]any)
		if g, _ := row2["props"].(map[string]any)["gap"].(float64); g != 1 {
			t.Fatalf("row2 compact group gap = %v, want 1: %s", g, s)
		}
		if !strings.Contains(flattenUiTreeNodeText(row2), "·") {
			t.Fatalf("row2 compact group missing '·' separator: %s", s)
		}

		// Row 3 left has compact group [mcp, environment] -> gap==1 with "·"; Row 3 right has [sandbox, speed] -> gap==2!
		row3 := rows[3].(map[string]any)
		row3Kids := row3["children"].([]any)
		row3Left := row3Kids[0].(map[string]any)
		row3Right := row3Kids[1].(map[string]any)
		if g, _ := row3Left["props"].(map[string]any)["gap"].(float64); g != 1 {
			t.Fatalf("row3 bottom-left compact group gap = %v, want 1: %s", g, s)
		}
		if g, _ := row3Right["props"].(map[string]any)["gap"].(float64); g != 2 {
			t.Fatalf("row3 bottom-right main gap = %v, want 2: %s", g, s)
		}

		// Legacy <0.174.0 and unknown version must use row(wrap:"wrap", gap:3).
		for _, ver := range []string{"0.173.9", ""} {
			stLegacy := st
			stLegacy.Session = &hud.SessionMeta{HostVersion: ver}
			rawLeg, err := em.Emit(b.Build(stLegacy, prof, 120), prof.EffectiveTheme(), 120)
			if err != nil {
				t.Fatalf("Emit legacy %q: %v", ver, err)
			}
			var legRoot map[string]any
			if err := json.Unmarshal(rawLeg, &legRoot); err != nil {
				t.Fatal(err)
			}
			p, _ := legRoot["props"].(map[string]any)
			if legRoot["type"] != "row" || p["wrap"] != "wrap" || p["gap"].(float64) != 3 {
				t.Fatalf("legacy ver=%q root = %+v, want row(wrap:wrap, gap:3)", ver, legRoot)
			}
		}

		// Pure silent-only layout outputs "null".
		silentProf, _ := config.PresetProfile("full")
		silentProf.Layout.Rows = []config.RowSpec{{Left: []string{"status"}}}
		silentProf.ExplicitWideRows = true
		rawNull, err := em.Emit(b.Build(hud.CanonicalState{HostID: "codex", Status: hud.AgentStatus{State: "ready"}}, silentProf, 120), silentProf.EffectiveTheme(), 120)
		if err != nil || string(rawNull) != "null" {
			t.Fatalf("silent-only layout = %q err=%v, want \"null\"", string(rawNull), err)
		}
	})
}

func TestAdaptiveUiTreeFourHardLimitPathsProtectBottomRow(t *testing.T) {
	em := uitree.NewEmitter()
	theme := config.DefaultTheme()

	makeBottomRow := func() layout.RowNode {
		return layout.RowNode{
			Role: layout.RowRoleBottom,
			Left: []layout.SegmentNode{
				{ID: "mcp", CompactGroup: "bottom_left", Spans: []layout.Span{{Kind: layout.SpanText, Text: "▸ mcp:codegraph", Role: layout.RoleOK}}},
			},
			Right: []layout.SegmentNode{
				{ID: "sandbox", Spans: []layout.Span{{Kind: layout.SpanText, Text: "沙箱 ON", Role: layout.RoleOK}}},
				{ID: "speed", Spans: []layout.Span{
					{Kind: layout.SpanText, Text: "⚡ ", Role: layout.RoleMuted},
					{Kind: layout.SpanText, Text: "92 tok/s", Role: layout.RoleNumber},
					{Kind: layout.SpanText, Text: " · avg 78", Role: layout.RoleMuted},
				}},
			},
			MinGap: 2,
		}
	}
	makeIdentityRow := func() layout.RowNode {
		return layout.RowNode{
			Role: layout.RowRoleIdentity,
			Left: []layout.SegmentNode{
				{ID: "model", Spans: []layout.Span{{Kind: layout.SpanText, Text: "GPT-5.4", Role: layout.RoleModel, Bold: true}}},
			},
		}
	}

	assertBottomProtected := func(t *testing.T, label string, raw []byte) {
		t.Helper()
		assertOnlyProtocolKeys(t, raw)
		assertNoOrphanSeparatorsInTree(t, raw)
		stats, err := uitree.MeasureTree(raw)
		if err != nil {
			t.Fatalf("%s MeasureTree: %v", label, err)
		}
		if stats.JSONBytes > uitree.MaxJSONBytes || stats.NonNullNodes > uitree.MaxNodes ||
			stats.MaxDepth > uitree.MaxDepth || stats.LeafUTF8Bytes > uitree.MaxLeafUTF8Bytes {
			t.Fatalf("%s hard limits exceeded: %+v", label, stats)
		}
		var tree any
		if err := json.Unmarshal(raw, &tree); err != nil {
			t.Fatalf("%s unmarshal: %v", label, err)
		}
		flat := flattenUiTreeNodeText(tree)
		for _, want := range []string{"GPT-5.4", "mcp:codegraph", "沙箱 ON", "92 tok/s", "avg 78"} {
			if !strings.Contains(flat, want) {
				t.Errorf("%s lost protected bottom/identity content %q in flat=%q", label, want, flat)
			}
		}
	}

	// Path 1: Exact 255 / 256 / 257 node boundary with bottom row mcp/sandbox/speed.
	t.Run("path1_255_256_257_node_boundary", func(t *testing.T) {
		// Measure base overhead with 1 activity segment, then calibrate exact node counts.
		buildN := func(actSegs int, extraSingleLeaf bool) layout.LayoutIR {
			acts := make([]layout.SegmentNode, 0, actSegs+1)
			for i := 0; i < actSegs; i++ {
				acts = append(acts, layout.SegmentNode{
					ID:    fmt.Sprintf("custom:a%d", i),
					Spans: []layout.Span{{Kind: layout.SpanText, Text: fmt.Sprintf("a%d", i), Role: layout.RoleMuted}},
				})
			}
			if extraSingleLeaf {
				// Adds 1 extra node by giving the last activity segment 2 differently-colored spans (row(gap:0)+2*text = 5 nodes vs 2 nodes -> +3, or adjust count cleanly).
				acts = append(acts, layout.SegmentNode{
					ID: "custom:odd",
					Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "x", Role: layout.RoleMuted},
						{Kind: layout.SpanText, Text: "y", Role: layout.RoleAccent},
					},
				})
			}
			return layout.LayoutIR{
				HostVersion:  "0.174.0",
				HostWidth:    120,
				ContentWidth: 120,
				Separator:    "  ",
				Rows: []layout.RowNode{
					makeIdentityRow(),
					{Role: layout.RowRoleActivity, Left: acts},
					makeBottomRow(),
				},
			}
		}
		// Find exact actSegs giving 255, 256, and 257 unpruned nodes.
		baseRaw, err := em.Emit(buildN(1, false), theme, 120)
		if err != nil {
			t.Fatal(err)
		}
		baseStats, _ := uitree.MeasureTree(baseRaw)
		// Each additional single-span activity segment adds exactly 2 nodes (text element + string leaf).
		// Adding extraSingleLeaf adds 5 nodes (odd parity!) so we can hit EVERY exact integer!
		var ir255, ir256, ir257 layout.LayoutIR
		found255, found256, found257 := false, false, false
		for _, odd := range []bool{false, true} {
			for n := 1; n <= 140; n++ {
				est := baseStats.NonNullNodes + (n-1)*2
				if odd {
					est += 5
				}
				switch est {
				case 255:
					ir255 = buildN(n, odd)
					found255 = true
				case 256:
					ir256 = buildN(n, odd)
					found256 = true
				case 257:
					ir257 = buildN(n, odd)
					found257 = true
				}
			}
		}
		if !found255 || !found256 || !found257 {
			t.Fatalf("failed to calibrate 255/256/257 node fixtures (base=%d)", baseStats.NonNullNodes)
		}

		raw255, _ := em.Emit(ir255, theme, 120)
		st255, _ := uitree.MeasureTree(raw255)
		if st255.NonNullNodes != 255 {
			t.Fatalf("255-node fixture measured %d, want 255", st255.NonNullNodes)
		}
		assertBottomProtected(t, "nodes=255", raw255)

		raw256, _ := em.Emit(ir256, theme, 120)
		st256, _ := uitree.MeasureTree(raw256)
		if st256.NonNullNodes != 256 {
			t.Fatalf("256-node fixture measured %d, want 256", st256.NonNullNodes)
		}
		assertBottomProtected(t, "nodes=256", raw256)

		raw257, _ := em.Emit(ir257, theme, 120)
		st257, _ := uitree.MeasureTree(raw257)
		if st257.NonNullNodes > uitree.MaxNodes {
			t.Fatalf("257-node fixture exceeded MaxNodes: %d", st257.NonNullNodes)
		}
		assertBottomProtected(t, "nodes=257", raw257)
	})

	// Path 2: <=256 nodes but >16 KiB leaf bytes in preceding activity row.
	t.Run("path2_leaf_bytes_over_16kib_with_few_nodes", func(t *testing.T) {
		ir := layout.LayoutIR{
			HostVersion:  "0.174.0",
			HostWidth:    120,
			ContentWidth: 120,
			Separator:    "  ",
			Rows: []layout.RowNode{
				makeIdentityRow(),
				{
					Role: layout.RowRoleActivity,
					Left: []layout.SegmentNode{
						{ID: "tools", Spans: []layout.Span{{Kind: layout.SpanText, Text: "▸ bash(" + strings.Repeat("x", 9000) + ")", Role: layout.RoleAccent}}},
						{ID: "agents", Spans: []layout.Span{{Kind: layout.SpanText, Text: "agents " + strings.Repeat("y", 9500), Role: layout.RoleMuted}}},
					},
				},
				makeBottomRow(),
			},
		}
		raw, err := em.Emit(ir, theme, 120)
		if err != nil {
			t.Fatalf("Emit path2: %v", err)
		}
		assertBottomProtected(t, "path2_leaf_bytes", raw)
	})

	// Path 3: >MaxJSONBytes (64 KiB) via long https hrefs while nodes<=256 and leafBytes<=16 KiB.
	t.Run("path3_json_bytes_over_64kib_via_activity_links", func(t *testing.T) {
		links := make([]layout.SegmentNode, 0, 20)
		for i := 0; i < 20; i++ {
			href := fmt.Sprintf("https://example.com/tool/%02d/%s", i, strings.Repeat("a", 4000))
			links = append(links, layout.SegmentNode{
				ID:    fmt.Sprintf("custom:l%d", i),
				Spans: []layout.Span{{Kind: layout.SpanLink, Text: fmt.Sprintf("L%d", i), URL: href, Role: layout.RoleAccent}},
			})
		}
		ir := layout.LayoutIR{
			HostVersion:  "0.174.0",
			HostWidth:    120,
			ContentWidth: 120,
			Separator:    "  ",
			Rows: []layout.RowNode{
				makeIdentityRow(),
				{Role: layout.RowRoleActivity, Left: links},
				makeBottomRow(),
			},
		}
		raw, err := em.Emit(ir, theme, 120)
		if err != nil {
			t.Fatalf("Emit path3: %v", err)
		}
		assertBottomProtected(t, "path3_json_bytes", raw)
	})

	// Path 4: Preceding low-priority nodes exceed limit while target bottom row EXACTLY fills effWidth.
	t.Run("path4_preceding_overflow_with_bottom_row_exact_effwidth", func(t *testing.T) {
		bottomRow := makeBottomRow()
		// Measure exact logical width of bottom row alone:
		// Left("▸ mcp:codegraph"=15) + MinGap(2) + Right("沙箱 ON"=7 + gap 2 + "⚡ 92 tok/s · avg 78"=20 -> 29) = 46 cols.
		probeRaw, err := em.Emit(layout.LayoutIR{
			HostVersion: "0.174.0",
			Separator:   "  ",
			Rows:        []layout.RowNode{bottomRow},
		}, theme, 120)
		if err != nil {
			t.Fatal(err)
		}
		var probeTree any
		_ = json.Unmarshal(probeRaw, &probeTree)
		exactW := logicalUiTreeRowWidth(probeTree)
		if exactW <= 0 {
			t.Fatalf("unexpected bottom row width: %d", exactW)
		}

		// Subcase 4a: >256 nodes in activity row.
		acts := make([]layout.SegmentNode, 140)
		for i := range acts {
			acts[i] = layout.SegmentNode{
				ID:    fmt.Sprintf("custom:a%d", i),
				Spans: []layout.Span{{Kind: layout.SpanText, Text: fmt.Sprintf("t%d", i), Role: layout.RoleMuted}},
			}
		}
		ir4a := layout.LayoutIR{
			HostVersion:  "0.174.0",
			HostWidth:    exactW,
			ContentWidth: exactW,
			Separator:    "  ",
			Rows: []layout.RowNode{
				makeIdentityRow(),
				{Role: layout.RowRoleActivity, Left: acts},
				bottomRow,
			},
		}
		raw4a, err := em.Emit(ir4a, theme, exactW)
		if err != nil {
			t.Fatalf("Emit path4a: %v", err)
		}
		assertBottomProtected(t, "path4a_nodes_exact_effwidth", raw4a)
		var tree4a map[string]any
		if err := json.Unmarshal(raw4a, &tree4a); err != nil {
			t.Fatalf("path4a invalid tree: %v", err)
		}
		for i, ch := range tree4a["children"].([]any) {
			txt := flattenUiTreeNodeText(ch)
			if strings.Contains(txt, "92 tok/s") {
				if w := logicalUiTreeRowWidth(ch); w > exactW {
					t.Errorf("path4a bottom row %d width %d > exactW %d", i, w, exactW)
				}
			}
		}

		// Subcase 4b: >MaxJSONBytes in activity row while bottom row fills exactW.
		links := make([]layout.SegmentNode, 20)
		for i := range links {
			links[i] = layout.SegmentNode{
				ID: fmt.Sprintf("custom:k%d", i),
				Spans: []layout.Span{{
					Kind: layout.SpanLink,
					Text: fmt.Sprintf("K%d", i),
					URL:  fmt.Sprintf("https://example.com/k/%02d/%s", i, strings.Repeat("b", 4000)),
					Role: layout.RoleAccent,
				}},
			}
		}
		ir4b := layout.LayoutIR{
			HostVersion:  "0.174.0",
			HostWidth:    exactW,
			ContentWidth: exactW,
			Separator:    "  ",
			Rows: []layout.RowNode{
				makeIdentityRow(),
				{Role: layout.RowRoleActivity, Left: links},
				bottomRow,
			},
		}
		raw4b, err := em.Emit(ir4b, theme, exactW)
		if err != nil {
			t.Fatalf("Emit path4b: %v", err)
		}
		assertBottomProtected(t, "path4b_json_exact_effwidth", raw4b)
	})
}
