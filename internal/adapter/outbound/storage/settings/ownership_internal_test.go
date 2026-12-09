package settings

import "testing"

// TestIsAgentHUDCommandRunsTheProgram: the ownership decision is about the program, not the
// letters. agent-hud's line is recognized in every spelling wire writes (see formatRenderCommand)
// and in the ones a user may write by hand, and a third party's command that contains the letters
// as part of a longer name is not taken for it.
func TestIsAgentHUDCommandRunsTheProgram(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		want bool
	}{
		// What wire writes.
		{"agent-hud render --host claude", true},
		{"agent-hud.EXE render --host claude", true},
		{"/data/agent-hud/bin/agent-hud render --host kimi", true},
		{"'/opt/my hud/agent-hud' render --host grok", true},
		{`"C:\Users\Naomi Skinner\.local\share\agent-hud\bin\agent-hud.exe" render --host claude`, true},
		{`C:\tools\agent-hud.exe render --host claude`, true},
		// The codex MCP server holds the bare program, followed by its argument elsewhere.
		{"agent-hud", true},
		{"/data/agent-hud/bin/agent-hud", true},
		{`"C:\tools\agent-hud.exe"`, true},
		// Written by hand.
		{"  agent-hud render --host claude  ", true},
		{"$HOME/bin/agent-hud render --host claude", true},
		{"/opt/agent-hud/bin/agent-hud render --host copilot", true},
		{"Agent-Hud render --host claude", true},
		{"npx agent-hud render --host claude", true},
		{"npx agent-hud@1.2.3 render --host claude", true},
		{"sudo -u neo /usr/local/bin/agent-hud render --host claude", true},
		{"FOO=bar agent-hud render --host claude", true},
		{"sh -c 'agent-hud render --host claude'", true},
		{"(agent-hud render --host claude 2>/dev/null)", true},
		{"agent-hud; echo", true},
		// Somebody else's: the letters inside a longer name.
		{"/opt/agent-hud-plugins/starship-statusline", false},
		{"node ~/.agent-hud-tools/agent-hud-statusline.js", false},
		{"python /opt/agent-hud/scripts/statusline.py", false},
		{"/opt/agent-hud/bin/starship-statusline", false},
		{"agent-hudify render --host claude", false},
		{"my-agent-hud render --host claude", false},
		{"xagent-hud render --host claude", false},
		{"agent-hud.exe.old render --host claude", false},
		{"agent-hud.json", false},
		{"starship --config ~/.agent-hudrc", false},
		{"bpython -m agent-hud_tools", false},
		{"AGENT_HUD render --host claude", false},
		{"/old/other-hud render --host claude", false},
		{"other-hud", false},
		{"agent", false},
		{"", false},
	} {
		if got := isAgentHUDCommand(tc.cmd); got != tc.want {
			t.Errorf("isAgentHUDCommand(%q) = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}
