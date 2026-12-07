package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/maverick/agent-hud/internal/adapter/inbound/cli"
	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/custom"
	gitcol "github.com/maverick/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/sysmem"
	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/maverick/agent-hud/internal/app"
	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

func main() {
	env := make(map[string]string)
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			env[k] = v
		}
	}
	if env["PWD"] == "" {
		if cwd, err := os.Getwd(); err == nil {
			env["PWD"] = cwd
		}
	}

	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"agy":    agy.NewNormalizer(),
	}
	cfgDir := xdgDir(env, "XDG_CONFIG_HOME", ".config")
	cacheDir := xdgDir(env, "XDG_CACHE_HOME", ".cache")
	dataDir := xdgDir(env, "XDG_DATA_HOME", filepath.Join(".local", "share"))
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	stableBin := filepath.Join(dataDir, "bin", binName)

	emitter := ansi.NewEmitter()
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	settingsStore := settings.NewJSONSettingsStore(settings.WithEnv(env))
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	builder := layout.NewBuilder(tr)

	var globalCustom map[string]config.CustomSegmentSpec
	if globalProf, _, err := cfgStore.LoadEffective("", ""); err == nil {
		globalCustom = globalProf.CustomSegments
	}

	collectors := []port.Collector{
		gitcol.NewCollector(fileCache, 200*time.Millisecond),
		transcript.NewCollector(fileCache),
		workspace.NewCollector(fileCache),
		sysmem.NewCollector(fileCache),
		custom.NewCollector(fileCache, globalCustom),
	}

	renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, emitter, tr)
	previewSvc := app.NewPreviewService(builder, emitter, tr)
	configSvc := app.NewConfigService(cfgStore)
	doctorSvc := app.NewDoctorService(cli.Version, cfgStore, renderSvc, settingsStore)
	wireSvc := app.NewWireService(settingsStore, stableBin)

	runner := cli.NewRunner(cli.Deps{
		Render:     renderSvc,
		Preview:    previewSvc,
		Config:     configSvc,
		Doctor:     doctorSvc,
		Wire:       wireSvc,
		Translator: tr,
		ConfigDir:  cfgDir,
	})
	os.Exit(runner.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, env))
}

func xdgDir(env map[string]string, xdgKey, fallbackSub string) string {
	base := env[xdgKey]
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			base = filepath.Join(home, fallbackSub)
		}
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, "agent-hud")
}
