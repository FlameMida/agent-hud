package cli_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
)

func TestCLIWireSkillWriteFailureKeepsPrimaryWireAndWarnsStderr(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":              tmp,
		"XDG_DATA_HOME":     filepath.Join(tmp, "data"),
		"CLAUDE_CONFIG_DIR": filepath.Join(tmp, "claude"),
	}
	bin := "/usr/local/bin/agent-hud"

	// Cross-platform primary case via WithWriteAtomicHook.
	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"),
		settings.WithWriteAtomicHook(func(target string, _ []byte) error {
			if strings.HasSuffix(filepath.ToSlash(target), "skills/agent-hud/SKILL.md") {
				return errors.New("permission denied writing skill token=sk-secret99999")
			}
			return nil
		}),
	)
	runner := cli.NewRunner(cli.Deps{
		Wire: app.NewWireService(store, bin),
	})

	var out, errBuf bytes.Buffer
	code := runner.Run(ctx, []string{"wire", "--host", "claude"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("wire --host claude exit=%d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	if errBuf.Len() == 0 {
		t.Fatalf("expected non-fatal stderr warning on skill write failure")
	}
	if strings.Contains(errBuf.String(), "sk-secret99999") {
		t.Fatalf("stderr warning leaked secret: %q", errBuf.String())
	}
	st, err := store.Inspect("claude")
	if err != nil || !st.Wired || !st.HooksWired {
		t.Fatalf("primary wire and hooks must be preserved: %+v err=%v", st, err)
	}
	ws, err := store.InspectWireState("claude")
	if err != nil || ws.SkillManaged || ws.SkillLastStatus != "error" {
		t.Fatalf("wire-state mismatch: %+v err=%v", ws, err)
	}

	// POSIX read-only skills directory subtest.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		t.Run("posix_readonly_skills_dir", func(t *testing.T) {
			pTmp := t.TempDir()
			pEnv := map[string]string{
				"HOME":              pTmp,
				"XDG_DATA_HOME":     filepath.Join(pTmp, "data"),
				"XDG_CONFIG_HOME":   filepath.Join(pTmp, "cfg"),
				"XDG_CACHE_HOME":    filepath.Join(pTmp, "cache"),
				"CLAUDE_CONFIG_DIR": filepath.Join(pTmp, "claude"),
			}
			if err := os.MkdirAll(pEnv["CLAUDE_CONFIG_DIR"], 0o700); err != nil {
				t.Fatal(err)
			}
			skillsRoot := filepath.Join(pEnv["CLAUDE_CONFIG_DIR"], "skills")
			if err := os.Mkdir(skillsRoot, 0o500); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chmod(skillsRoot, 0o700) }()

			var pOut, pErr bytes.Buffer
			pCode := cli.Run(ctx, []string{"wire", "--host", "claude"}, nil, &pOut, &pErr, pEnv)
			if pCode != 0 {
				t.Fatalf("posix readonly wire exit=%d, want 0 (stdout=%s stderr=%s)", pCode, pOut.String(), pErr.String())
			}
			if pErr.Len() == 0 {
				t.Fatalf("expected stderr warning on readonly skills dir")
			}
		})
	}
}
