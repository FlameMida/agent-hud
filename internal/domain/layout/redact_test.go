package layout_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestRedactSensitiveMasksSecretsEmailsAndCapsLength(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		forbid    []string
		mustKeep  []string
		maxWidth  int
	}{
		{
			name:     "bearer secret token",
			in:       "curl -H 'Authorization: Bearer sk-secret123456' https://api.example.com",
			forbid:   []string{"sk-secret123456", "sk-secret"},
			mustKeep: []string{"curl"},
			maxWidth: 48,
		},
		{
			name:     "email address",
			in:       "git config user.email dev@example.com",
			forbid:   []string{"dev@example.com"},
			mustKeep: []string{"git config"},
			maxWidth: 48,
		},
		{
			name:     "github pat",
			in:       "export TOKEN=ghp_abcdef1234567890",
			forbid:   []string{"ghp_abcdef1234567890", "abcdef1234567890"},
			mustKeep: []string{"export"},
			maxWidth: 48,
		},
		{
			name:     "url query api key",
			in:       "https://api.host/v1?api_key=xyz98765&ok=1",
			forbid:   []string{"xyz98765"},
			mustKeep: []string{"https://api.host/v1?api_key=", "ok=1"},
			maxWidth: 48,
		},
		{
			name:     "control chars stripped and 48 col cap",
			in:       "\x1b[31mhello\x1b[0m\n" + strings.Repeat("abcdefghij", 8),
			forbid:   []string{"\x1b", "\n"},
			mustKeep: []string{"hello"},
			maxWidth: 48,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := layout.RedactSensitive(tc.in)
			for _, bad := range tc.forbid {
				if strings.Contains(got, bad) {
					t.Errorf("RedactSensitive(%q) leaked %q in %q", tc.in, bad, got)
				}
			}
			for _, keep := range tc.mustKeep {
				if !strings.Contains(got, keep) {
					t.Errorf("RedactSensitive(%q) = %q, expected to retain %q", tc.in, got, keep)
				}
			}
			if w := layout.MeasureVisibleWidth(got); w > tc.maxWidth {
				t.Errorf("RedactSensitive(%q) width = %d > %d: %q", tc.in, w, tc.maxWidth, got)
			}
		})
	}
}

func TestRedactSensitiveMasksAgyScopeToken(t *testing.T) {
	in := "scope agy-0123456789ab failed sync"
	got := layout.RedactSensitive(in)
	if strings.Contains(got, "0123456789ab") {
		t.Fatalf("RedactSensitive(%q) leaked agy 12-hex token in %q", in, got)
	}
	if !strings.Contains(got, "agy-***") {
		t.Fatalf("RedactSensitive(%q) = %q, expected agy-***", in, got)
	}
}
