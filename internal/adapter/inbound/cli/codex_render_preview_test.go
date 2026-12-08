package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestCLIRenderAndPreviewHostCodexFormats(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": tmp + "/cfg",
		"XDG_CACHE_HOME":  tmp + "/cache",
		"XDG_DATA_HOME":   tmp + "/data",
		"PWD":             tmp,
	}
	codexPayload := `{"app":{"cli_version":"0.174.0","display_mode":"standard"},"account":{"rate_limits":[]},"config":{"statusline_items":[]},"thread":{"id":"t1","agent":{"state":"ready"},"model":{"display_name":"GPT-5.4","id":"gpt-5.4","provider":"openai"},"workspace":{"cwd":` + strconv.Quote(tmp) + `},"usage":{"context":{"used_tokens":10000,"context_window_size":100000,"used_percentage":10}}}}`

	// 1. render --host codex -> defaults to UiTree JSON, exit 0.
	var out, errBuf bytes.Buffer
	code := cli.Run(context.Background(), []string{"render", "--host", "codex"}, strings.NewReader(codexPayload), &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("render --host codex exit = %d, want 0", code)
	}
	var tree map[string]any
	if err := json.Unmarshal(out.Bytes(), &tree); err != nil {
		t.Fatalf("render --host codex expected UiTree JSON, got %q (%v)", out.String(), err)
	}
	if !strings.Contains(out.String(), "GPT-5.4") {
		t.Fatalf("render --host codex missing model name: %s", out.String())
	}

	// 2. render --host codex --format ansi -> ANSI text, exit 0.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"render", "--host", "codex", "--format", "ansi"}, strings.NewReader(codexPayload), &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("render --host codex --format ansi exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "\x1b[") || !strings.Contains(out.String(), "GPT-5.4") {
		t.Fatalf("render --host codex --format ansi expected ANSI with GPT-5.4, got %q", out.String())
	}

	// 3. render --host codex --format bad -> degrades cleanly to UiTree JSON with exit 0.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"render", "--host", "codex", "--format", "bad"}, strings.NewReader(codexPayload), &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("render --host codex --format bad exit = %d, want 0", code)
	}
	var fallbackTree map[string]any
	if err := json.Unmarshal(out.Bytes(), &fallbackTree); err != nil {
		t.Fatalf("render --format bad must still emit valid JSON, got %q (%v)", out.String(), err)
	}

	// 4. preview --host codex --width 120 -> defaults to ANSI terminal preview, exit 0.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"preview", "--host", "codex", "--width", "120"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("preview --host codex exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "\x1b[") || !strings.Contains(out.String(), "GPT-5.4") {
		t.Fatalf("preview --host codex expected ANSI with GPT-5.4, got %q", out.String())
	}

	// 5. preview --host codex --format uitree -> valid UiTree JSON with col root (HostVersion=0.174.0).
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"preview", "--host", "codex", "--format", "uitree"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("preview --host codex --format uitree exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	var prevTree map[string]any
	if err := json.Unmarshal(out.Bytes(), &prevTree); err != nil {
		t.Fatalf("preview --format uitree expected valid JSON, got %q (%v)", out.String(), err)
	}
	if prevTree["type"] != "col" {
		t.Fatalf("preview --host codex --format uitree root type = %v, want col (HostVersion=0.174.0)", prevTree["type"])
	}

	// 6. preview --host codex --format bad -> exit 2.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"preview", "--host", "codex", "--format", "bad"}, nil, &out, &errBuf, env)
	if code != 2 {
		t.Fatalf("preview --format bad exit = %d, want 2", code)
	}
}
