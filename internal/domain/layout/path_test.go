package layout_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func intP(v int) *int { return &v }

func TestFormatSmartPathFourStylesCrossPlatformGuardsAndPrivacy(t *testing.T) {
	home := "/Users/maverick"

	t.Run("case 1: four styles and full L0..L3 progression on 49-col CJK/hidden path", func(t *testing.T) {
		raw := "/Users/maverick/workspace/项目中心/.worktrees/MDM"
		if layout.MeasureVisibleWidth(raw) <= 48 {
			t.Fatalf("precondition failed: raw width=%d should be > 48", layout.MeasureVisibleWidth(raw))
		}

		// RedactPathSensitive must NOT truncate >48 cols or mark non-sensitive.
		red, sens := layout.RedactPathSensitive(raw)
		if sens || red != raw {
			t.Fatalf("RedactPathSensitive(%q) = (%q, %v), want (%q, false)", raw, red, sens, raw)
		}

		// fish(24) -> "~/w/项/.w/MDM" (13 cols)
		got, s := layout.FormatSmartPath(raw, home, config.PathSpec{Style: "fish", MaxLength: intP(24)}, 24, false)
		if s || got != "~/w/项/.w/MDM" || layout.MeasureVisibleWidth(got) != 13 {
			t.Errorf("fish(24) = (%q, %v, w=%d), want (~/w/项/.w/MDM, false, 13)", got, s, layout.MeasureVisibleWidth(got))
		}

		// tail(2, 24) -> ".worktrees/MDM" (14 cols)
		got, s = layout.FormatSmartPath(raw, home, config.PathSpec{Style: "tail", Depth: intP(2), MaxLength: intP(24)}, 24, false)
		if s || got != ".worktrees/MDM" || layout.MeasureVisibleWidth(got) != 14 {
			t.Errorf("tail(2,24) = (%q, %v, w=%d), want (.worktrees/MDM, false, 14)", got, s, layout.MeasureVisibleWidth(got))
		}

		// basename -> "MDM" (3 cols)
		got, s = layout.FormatSmartPath(raw, home, config.PathSpec{Style: "basename", MaxLength: intP(24)}, 24, false)
		if s || got != "MDM" || layout.MeasureVisibleWidth(got) != 3 {
			t.Errorf("basename = (%q, %v), want (MDM, false)", got, s)
		}

		// full(40) at budgets 40 -> L0 (35), 16 -> L1 (13), 10 -> L2 (~/…/MDM), 6 -> L3 (…/MDM)
		fullSpec := config.PathSpec{Style: "full", MaxLength: intP(40)}
		got40, s40 := layout.FormatSmartPath(raw, home, fullSpec, 40, false)
		if s40 || got40 != "~/workspace/项目中心/.worktrees/MDM" || layout.MeasureVisibleWidth(got40) != 35 {
			t.Errorf("full(40) = (%q, %v, w=%d), want L0 35 cols", got40, s40, layout.MeasureVisibleWidth(got40))
		}
		got16, s16 := layout.FormatSmartPath(raw, home, fullSpec, 16, false)
		if s16 || got16 != "~/w/项/.w/MDM" || layout.MeasureVisibleWidth(got16) != 13 {
			t.Errorf("full(16) = (%q, %v, w=%d), want ~/w/项/.w/MDM", got16, s16, layout.MeasureVisibleWidth(got16))
		}
		got10, s10 := layout.FormatSmartPath(raw, home, fullSpec, 10, false)
		if s10 || got10 != "~/…/MDM" {
			t.Errorf("full(10) = (%q, %v), want ~/…/MDM", got10, s10)
		}
		got6, s6 := layout.FormatSmartPath(raw, home, fullSpec, 6, false)
		if s6 || got6 != "…/MDM" {
			t.Errorf("full(6) = (%q, %v), want …/MDM", got6, s6)
		}
		// ASCII fallback uses '.' instead of '…'.
		got10ASCII, _ := layout.FormatSmartPath(raw, home, fullSpec, 10, true)
		if got10ASCII != "~/./MDM" {
			t.Errorf("full(10, ascii) = %q, want ~/./MDM", got10ASCII)
		}
	})

	t.Run("case 2: boundary prefix and root HomeDir never mis-replace tilde", func(t *testing.T) {
		raw := "/Users/maverick2/repo/MDM"
		got, s := layout.FormatSmartPath(raw, home, config.PathSpec{Style: "full", MaxLength: intP(40)}, 40, false)
		if s || strings.HasPrefix(got, "~") || got != raw {
			t.Errorf("maverick2 mis-replaced tilde: got (%q, %v)", got, s)
		}

		rootGuards := []struct {
			raw  string
			home string
		}{
			{"/Users/maverick/repo", ""},
			{"/Users/maverick/repo", "/"},
			{`D:\work\apps\MDM`, `D:\`},
			{`D:\work\apps\MDM`, `D:`},
			{`\\server\share\apps\MDM`, `\\server\share`},
			{`\\server\share\apps\MDM`, `\\server\share\`},
		}
		for _, tc := range rootGuards {
			got, _ := layout.FormatSmartPath(tc.raw, tc.home, config.PathSpec{Style: "full", MaxLength: intP(60)}, 60, false)
			if strings.HasPrefix(got, "~") {
				t.Errorf("root HomeDir %q mis-replaced tilde on %q -> %q", tc.home, tc.raw, got)
			}
		}
	})

	t.Run("case 3: 58-col long leaf truncates cleanly at maxLength=16 with sensitive=false", func(t *testing.T) {
		raw := "/Users/maverick/workspace/very-long-service-directory-name"
		got, s := layout.FormatSmartPath(raw, home, config.PathSpec{Style: "fish", MaxLength: intP(16)}, 16, false)
		if s || got != "very-long-servi…" || layout.MeasureVisibleWidth(got) != 16 {
			t.Fatalf("long leaf(16) = (%q, %v, w=%d), want (very-long-servi…, false, 16)", got, s, layout.MeasureVisibleWidth(got))
		}
	})

	t.Run("case 4: Windows drive, UNC, and drive-relative anchors", func(t *testing.T) {
		gotWin, sWin := layout.FormatSmartPath(`D:\work\apps\MDM`, `D:\work`, config.PathSpec{Style: "full", MaxLength: intP(40)}, 40, false)
		if sWin || gotWin != "~/apps/MDM" {
			t.Errorf("Windows HomeDir match = (%q, %v), want (~/apps/MDM, false)", gotWin, sWin)
		}
		gotWinNoHome, _ := layout.FormatSmartPath(`D:\work\apps\MDM`, "", config.PathSpec{Style: "fish", MaxLength: intP(40)}, 40, false)
		if gotWinNoHome != "D:/w/a/MDM" {
			t.Errorf("Windows fish = %q, want D:/w/a/MDM", gotWinNoHome)
		}
		gotUNC, sUNC := layout.FormatSmartPath(`\\server\share\apps\MDM`, "", config.PathSpec{Style: "fish", MaxLength: intP(40)}, 40, false)
		if sUNC || gotUNC != "//server/share/a/MDM" {
			t.Errorf("UNC fish = (%q, %v), want (//server/share/a/MDM, false)", gotUNC, sUNC)
		}
		gotUNCL2, _ := layout.FormatSmartPath(`\\server\share\apps\sub\MDM`, "", config.PathSpec{Style: "full", MaxLength: intP(20)}, 20, false)
		if gotUNCL2 != "//server/share/…/MDM" {
			t.Errorf("UNC L2 = %q, want //server/share/…/MDM", gotUNCL2)
		}
		gotDriveRel, sRel := layout.FormatSmartPath(`D:rel\repo`, `D:\rel`, config.PathSpec{Style: "full", MaxLength: intP(40)}, 40, false)
		if sRel || strings.HasPrefix(gotDriveRel, "~") || gotDriveRel != "D:rel/repo" {
			t.Errorf("drive-relative = (%q, %v), want (D:rel/repo, false)", gotDriveRel, sRel)
		}
	})

	t.Run("case 5: double spaces and URL specials preserved verbatim with sensitive=false", func(t *testing.T) {
		raw := "/tmp/a  b/#x?y/100%done"
		got, s := layout.FormatSmartPath(raw, home, config.PathSpec{Style: "full", MaxLength: intP(40)}, 40, false)
		if s || got != raw {
			t.Fatalf("double-space path = (%q, %v), want (%q, false)", got, s, raw)
		}
	})

	t.Run("case 6: email in path marks sensitive=true and masks email", func(t *testing.T) {
		raw := "/tmp/dev@example.com/repo"
		got, s := layout.FormatSmartPath(raw, home, config.PathSpec{Style: "full", MaxLength: intP(40)}, 40, false)
		if !s || strings.Contains(got, "dev@example.com") || got != "/tmp/***/repo" {
			t.Fatalf("email path = (%q, %v), want (/tmp/***/repo, true)", got, s)
		}
	})

	t.Run("case 7: email HomeDir checks original ownership BEFORE redaction", func(t *testing.T) {
		emailHome := "/Users/a@example.com"
		ownPath := "/Users/a@example.com/repo"
		otherPath := "/Users/b@example.com/repo"

		for _, style := range []string{"full", "fish"} {
			spec := config.PathSpec{Style: style, MaxLength: intP(24)}
			gotOwn, sensOwn := layout.FormatSmartPath(ownPath, emailHome, spec, 24, false)
			if !sensOwn || gotOwn != "~/repo" {
				t.Errorf("style=%s ownPath = (%q, %v), want (~/repo, true)", style, gotOwn, sensOwn)
			}
			gotOther, sensOther := layout.FormatSmartPath(otherPath, emailHome, spec, 24, false)
			wantOther := "/Users/***/repo"
			if style == "fish" {
				wantOther = "/U/***/repo"
			}
			if !sensOther || gotOther != wantOther || strings.HasPrefix(gotOther, "~") {
				t.Errorf("style=%s otherPath = (%q, %v), want (%q, true)", style, gotOther, sensOther, wantOther)
			}
		}
	})
}

func TestFormatSmartPathTailEqualAndLessThanDepthL1Abbreviation(t *testing.T) {
	home := "/Users/maverick"

	// 1. len(segs) == depth (2 == 2): L0 "workspace/MDM" (13 > 10) -> L1 "w/MDM" (5 <= 10), NO spurious ~/ anchor.
	gotEq, sensEq := layout.FormatSmartPath(
		"/Users/maverick/workspace/MDM",
		home,
		config.PathSpec{Style: "tail", Depth: intP(2), MaxLength: intP(10)},
		10,
		false,
	)
	if sensEq || gotEq != "w/MDM" {
		t.Errorf("tail len==depth L1: got (%q, %v), want (w/MDM, false)", gotEq, sensEq)
	}

	// 2. len(segs) < depth (3 < 4): L0 "~/workspace/apps/MDM" (20 > 14) -> L1 stops at first <= 14: "~/w/apps/MDM" (12 <= 14).
	gotLess, sensLess := layout.FormatSmartPath(
		"/Users/maverick/workspace/apps/MDM",
		home,
		config.PathSpec{Style: "tail", Depth: intP(4), MaxLength: intP(14)},
		14,
		false,
	)
	if sensLess || gotLess != "~/w/apps/MDM" {
		t.Errorf("tail len<depth L1: got (%q, %v), want (~/w/apps/MDM, false)", gotLess, sensLess)
	}

	// 3. len(segs) == depth still over limit after L1 -> L3/L4 without re-introducing ~/ anchor.
	gotEqL3, _ := layout.FormatSmartPath(
		"/Users/maverick/workspace/very-long-leaf",
		home,
		config.PathSpec{Style: "tail", Depth: intP(2), MaxLength: intP(16)},
		16,
		false,
	)
	if gotEqL3 != "w/very-long-leaf" {
		t.Errorf("tail len==depth L1 exact fit: got %q, want w/very-long-leaf", gotEqL3)
	}
	gotEqL4, _ := layout.FormatSmartPath(
		"/Users/maverick/workspace/very-long-leaf",
		home,
		config.PathSpec{Style: "tail", Depth: intP(2), MaxLength: intP(15)},
		15,
		false,
	)
	if gotEqL4 != "very-long-leaf" {
		t.Errorf("tail len==depth L4 without anchor: got %q, want very-long-leaf", gotEqL4)
	}
}
