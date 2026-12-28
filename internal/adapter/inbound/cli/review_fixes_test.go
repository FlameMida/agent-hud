package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestRenderExitsZeroWithinBudgetWhenStdinStallsAfterFirstByte(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	// Write partial JSON without closing write end (simulating stalled host pipe).
	go func() {
		_, _ = pw.Write([]byte(`{"model":`))
	}()

	tmp := t.TempDir()
	start := time.Now()
	done := make(chan int, 1)
	var stdout, stderr bytes.Buffer
	go func() {
		done <- cli.Run(context.Background(), []string{"render", "--host", "claude"}, pr, &stdout, &stderr, map[string]string{
			"HOME":              tmp,
			"USERPROFILE":       tmp,
			"PWD":               tmp,
			"XDG_CONFIG_HOME":   filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":    filepath.Join(tmp, "cache"),
			"AGENT_HUD_OFFLINE": "1",
		})
	}()

	budget := 900 * time.Millisecond
	if runtime.GOOS == "windows" {
		budget = 1500 * time.Millisecond
	}
	select {
	case code := <-done:
		elapsed := time.Since(start)
		if code != 0 {
			t.Fatalf("expected exit code 0, got %d", code)
		}
		if elapsed > budget {
			t.Errorf("render took %v on stalled stdin, want <= %v", elapsed, budget)
		}
	case <-time.After(budget + 600*time.Millisecond):
		t.Fatalf("render hung on stdin that stalled after first byte")
	}
}

func TestPreviewAndDoctorRespectConfigLocaleAndDecoupledHudLocale(t *testing.T) {
	cfgHome := t.TempDir()
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	localesDir := filepath.Join(cfgDir, "locales")
	if err := os.MkdirAll(localesDir, 0o700); err != nil {
		t.Fatalf("mkdir locales: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localesDir, "pt-BR.json"), []byte(`{"hud.ctx":"contexto"}`), 0o600); err != nil {
		t.Fatalf("write pt-BR.json: %v", err)
	}
	cfgJSONC := `{
  "preset": "full",
  "locale": "zh-CN",
  "hudLocale": "pt-BR"
}
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfgJSONC), 0o600); err != nil {
		t.Fatalf("write config.jsonc: %v", err)
	}

	env := map[string]string{
		"XDG_CONFIG_HOME": cfgHome,
		"XDG_CACHE_HOME":  t.TempDir(),
		"XDG_DATA_HOME":   t.TempDir(),
		"HOME":            t.TempDir(),
		"LANG":            "C", // Deliberately non-Chinese env to prove config.jsonc locale drives doctor!
		"PWD":             t.TempDir(),
	}

	// 1. preview --width 80 must pick up hudLocale="pt-BR" from config.jsonc -> "contexto" + English fallback "cache" (not zh-CN "缓存").
	var pOut, pErr bytes.Buffer
	pCode := cli.Run(context.Background(), []string{"preview", "--width", "80"}, strings.NewReader(""), &pOut, &pErr, env)
	if pCode != 0 {
		t.Fatalf("preview failed: %d stderr=%q", pCode, pErr.String())
	}
	plainPreview := stripANSI(pOut.String())
	if !strings.Contains(plainPreview, "contexto") || !strings.Contains(plainPreview, "cache") || strings.Contains(plainPreview, "缓存") {
		t.Errorf("preview did not honor config.jsonc hudLocale=pt-BR with English fallback:\n%s", plainPreview)
	}

	// 2. doctor must pick up locale="zh-CN" from config.jsonc -> Simplified Chinese title/summary.
	var dOut, dErr bytes.Buffer
	dCode := cli.Run(context.Background(), []string{"doctor"}, strings.NewReader(""), &dOut, &dErr, env)
	if dCode != 0 {
		t.Fatalf("doctor failed: %d stderr=%q", dCode, dErr.String())
	}
	if !strings.Contains(dOut.String(), "环境诊断") {
		t.Errorf("doctor did not honor config.jsonc locale=zh-CN, got:\n%s", dOut.String())
	}
}
