package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestCLIDaemonRejectsNonPositiveIdleTimeout(t *testing.T) {
	tmp := t.TempDir()
	sock := filepath.Join(tmp, "keep.sock")
	if err := os.WriteFile(sock, []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
	}

	for _, val := range []string{"0", "-5s"} {
		var out, errBuf bytes.Buffer
		code := cli.NewDefaultRunner(env).Run(
			context.Background(),
			[]string{"daemon", "--socket", sock, "--idle-timeout", val},
			nil,
			&out,
			&errBuf,
			env,
		)
		if code != 2 {
			t.Fatalf("daemon --idle-timeout %s exit code = %d, want 2 (stderr=%q)", val, code, errBuf.String())
		}
		if _, err := os.Stat(sock); err != nil {
			t.Fatalf("rejected daemon invocation removed socket placeholder: %v", err)
		}
	}
}
