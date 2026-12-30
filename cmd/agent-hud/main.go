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
	if shouldProbeOSLocale(os.Args[1:], env) {
		if sysLocale := detectOSLocale(); sysLocale != "" {
			env["AGENT_HUD_SYSTEM_LOCALE"] = sysLocale
		}
	}

	os.Exit(cli.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, env))
}

func isBuiltinLocaleTag(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "auto") {
		return false
	}
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	low := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "_", "-"))
	switch {
	case low == "" || low == "c" || low == "posix":
		return false
	case strings.HasPrefix(low, "zh-hant") || low == "zh-tw" || low == "zh-hk" || low == "zh-mo":
		return true
	case strings.HasPrefix(low, "zh-hans") || low == "zh" || low == "zh-cn" || low == "zh-sg":
		return true
	case low == "ja" || strings.HasPrefix(low, "ja-"):
		return true
	case low == "ko" || strings.HasPrefix(low, "ko-"):
		return true
	case low == "en" || strings.HasPrefix(low, "en-"):
		return true
	default:
		return false
	}
}

// shouldProbeOSLocale gates OS-level locale probing with zero disk I/O:
// returns false on hot paths (render/hook/daemon/mcp), exact 1-arg version shortcuts,
// or when environment variables already supply a supported built-in locale tag.
func shouldProbeOSLocale(args []string, env map[string]string) bool {
	if len(args) > 0 {
		first := strings.TrimSpace(args[0])
		switch first {
		case "render", "hook", "daemon", "mcp":
			return false
		case "-v", "--version", "version":
			if len(args) == 1 {
				return false
			}
		}
	}
	if env != nil {
		if strings.TrimSpace(env["AGENT_HUD_SYSTEM_LOCALE"]) != "" {
			return false
		}
		for _, k := range []string{"AGENT_HUD_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
			if isBuiltinLocaleTag(env[k]) {
				return false
			}
		}
		if langList := strings.TrimSpace(env["LANGUAGE"]); langList != "" {
			for _, part := range strings.Split(langList, ":") {
				if isBuiltinLocaleTag(part) {
					return false
				}
			}
		}
	}
	return true
}
