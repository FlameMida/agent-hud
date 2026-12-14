package layout_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestTruncateVisibleOneColumnDeterministicAndSanitizeSeparator(t *testing.T) {
	t.Run("TruncateVisible deterministic 1-col rules never return empty string", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			max  int
			ell  string
			want string
		}{
			{"single-width exact", "A", 1, "…", "A"},
			{"ascii multi-char at 1 col", "Alpha", 1, "…", "A"},
			{"double-width CJK at 1 col unicode", "中", 1, "…", "…"},
			{"double-width CJK at 1 col ascii", "中", 1, ".", "."},
			{"double-width ZWJ emoji at 1 col", "👨‍👩‍👧‍👦", 1, "…", "…"},
			{"double-width ZWJ emoji at 1 col ascii", "👨‍👩‍👧‍👦", 1, ".", "."},
			{"ascii multi-char at 2 col", "Alpha", 2, "…", "A…"},
			{"double-width CJK at 2 col exact", "中", 2, "…", "中"},
		}
		for _, tc := range cases {
			got := layout.TruncateVisible(tc.in, tc.max, tc.ell)
			if got != tc.want {
				t.Errorf("%s: TruncateVisible(%q, %d, %q) = %q, want %q", tc.name, tc.in, tc.max, tc.ell, got, tc.want)
			}
			if got == "" {
				t.Errorf("%s: TruncateVisible returned empty string", tc.name)
			}
			if w := layout.MeasureVisibleWidth(got); w > tc.max {
				t.Errorf("%s: width %d > %d (%q)", tc.name, w, tc.max, got)
			}
		}
	})

	t.Run("SanitizeSeparator strips leading VS16/ZWJ/combining/skin-tone modifiers", func(t *testing.T) {
		sep := layout.SanitizeSeparator("\uFE0F|")
		if sep != "|" {
			t.Fatalf("SanitizeSeparator(\\uFE0F|) = %q, want |", sep)
		}
		if w := layout.MeasureVisibleWidth("⚠" + sep + "1s"); w != 4 {
			t.Fatalf("MeasureVisibleWidth(⚠ + sep + 1s) = %d, want 4", w)
		}
		if got := layout.SanitizeSeparator("\u200D\u0301\U0001F3FB · "); got != " · " {
			t.Fatalf("SanitizeSeparator with leading ZWJ/Mn/skin-tone = %q, want \" · \"", got)
		}
		if got := layout.SanitizeSeparator("\t"); got != "" {
			t.Fatalf("SanitizeSeparator(\\t) = %q, want empty", got)
		}
	})

	t.Run("FormatNoticeLine clips to maxCols and drops pure ANSI whitespace", func(t *testing.T) {
		got8 := layout.FormatNoticeLine("Config error: invalid workspace file recovered", false, 8)
		if got8 == "" || layout.MeasureVisibleWidth(got8) > 8 {
			t.Fatalf("FormatNoticeLine(8) = %q (w=%d), want non-empty <= 8", got8, layout.MeasureVisibleWidth(got8))
		}
		got1 := layout.FormatNoticeLine("Config error", false, 1)
		if got1 == "" || layout.MeasureVisibleWidth(got1) > 1 {
			t.Fatalf("FormatNoticeLine(1) = %q (w=%d), want non-empty <= 1", got1, layout.MeasureVisibleWidth(got1))
		}
		gotASCII := layout.FormatNoticeLine("Config error", true, 8)
		if gotASCII == "" || gotASCII[0] != '!' || layout.MeasureVisibleWidth(gotASCII) > 8 {
			t.Fatalf("FormatNoticeLine(ascii, 8) = %q (w=%d)", gotASCII, layout.MeasureVisibleWidth(gotASCII))
		}
		if blank := layout.FormatNoticeLine("\x1b[31m   \t\n\x1b[0m", false, 20); blank != "" {
			t.Fatalf("FormatNoticeLine(ANSI whitespace) = %q, want empty", blank)
		}
	})
}
