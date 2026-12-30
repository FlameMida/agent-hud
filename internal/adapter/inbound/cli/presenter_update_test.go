package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubUpdateUseCase struct {
	rep  port.UpdateReport
	code int
	err  error
}

func (s *stubUpdateUseCase) Update(_ context.Context, _ port.UpdateRequest) (port.UpdateReport, int, error) {
	return s.rep, s.code, s.err
}

type fakeTTYBuffer struct {
	bytes.Buffer
	tty bool
}

func (f *fakeTTYBuffer) IsTTY() bool { return f.tty }

func TestUpdateHumanOutputFoldingTruthAndExitCodes(t *testing.T) {
	ctx := context.Background()
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	enEnv := map[string]string{"AGENT_HUD_LOCALE": "en"}

	runUpd := func(stub *stubUpdateUseCase, args []string, env map[string]string) (int, string, string) {
		r := NewRunner(Deps{Update: stub, Translator: tr})
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, append([]string{"update"}, args...), nil, &out, &errBuf, env)
		return code, out.String(), errBuf.String()
	}

	// 1. updated (2.1.0 -> 2.2.0) with all 6 benign skipped actions + non-Windows empty windows.old_cleanup.
	benignActions := []port.PostApplyAction{
		{ID: "windows.old_cleanup", Status: "skipped", Message: ""},
		{ID: "path.symlink", Status: "skipped", Message: "up_to_date"},
		{ID: "pi.package", Status: "skipped", Message: "not_installed"},
		{ID: "host.claude.skill", Status: "skipped", Message: "not_installed"},
		{ID: "host.agy.skill", Status: "skipped", Message: "not_installed"},
		{ID: "host.codex.skill", Status: "skipped", Message: "not_installed"},
		{ID: "daemon.recycle", Status: "skipped", Message: "not_running"},
	}
	updStub := &stubUpdateUseCase{
		rep: port.UpdateReport{
			OK:               true,
			Action:           "updated",
			PreviousVersion:  "2.1.0",
			CurrentVersion:   "2.2.0",
			LatestVersion:    "2.2.0",
			BinaryPath:       "/home/u/.local/share/agent-hud/bin/agent-hud",
			DownloadSource:   "official",
			PostApplyActions: benignActions,
		},
		code: 0,
	}

	code, out, errOut := runUpd(updStub, nil, enEnv)
	if code != 0 || errOut != "" {
		t.Fatalf("updated default: code=%d err=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, "v2.1.0") || !strings.Contains(out, "v2.2.0") || !strings.Contains(out, "--verbose") {
		t.Fatalf("updated default missing version arrow or --verbose fold hint:\n%s", out)
	}
	if strings.Contains(out, "action=updated") || strings.Contains(out, "windows.old_cleanup") || strings.Contains(out, "skipped (skipped)") {
		t.Fatalf("updated default leaked legacy logfmt / windows.old_cleanup / duplicate skipped:\n%s", out)
	}
	if !strings.Contains(out, "6") {
		t.Fatalf("updated default expected 6 folded inactive items (excluding empty windows.old_cleanup):\n%s", out)
	}

	// --verbose expands the 6 platform-relevant steps.
	codeV, outV, _ := runUpd(updStub, []string{"--verbose"}, enEnv)
	if codeV != 0 || !strings.Contains(outV, "PATH symlink") || !strings.Contains(outV, "Companion daemon") || !strings.Contains(outV, "Claude Code skill") {
		t.Fatalf("updated --verbose missing expanded steps:\n%s", outV)
	}
	if strings.Contains(outV, "windows.old_cleanup") {
		t.Fatalf("updated --verbose should not show empty windows.old_cleanup:\n%s", outV)
	}

	// 2. Defensive missing/same PreviousVersion rendering (no "→ v2.2.0" or "v2.2.0 → v2.2.0").
	for _, prev := range []string{"", "2.2.0"} {
		defStub := &stubUpdateUseCase{
			rep: port.UpdateReport{
				OK:              true,
				Action:          "updated",
				PreviousVersion: prev,
				CurrentVersion:  "2.2.0",
			},
			code: 0,
		}
		_, outDef, _ := runUpd(defStub, nil, enEnv)
		if strings.Contains(outDef, "→") || !strings.Contains(outDef, "v2.2.0") {
			t.Fatalf("prev=%q expected defensive render without arrow, got:\n%s", prev, outDef)
		}
	}

	// 3. Non-benign skipped / foreign / corrupt / unknown / duplicate "skipped" MUST NEVER fold; PostCommitWarnings shown & redacted.
	warnStub := &stubUpdateUseCase{
		rep: port.UpdateReport{
			OK:              true,
			Action:          "updated",
			PreviousVersion: "2.1.0",
			CurrentVersion:  "2.2.0",
			PostApplyActions: []port.PostApplyAction{
				{ID: "path.symlink", Status: "failed", Message: "corrupt_metadata: bad json"},
				{ID: "host.agy.skill", Status: "skipped", Message: "foreign_preserved"},
				{ID: "daemon.recycle", Status: "skipped", Message: "newer_daemon_running"},
				{ID: "pi.package", Status: "skipped", Message: "skipped"},
				{ID: "host.claude.skill", Status: "skipped", Message: "mystery_reason"},
				{ID: "host.codex.skill", Status: "skipped", Message: "not_installed"},
			},
			PostCommitWarnings: []string{"stage_cleanup: busy token sk-secret999999"},
		},
		code: 0,
	}
	codeW, outW, _ := runUpd(warnStub, nil, enEnv)
	if codeW != 0 {
		t.Fatalf("post-commit warnings must preserve exit 0, got %d", codeW)
	}
	for _, mustShow := range []string{"PATH symlink", "Agy CLI skill", "Companion daemon", "Pi package", "Claude Code skill", "mystery_reason", "stage_cleanup:"} {
		if !strings.Contains(outW, mustShow) {
			t.Fatalf("non-benign item %q was improperly folded/hidden:\n%s", mustShow, outW)
		}
	}
	if strings.Contains(outW, "skipped (skipped)") {
		t.Fatalf("duplicate skipped (skipped) found:\n%s", outW)
	}
	if strings.Contains(outW, "sk-secret999999") {
		t.Fatalf("PostCommitWarnings leaked secret:\n%s", outW)
	}

	// 4. up_to_date (--force bypasses off), update_available, post_applied, and ALL production skipped reasons + unknown neutral fallback.
	_, outUTD, _ := runUpd(&stubUpdateUseCase{
		rep:  port.UpdateReport{OK: true, Action: "up_to_date", Mode: "off", CurrentVersion: "2.2.0"},
		code: 0,
	}, []string{"--force"}, enEnv)
	if !strings.Contains(outUTD, "Already up to date") || !strings.Contains(outUTD, "update.mode=off") {
		t.Fatalf("up_to_date --force unexpected output:\n%s", outUTD)
	}

	_, outAvail, _ := runUpd(&stubUpdateUseCase{
		rep:  port.UpdateReport{OK: true, Action: "update_available", CurrentVersion: "2.2.0", LatestVersion: "2.3.0", UpdateAvailable: true},
		code: 0,
	}, []string{"--check"}, enEnv)
	if !strings.Contains(outAvail, "v2.2.0") || !strings.Contains(outAvail, "v2.3.0") || !strings.Contains(outAvail, "agent-hud update") {
		t.Fatalf("update_available unexpected output:\n%s", outAvail)
	}

	_, outPA, _ := runUpd(&stubUpdateUseCase{
		rep:  port.UpdateReport{OK: true, Action: "post_applied", CurrentVersion: "2.2.0"},
		code: 0,
	}, nil, enEnv)
	if !strings.Contains(outPA, "Post-update reconciliation complete") {
		t.Fatalf("post_applied unexpected output:\n%s", outPA)
	}

	skippedReasons := []string{
		"offline", "already_running", "cooldown", "backoff", "in_progress_lease",
		"disabled", "dev_build", "invalid_data_dir", "repo_overlap",
		"stable_binary_missing", "unmanaged_binary", "attempt_superseded",
		"superseded", "future_unknown_reason",
	}
	for _, reason := range skippedReasons {
		cS, outS, _ := runUpd(&stubUpdateUseCase{
			rep:  port.UpdateReport{OK: true, Action: "skipped", Reason: reason, CurrentVersion: "2.2.0"},
			code: 0,
		}, nil, enEnv)
		if cS != 0 || strings.TrimSpace(outS) == "" || strings.Contains(outS, "cli.out.") || strings.Contains(outS, "action=skipped") {
			t.Fatalf("skipped reason=%q bad render (code=%d): %q", reason, cS, outS)
		}
	}

	// 5. Failed foreground (exit 1) vs background uninstall_in_progress (exit 0 preserved verbatim!).
	cFail, outFail, errFail := runUpd(&stubUpdateUseCase{
		rep:  port.UpdateReport{OK: false, Action: "failed", Reason: "download_failed", Error: "timeout sk-secret123456", CurrentVersion: "2.2.0"},
		code: 1,
		err:  errors.New("timeout sk-secret123456"),
	}, nil, enEnv)
	if cFail != 1 || outFail != "" || !strings.Contains(errFail, "Update failed:") || strings.Contains(errFail, "sk-secret123456") {
		t.Fatalf("foreground failed: code=%d out=%q err=%q", cFail, outFail, errFail)
	}

	cBgUninst, _, _ := runUpd(&stubUpdateUseCase{
		rep:  port.UpdateReport{OK: false, Action: "failed", Reason: "uninstall_in_progress", CurrentVersion: "2.2.0"},
		code: 0,
	}, []string{"--background"}, enEnv)
	if cBgUninst != 0 {
		t.Fatalf("presenter must never override background uninstall_in_progress exit 0, got %d", cBgUninst)
	}
}

func TestPresenterPerStreamColorAndNoColorDegradation(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")

	// 1. stdout=TTY, stderr=non-TTY, NO_COLOR="" (empty permits color per no-color.org) -> stdout colored, stderr plain.
	stubOK := &stubUpdateUseCase{
		rep:  port.UpdateReport{OK: true, Action: "up_to_date", CurrentVersion: "2.2.0"},
		code: 0,
	}
	rOK := NewRunner(Deps{Update: stubOK, Translator: tr})
	outTTY := &fakeTTYBuffer{tty: true}
	errPlain := &fakeTTYBuffer{tty: false}
	code := rOK.Run(ctx, []string{"update", "--check"}, nil, outTTY, errPlain, map[string]string{
		"AGENT_HUD_LOCALE": "en",
		"NO_COLOR":         "",
	})
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if !strings.Contains(outTTY.String(), "\x1b[") {
		t.Fatalf("expected ANSI escape sequences on TTY stdout with empty NO_COLOR=\"\", got %q", outTTY.String())
	}

	// 2. NO_COLOR="1" disables ANSI even on TTY stdout & TTY stderr.
	outTTY2 := &fakeTTYBuffer{tty: true}
	errTTY2 := &fakeTTYBuffer{tty: true}
	_ = rOK.Run(ctx, []string{"update", "--check"}, nil, outTTY2, errTTY2, map[string]string{
		"AGENT_HUD_LOCALE": "en",
		"NO_COLOR":         "1",
	})
	if strings.Contains(outTTY2.String(), "\x1b[") {
		t.Fatalf("NO_COLOR=1 must strip all ANSI escapes, got %q", outTTY2.String())
	}

	// 3. TERM=dumb disables ANSI even on TTY stdout.
	outTTY3 := &fakeTTYBuffer{tty: true}
	_ = rOK.Run(ctx, []string{"update", "--check"}, nil, outTTY3, &bytes.Buffer{}, map[string]string{
		"AGENT_HUD_LOCALE": "en",
		"TERM":             "dumb",
	})
	if strings.Contains(outTTY3.String(), "\x1b[") {
		t.Fatalf("TERM=dumb must strip all ANSI escapes, got %q", outTTY3.String())
	}

	// 4. Independent stderr coloring: stdout=TTY, stderr=non-TTY on failed update -> stderr has ZERO ANSI!
	stubFail := &stubUpdateUseCase{
		rep:  port.UpdateReport{OK: false, Action: "failed", Error: "network failed sk-secret999999", CurrentVersion: "2.2.0"},
		code: 1,
		err:  errors.New("network failed sk-secret999999"),
	}
	rFail := NewRunner(Deps{Update: stubFail, Translator: tr})
	outTTY4 := &fakeTTYBuffer{tty: true}
	errNonTTY4 := &fakeTTYBuffer{tty: false}
	codeF := rFail.Run(ctx, []string{"update"}, nil, outTTY4, errNonTTY4, map[string]string{"AGENT_HUD_LOCALE": "en"})
	if codeF != 1 || strings.Contains(errNonTTY4.String(), "\x1b[") || strings.Contains(errNonTTY4.String(), "sk-secret999999") {
		t.Fatalf("non-TTY stderr must have zero ANSI and redacted secret (code=%d): %q", codeF, errNonTTY4.String())
	}

	// Independent stderr coloring: stdout=non-TTY, stderr=TTY -> stderr HAS ANSI!
	outNonTTY5 := &fakeTTYBuffer{tty: false}
	errTTY5 := &fakeTTYBuffer{tty: true}
	codeF2 := rFail.Run(ctx, []string{"update"}, nil, outNonTTY5, errTTY5, map[string]string{"AGENT_HUD_LOCALE": "en"})
	if codeF2 != 1 || !strings.Contains(errTTY5.String(), "\x1b[") {
		t.Fatalf("TTY stderr should emit ANSI styling independently of non-TTY stdout (code=%d): %q", codeF2, errTTY5.String())
	}
}

func TestReviewFixUpdateZhCNActionDetailsLocalized(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")
	stub := &stubUpdateUseCase{
		rep: port.UpdateReport{
			OK:              true,
			Action:          "updated",
			PreviousVersion: "2.1.0",
			CurrentVersion:  "2.2.0",
			PostApplyActions: []port.PostApplyAction{
				{ID: "daemon.recycle", Status: "fixed", Message: "shutdown"},
				{ID: "path.symlink", Status: "fixed", Message: "repaired"},
				{ID: "host.claude.skill", Status: "skipped", Message: "skipped_opt_out"},
				{ID: "host.agy.skill", Status: "skipped", Message: "missing"},
			},
		},
		code: 0,
	}
	r := NewRunner(Deps{Update: stub, Translator: tr})
	var out, errBuf bytes.Buffer
	if code := r.Run(ctx, []string{"update", "--verbose"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "zh-CN"}); code != 0 {
		t.Fatalf("code=%d err=%q", code, errBuf.String())
	}
	s := out.String()
	for _, rawEng := range []string{"(shutdown)", "(repaired)", "(skipped_opt_out)", "(missing)"} {
		if strings.Contains(s, rawEng) {
			t.Errorf("zh-CN update --verbose leaked unlocalized token %q:\n%s", rawEng, s)
		}
	}
}
