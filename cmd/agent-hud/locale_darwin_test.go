//go:build darwin

package main

import (
	"context"
	"testing"
	"time"
)

func TestParseAppleLanguagesAndTimeoutFallback(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"multiline_quoted_plist", "(\n    \"zh-Hans-CN\",\n    \"en-US\"\n)\n", "zh-Hans-CN"},
		{"multiline_hant_hk", "(\n    \"zh-Hant-HK\",\n    \"en-US\"\n)\n", "zh-Hant-HK"},
		{"unquoted_single_line", "(ja-JP, en-US)", "ja-JP"},
		{"empty_string", "", ""},
		{"empty_parens", "(\n)\n", ""},
		{"malformed_no_tokens", ",,,\"\"   ", ""},
	}
	for _, tc := range cases {
		if got := parseAppleLanguages(tc.raw); got != tc.want {
			t.Errorf("%s: parseAppleLanguages(%q) = %q, want %q", tc.name, tc.raw, got, tc.want)
		}
	}

	origRunner := runAppleLanguagesCmd
	origTimeout := osLocaleProbeTimeout
	t.Cleanup(func() {
		runAppleLanguagesCmd = origRunner
		osLocaleProbeTimeout = origTimeout
	})

	// Normal runner returns parsed primary locale.
	osLocaleProbeTimeout = 100 * time.Millisecond
	runAppleLanguagesCmd = func(_ context.Context) ([]byte, error) {
		return []byte("(\n    \"zh-Hans-CN\",\n    \"en-US\"\n)\n"), nil
	}
	if got := detectOSLocale(); got != "zh-Hans-CN" {
		t.Fatalf("detectOSLocale() = %q, want zh-Hans-CN", got)
	}

	// Slow runner exceeding timeout must return "" cleanly without hanging.
	osLocaleProbeTimeout = 20 * time.Millisecond
	runAppleLanguagesCmd = func(ctx context.Context) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	start := time.Now()
	if got := detectOSLocale(); got != "" {
		t.Fatalf("timed-out detectOSLocale() = %q, want empty", got)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("detectOSLocale timeout took %v, want bounded", elapsed)
	}
}
