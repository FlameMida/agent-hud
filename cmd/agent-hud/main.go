package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/maverick/agent-hud/internal/adapter/inbound/cli"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/maverick/agent-hud/internal/app"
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
	cfgDir := configDir(env, "")
	emitter := ansi.NewEmitter()
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	builder := layout.NewBuilder(tr)

	renderSvc := app.NewRenderService(hosts, emitter)
	previewSvc := app.NewPreviewService(builder, emitter, tr)
	configSvc := app.NewConfigService(cfgStore)

	runner := cli.NewRunner(cli.Deps{
		Render:  renderSvc,
		Preview: previewSvc,
		Config:  configSvc,
	})
	os.Exit(runner.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, env))
}

func configDir(env map[string]string, sub string) string {
	base := env["XDG_CONFIG_HOME"]
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			base = filepath.Join(home, ".config")
		}
	}
	if base == "" {
		return ""
	}
	if sub == "" {
		return filepath.Join(base, "agent-hud")
	}
	return filepath.Join(base, "agent-hud", sub)
}
