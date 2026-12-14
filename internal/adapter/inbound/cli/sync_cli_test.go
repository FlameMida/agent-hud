package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubSyncUseCase struct {
	report port.SyncReport
	code   int
	err    error
}

func (s *stubSyncUseCase) Sync(context.Context, port.SyncRequest) (port.SyncReport, int, error) {
	return s.report, s.code, s.err
}

func TestSyncCLIDecisionTableExitCodesAndRedactedJSON(t *testing.T) {
	baseEnv := map[string]string{
		"XDG_CONFIG_HOME": t.TempDir(),
		"XDG_CACHE_HOME":  t.TempDir(),
		"XDG_DATA_HOME":   t.TempDir(),
		"PATH":            t.TempDir(), // empty PATH -> agy not installed
	}

	t.Run("invalid arg combinations exit 2 with structured JSON error across cli.Run and Runner.Run", func(t *testing.T) {
		badArgSets := [][]string{
			{"sync", "--target", "pricing", "--scope", "agy-1234567890ab", "--json"},
			{"sync", "--background", "--force", "--json"},
		}
		for _, args := range badArgSets {
			// Entry 1: cli.Run
			var out1, err1 bytes.Buffer
			code1 := cli.Run(context.Background(), args, strings.NewReader(""), &out1, &err1, baseEnv)
			if code1 != 2 {
				t.Fatalf("cli.Run(%v) exit=%d, want 2 (out=%q err=%q)", args, code1, out1.String(), err1.String())
			}
			var errDoc map[string]any
			if err := json.Unmarshal(out1.Bytes(), &errDoc); err != nil {
				t.Fatalf("cli.Run(%v) invalid JSON %q: %v", args, out1.String(), err)
			}
			if errDoc["ok"] != false || errDoc["errorCode"] != "invalid_args" {
				t.Fatalf("unexpected error JSON: %+v", errDoc)
			}
			if strings.Contains(out1.String(), "1234567890ab") {
				t.Fatalf("error JSON leaked raw agy 12-hex token: %q", out1.String())
			}

			// Entry 2: Runner.Run
			var out2, err2 bytes.Buffer
			runner := cli.NewDefaultRunner(baseEnv)
			code2 := runner.Run(context.Background(), args, strings.NewReader(""), &out2, &err2, baseEnv)
			if code2 != 2 {
				t.Fatalf("Runner.Run(%v) exit=%d, want 2", args, code2)
			}
		}
	})

	t.Run("AGENT_HUD_OFFLINE=1 sync --force --json exits 0 with offline:true", func(t *testing.T) {
		offlineEnv := make(map[string]string, len(baseEnv)+1)
		for k, v := range baseEnv {
			offlineEnv[k] = v
		}
		offlineEnv["AGENT_HUD_OFFLINE"] = "1"

		var stdout, stderr bytes.Buffer
		code := cli.Run(context.Background(), []string{"sync", "--force", "--json"}, strings.NewReader(""), &stdout, &stderr, offlineEnv)
		if code != 0 {
			t.Fatalf("offline sync exit=%d, want 0 (out=%q err=%q)", code, stdout.String(), stderr.String())
		}
		var rep port.SyncReport
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal sync JSON: %v (raw=%q)", err, stdout.String())
		}
		if !rep.OK || !rep.Offline {
			t.Fatalf("expected ok=true offline=true, got %+v", rep)
		}
	})

	t.Run("explicit --target quota missing agy exits 1; --target all missing agy skips quota cleanly", func(t *testing.T) {
		var outQuota, errQuota bytes.Buffer
		codeQ := cli.Run(context.Background(), []string{"sync", "--target", "quota", "--json"}, strings.NewReader(""), &outQuota, &errQuota, baseEnv)
		if codeQ != 1 {
			t.Fatalf("explicit --target quota without agy exit=%d, want 1 (out=%q)", codeQ, outQuota.String())
		}
		var repQ port.SyncReport
		if err := json.Unmarshal(outQuota.Bytes(), &repQ); err != nil {
			t.Fatalf("unmarshal quota report: %v", err)
		}
		if repQ.OK || repQ.Quota.Reason != "agy_not_installed" {
			t.Fatalf("unexpected quota report: %+v", repQ)
		}

		// With stub SyncUseCase on Runner.Run verify redacted JSON contract.
		stubRunner := cli.NewRunner(cli.Deps{
			Sync: &stubSyncUseCase{
				code: 0,
				report: port.SyncReport{
					OK: true,
					Pricing: port.SyncPricingReport{
						Status: "updated", Source: "litellm", Models: 50, UpdatedAtUnix: 1700000000,
					},
					Quota: port.SyncQuotaReport{
						Status: "skipped", Host: "agy", ScopeLabel: "agy-0123456789ab", Reason: "agy_not_installed",
					},
				},
			},
		})
		var outAll, errAll bytes.Buffer
		codeAll := stubRunner.Run(context.Background(), []string{"sync", "--target", "all", "--json"}, strings.NewReader(""), &outAll, &errAll, baseEnv)
		if codeAll != 0 {
			t.Fatalf("target all with stub exit=%d, want 0", codeAll)
		}
		if strings.Contains(outAll.String(), "0123456789ab") {
			t.Fatalf("JSON output leaked unredacted agy-<12hex>: %q", outAll.String())
		}
	})
}

func TestInspectPlainDefaultLocaleShowsUpdatedQuotaNote(t *testing.T) {
	env := map[string]string{
		"XDG_CONFIG_HOME": t.TempDir(),
		"XDG_CACHE_HOME":  t.TempDir(),
		"XDG_DATA_HOME":   t.TempDir(),
		"PWD":             t.TempDir(),
		"LANG":            "en_US.UTF-8",
	}
	runner := cli.NewDefaultRunner(env)
	var stdout, stderr bytes.Buffer
	code := runner.Run(context.Background(), []string{"inspect", "--plain"}, strings.NewReader(""), &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("inspect --plain exit=%d, want 0 (stderr=%q)", code, stderr.String())
	}
	out := stdout.String()
	if strings.Contains(strings.ToLower(out), "zero network polling") {
		t.Fatalf("inspect --plain still renders outdated zero-network wording:\n%s", out)
	}
	if !strings.Contains(out, "behavior.offline") || !strings.Contains(out, "AGENT_HUD_OFFLINE") {
		t.Fatalf("inspect --plain missing updated inspect.quota.note referencing behavior.offline & AGENT_HUD_OFFLINE:\n%s", out)
	}
}

type capturingSyncUseCase struct {
	lastReq port.SyncRequest
}

func (c *capturingSyncUseCase) Sync(_ context.Context, req port.SyncRequest) (port.SyncReport, int, error) {
	c.lastReq = req
	return port.SyncReport{OK: true}, 0, nil
}

func TestBackgroundSyncNoWorkspaceExplicitEmptyCWDAndRawTrailingSpace(t *testing.T) {
	capSync := &capturingSyncUseCase{}
	runner := cli.NewRunner(cli.Deps{Sync: capSync})
	envWithDotPWD := map[string]string{"PWD": "."}

	// 1. Explicit "--cwd=" MUST pass "" to SyncService and NEVER fall back to env["PWD"]=".".
	var out, errBuf bytes.Buffer
	code := runner.Run(context.Background(), []string{"sync", "--target", "pricing", "--cwd="}, strings.NewReader(""), &out, &errBuf, envWithDotPWD)
	if code != 0 {
		t.Fatalf("sync --cwd= exit=%d, want 0 (stderr=%q)", code, errBuf.String())
	}
	if capSync.lastReq.CWD != "" {
		t.Fatalf("sync --cwd= fell back to PWD: got CWD=%q, want empty", capSync.lastReq.CWD)
	}

	// 2. Explicit "--cwd" with trailing space "/tmp/repo " MUST preserve raw trailing space.
	out.Reset()
	errBuf.Reset()
	code = runner.Run(context.Background(), []string{"sync", "--target", "pricing", "--cwd", "/tmp/repo "}, strings.NewReader(""), &out, &errBuf, envWithDotPWD)
	if code != 0 {
		t.Fatalf("sync --cwd trailing space exit=%d, want 0", code)
	}
	if capSync.lastReq.CWD != "/tmp/repo " {
		t.Fatalf("sync --cwd lost trailing space: got %q, want %q", capSync.lastReq.CWD, "/tmp/repo ")
	}

	// 3. Omitted "--cwd" falls back to raw env["PWD"] preserving trailing space.
	out.Reset()
	errBuf.Reset()
	code = runner.Run(context.Background(), []string{"sync", "--target", "pricing"}, strings.NewReader(""), &out, &errBuf, map[string]string{"PWD": "/tmp/pwd "})
	if code != 0 {
		t.Fatalf("sync omitted cwd exit=%d, want 0", code)
	}
	if capSync.lastReq.CWD != "/tmp/pwd " {
		t.Fatalf("sync omitted cwd lost raw PWD: got %q, want %q", capSync.lastReq.CWD, "/tmp/pwd ")
	}
}
