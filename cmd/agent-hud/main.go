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

	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"agy":    agy.NewNormalizer(),
	}
	emitter := ansi.NewEmitter()
	tr, _ := i18n.NewEmbedTranslator(configDir(env, "locales"))
	builder := layout.NewBuilder(tr)

	renderSvc := app.NewRenderService(hosts, emitter)
	previewSvc := app.NewPreviewService(builder, emitter, tr)

	runner := cli.NewRunner(cli.Deps{
		Render:  renderSvc,
		Preview: previewSvc,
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
