//go:build darwin

package main

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

var runAppleLanguagesCmd = func(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
}

var osLocaleProbeTimeout = 150 * time.Millisecond

func parseAppleLanguages(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	trimmed = strings.TrimPrefix(trimmed, "(")
	trimmed = strings.TrimSuffix(trimmed, ")")
	fields := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	})
	for _, f := range fields {
		tok := strings.TrimSpace(f)
		tok = strings.Trim(tok, `"`)
		tok = strings.TrimSpace(tok)
		if tok != "" {
			return tok
		}
	}
	return ""
}

func detectOSLocale() string {
	ctx, cancel := context.WithTimeout(context.Background(), osLocaleProbeTimeout)
	defer cancel()
	out, err := runAppleLanguagesCmd(ctx)
	if err != nil {
		return ""
	}
	return parseAppleLanguages(string(out))
}
