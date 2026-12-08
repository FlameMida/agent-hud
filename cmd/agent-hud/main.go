package main

import (
	"context"
	"os"
	"strings"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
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

	// Route through cli.Run so the hot-path commands (render / daemon / mcp) get the
	// minimal dependency graph from newFastRenderRunner instead of building the full
	// preview/config/doctor/wire/inspect/TUI graph on every statusline refresh.
	os.Exit(cli.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, env))
}
