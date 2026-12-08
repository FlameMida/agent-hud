package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
)

func TestReviewFixesCLICorruptSetupGuardAndConfiguredInspectLocale(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "xdg-cfg", "agent-hud")
	cacheDir := filepath.Join(tmp, "xdg-cache", "agent-hud")
	wsDir := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.MkdirAll(wsDir, 0o700)

	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "xdg-cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "xdg-cache"),
		"PWD":             wsDir,
		"LANG":            "en_US.UTF-8",
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, _ := i18n.NewEmbedTranslator("")
	inspectSvc := app.NewInspectService(
		cache.NewSessionSnapshotStore(cacheDir),
		nil,
		cache.NewCostLedger(cacheDir),
		cache.NewQuotaSnapshotStore(cacheDir, 0),
	)

	// 1. Corrupt config.jsonc MUST block `setup` and `config --wizard` with exit 2.
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	_ = os.WriteFile(cfgPath, []byte("{ corrupt !!!"), 0o600)

	wizardLaunched := false
	runner := cli.NewRunner(cli.Deps{
		Config:      app.NewConfigService(cfgStore),
		ConfigStore: cfgStore,
		Inspect:     inspectSvc,
		Translator:  tr,
		IsTTY:       func(_ io.Reader, _ io.Writer) bool { return true },
		RunWizard: func(_ context.Context, _ tui.Deps, _ tui.WizardOptions, _ io.Reader, _ io.Writer) (tui.WizardResult, error) {
			wizardLaunched = true
			return tui.WizardResult{}, nil
		},
	})
	for _, args := range [][]string{{"setup"}, {"config", "--wizard"}} {
		var out, errBuf bytes.Buffer
		if code := runner.Run(ctx, args, strings.NewReader(""), &out, &errBuf, env); code != 2 {
			t.Fatalf("%v on corrupt config.jsonc: expected exit 2, got %d (stderr=%s)", args, code, errBuf.String())
		}
	}
	if wizardLaunched {
		t.Fatalf("wizard should not launch when config.jsonc is syntactically corrupted")
	}

	// 2. Valid config.jsonc with locale="zh-CN" MUST pass Locale="zh-CN" into interactive RunInspect.
	_ = os.WriteFile(cfgPath, []byte(`{"locale":"zh-CN"}`+"\n"), 0o600)
	var gotInspectLocale string
	runner2 := cli.NewRunner(cli.Deps{
		Config:      app.NewConfigService(cfgStore),
		ConfigStore: cfgStore,
		Inspect:     inspectSvc,
		Translator:  tr,
		IsTTY:       func(_ io.Reader, _ io.Writer) bool { return true },
		RunInspect: func(_ context.Context, _ tui.Deps, opts tui.InspectOptions, _ io.Reader, _ io.Writer) error {
			gotInspectLocale = opts.Locale
			return nil
		},
	})
	var out, errBuf bytes.Buffer
	if code := runner2.Run(ctx, []string{"inspect"}, strings.NewReader(""), &out, &errBuf, env); code != 0 {
		t.Fatalf("interactive inspect exit=%d stderr=%s", code, errBuf.String())
	}
	if gotInspectLocale != "zh-CN" {
		t.Fatalf("expected interactive inspect to receive configured locale zh-CN, got %q", gotInspectLocale)
	}
}
