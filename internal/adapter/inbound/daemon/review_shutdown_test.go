package daemon

import "testing"

func TestReviewVerifyDaemonArgsRejectsFlagValueSpoofing(t *testing.T) {
	// If a global flag takes a value "daemon" before the real subcommand "mcp",
	// verifyDaemonExecutableAndArgs MUST reject it because CLI strictly expects argv[1] == "daemon".
	err := verifyDaemonExecutableAndArgs("/usr/local/bin/agent-hud", []string{
		"/usr/local/bin/agent-hud",
		"--config",
		"daemon",
		"mcp",
	}, "/tmp/test.sock")
	if err == nil {
		t.Fatalf("verifyDaemonExecutableAndArgs accepted spoofed flag value 'daemon' ahead of 'mcp'")
	}

	// Valid daemon argv[1] == "daemon" MUST still succeed.
	if okErr := verifyDaemonExecutableAndArgs("/usr/local/bin/agent-hud", []string{
		"/usr/local/bin/agent-hud",
		"daemon",
		"--socket",
		"/tmp/test.sock",
	}, "/tmp/test.sock"); okErr != nil {
		t.Fatalf("valid daemon argv rejected unexpectedly: %v", okErr)
	}
}
