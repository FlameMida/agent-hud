package main

import (
	"context"
	"os"
	"strings"

	"github.com/maverick/agent-hud/internal/adapter/inbound/cli"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/maverick/agent-hud/internal/app"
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
	renderSvc := app.NewRenderService(hosts, emitter)

	runner := cli.NewRunner(cli.Deps{
		Render: renderSvc,
	})
	os.Exit(runner.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, env))
}
