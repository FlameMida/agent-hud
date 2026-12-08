package settings

import "testing"

// TestRestorableBackupRejectsUnsupportedShape pins the one backup defect that is NOT a decode error:
// a status line written as an array of tables decodes fine and even carries a third-party command,
// so without the explicit shape check it would be classified as restorable and sent down the
// transplant path instead of being skipped like every other unusable backup.
func TestRestorableBackupRejectsUnsupportedShape(t *testing.T) {
	s := &JSONSettingsStore{}
	cases := []struct {
		host    string
		payload string
		wantErr bool
	}{
		{"kimi", "[[status_line]]\ncommand = \"/usr/local/bin/other-hud\"\n", true},
		{"grok", "[[ui.status_line]]\ntype = \"command\"\ncommand = \"/usr/local/bin/other-hud\"\n", true},
		// The plain table shapes stay restorable.
		{"kimi", "[status_line]\ncommand = \"/usr/local/bin/other-hud\"\n", false},
		{"grok", "[ui.status_line]\ntype = \"command\"\ncommand = \"/usr/local/bin/other-hud\"\n", false},
	}
	for _, tc := range cases {
		h := commandHosts[tc.host]
		cmd, err := s.restorableCommandHostBackupCommand(h, []byte(tc.payload))
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: array-of-tables backup must be rejected, got cmd=%q", tc.host, cmd)
			}
			continue
		}
		if err != nil || cmd != "/usr/local/bin/other-hud" {
			t.Errorf("%s: plain backup must be restorable, got cmd=%q err=%v", tc.host, cmd, err)
		}
	}
}
