package hostjson

import (
	"strconv"
	"testing"
)

// TestWidthFromEnv pins the shared status-line width contract used by every command host.
func TestWidthFromEnv(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		pad  int
		want int
	}{
		{"nil env", nil, 0, 120},
		{"nil env with padding", nil, 6, 108},
		{"COLUMNS", map[string]string{"COLUMNS": "88"}, 0, 88},
		{"COLUMNS minus padding", map[string]string{"COLUMNS": "88"}, 4, 80},
		{"COLUMNS padded whitespace", map[string]string{"COLUMNS": " 88 "}, 0, 88},
		{"COLUMNS clamps up to min", map[string]string{"COLUMNS": "24"}, 10, 20},
		{"default with huge padding clamps up to min", nil, 100, 20},
		{"COLUMNS capped at max", map[string]string{"COLUMNS": "1000000"}, 0, 1000},
		{"COLUMNS capped with padding", map[string]string{"COLUMNS": "5000"}, 500, 1000},
		{"COLUMNS just above max", map[string]string{"COLUMNS": "1001"}, 0, 1000},
		{"COLUMNS exactly max", map[string]string{"COLUMNS": "1000"}, 0, 1000},
		{"COLUMNS zero ignored", map[string]string{"COLUMNS": "0"}, 0, 120},
		{"COLUMNS negative ignored", map[string]string{"COLUMNS": "-5"}, 0, 120},
		{"COLUMNS garbage ignored", map[string]string{"COLUMNS": "abc"}, 0, 120},
		{"COLUMNS blank ignored", map[string]string{"COLUMNS": "   "}, 0, 120},
		{"COLUMNS float ignored", map[string]string{"COLUMNS": "80.5"}, 0, 120},
		{"COLUMNS overflows int ignored", map[string]string{"COLUMNS": "99999999999999999999"}, 0, 120},
		{"unrelated env ignored", map[string]string{"LINES": "50"}, 0, 120},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WidthFromEnv(tc.env, tc.pad); got != tc.want {
				t.Fatalf("WidthFromEnv(%v, %d) = %d, want %d", tc.env, tc.pad, got, tc.want)
			}
		})
	}
}

// TestWidthFromEnvAlwaysWithinBounds is a brute-force sweep: no environment or padding may produce
// a budget outside [MinColumns, MaxColumns], since the emitter pads to the full budget.
func TestWidthFromEnvAlwaysWithinBounds(t *testing.T) {
	pads := []int{-10, -1, 0, 1, 3, 50, 499, 500, 501, 100000}
	cols := []string{"", " ", "x", "-1", "0", "1", "19", "20", "21", "119", "120", "999", "1000", "1001", "65536", strconv.Itoa(1 << 30)}
	for _, c := range cols {
		for _, pad := range pads {
			for _, env := range []map[string]string{{"COLUMNS": c}} {
				got := WidthFromEnv(env, pad)
				if got < MinColumns || got > MaxColumns {
					t.Fatalf("WidthFromEnv(COLUMNS=%q, pad=%d) = %d, outside [%d,%d]", c, pad, got, MinColumns, MaxColumns)
				}
			}
		}
	}
	if MinColumns != 20 || MaxColumns != 1000 || DefaultWidth != 120 {
		t.Fatalf("width constants drifted: min=%d max=%d default=%d", MinColumns, MaxColumns, DefaultWidth)
	}
}

func TestClampWidth(t *testing.T) {
	for in, want := range map[int]int{-5: MinColumns, 0: MinColumns, 19: MinColumns, 20: 20, 120: 120, 1000: MaxColumns, 1001: MaxColumns, 1 << 30: MaxColumns} {
		if got := ClampWidth(in); got != want {
			t.Errorf("ClampWidth(%d) = %d, want %d", in, got, want)
		}
	}
}
