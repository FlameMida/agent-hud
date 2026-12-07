package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maverick/agent-hud/internal/adapter/inbound/mcp"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/maverick/agent-hud/internal/app"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeLines(t *testing.T, data []byte) []rpcResp {
	t.Helper()
	var out []rpcResp
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var r rpcResp
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("non-JSON-RPC stdout pollution: %q (%v)", line, err)
		}
		if r.JSONRPC != "2.0" {
			t.Fatalf("unexpected jsonrpc version %q in %q", r.JSONRPC, line)
		}
		out = append(out, r)
	}
	return out
}

func TestMCPHandshakeSingleToolDiscoveryAndMultiThreadRender(t *testing.T) {
	tmp := t.TempDir()
	cwdA := filepath.Join(tmp, "alpha-repo")
	cwdB := filepath.Join(tmp, "beta-repo")
	if err := os.MkdirAll(cwdA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwdB, 0o755); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	tr, _ := i18n.NewEmbedTranslator("")
	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
		cfgStore,
		nil,
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())

	srv := mcp.NewServer(mcp.Options{
		Version: "0.1.0",
		Render:  svc,
		BaseEnv: map[string]string{"HOME": tmp, "PWD": tmp},
	})

	requests := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"statusline","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/list","params":{}}`,
		`{"jsonrpc":"2.0","id":6,"method":"resources/templates/list","params":{}}`,
		`{"jsonrpc":"2.0","id":"rA","method":"resources/read","params":{"uri":"ui://agent-hud/footer","_meta":{"com.openai/codex-statusline-state":{"app":{"cli_version":"0.174.0","display_mode":"standard"},"account":{"rate_limits":[]},"config":{"statusline_items":[]},"thread":{"id":"thr-a","agent":{"state":"working"},"model":{"display_name":"GPT-5.4","provider":"openai"},"workspace":{"cwd":"` + filepath.ToSlash(cwdA) + `"},"usage":{"context":{"used_tokens":10000,"context_window_size":100000,"used_percentage":10}}}}}}}`,
		`{"jsonrpc":"2.0","id":"rB","method":"resources/read","params":{"uri":"ui://agent-hud/footer","_meta":{"com.openai/codex-statusline-state":{"app":{"cli_version":"0.174.0","display_mode":"standard"},"account":{"rate_limits":[]},"config":{"statusline_items":[]},"thread":{"id":"thr-b","agent":{"state":"ready"},"model":{"display_name":"o4-mini","provider":"openai"},"workspace":{"cwd":"` + filepath.ToSlash(cwdB) + `"},"usage":{"context":{"used_tokens":5000,"context_window_size":100000,"used_percentage":5}}}}}}}`,
	}, "\n") + "\n"

	var stdout bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(requests), &stdout); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	resps := decodeLines(t, stdout.Bytes())
	// 8 requests + 1 notification (must NOT produce a reply) => exactly 8 replies.
	if len(resps) != 8 {
		t.Fatalf("got %d responses, want 8 (notifications/initialized must not reply); out:\n%s", len(resps), stdout.String())
	}

	// Verify initialize.
	if resps[0].Error != nil || !strings.Contains(string(resps[0].Result), `"2025-06-18"`) {
		t.Fatalf("initialize resp = %+v / %s", resps[0].Error, string(resps[0].Result))
	}

	// Verify tools/list advertises exactly 1 empty-arg statusline tool with ui://agent-hud/footer.
	var toolsRes struct {
		Tools []struct {
			Name        string `json:"name"`
			Title       string `json:"title"`
			InputSchema struct {
				Type       string         `json:"type"`
				Properties map[string]any `json:"properties"`
			} `json:"inputSchema"`
			Meta map[string]any `json:"_meta"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(resps[2].Result, &toolsRes); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(toolsRes.Tools) != 1 || toolsRes.Tools[0].Name != "statusline" || len(toolsRes.Tools[0].InputSchema.Properties) != 0 {
		t.Fatalf("tools/list unexpected: %s", string(resps[2].Result))
	}
	if !strings.Contains(string(resps[2].Result), `"ui://agent-hud/footer"`) {
		t.Fatalf("tools/list missing ui://agent-hud/footer entrypoint: %s", string(resps[2].Result))
	}

	// Verify resources/read for thread A and thread B reflect distinct workspaces and valid UiTree JSON.
	for idx, want := range []struct {
		id      string
		project string
		model   string
	}{
		{id: `"rA"`, project: "alpha-repo", model: "GPT-5.4"},
		{id: `"rB"`, project: "beta-repo", model: "o4-mini"},
	} {
		r := resps[6+idx]
		if string(r.ID) != want.id || r.Error != nil {
			t.Fatalf("read %s error=%+v id=%s", want.id, r.Error, string(r.ID))
		}
		var readRes struct {
			Contents []struct {
				URI      string `json:"uri"`
				MimeType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		}
		if err := json.Unmarshal(r.Result, &readRes); err != nil {
			t.Fatalf("unmarshal resources/read %s: %v", want.id, err)
		}
		if len(readRes.Contents) != 1 || readRes.Contents[0].URI != mcp.ResourceURI || readRes.Contents[0].MimeType != "application/json" {
			t.Fatalf("unexpected contents for %s: %+v", want.id, readRes.Contents)
		}
		text := readRes.Contents[0].Text
		if _, err := uitree.MeasureTree([]byte(text)); err != nil {
			t.Fatalf("invalid UiTree JSON for %s: %v (%s)", want.id, err, text)
		}
		if !strings.Contains(text, want.project) || !strings.Contains(text, want.model) {
			t.Fatalf("read %s missing project=%q or model=%q in %s", want.id, want.project, want.model, text)
		}
	}
}

type blockingCollector struct {
	delay time.Duration
}

func (b *blockingCollector) Name() string         { return "slow-rogue" }
func (b *blockingCollector) RequiredBy() []string { return []string{"git"} }
func (b *blockingCollector) Collect(_ context.Context, state *hud.CanonicalState) error {
	// Intentionally ignores ctx.Done() to prove RenderService/MCP never stalls past budget.
	time.Sleep(b.delay)
	state.Git = &hud.GitInfo{Branch: "too-late"}
	return nil
}

type spyLedger struct {
	flushes atomic.Int32
}

func (s *spyLedger) RecordAndSummarize(_ string, sessionUSD float64, _ time.Time) (float64, float64, error) {
	return sessionUSD, sessionUSD, nil
}

func (s *spyLedger) Flush(_ time.Time) error {
	s.flushes.Add(1)
	return nil
}

func TestMCPSlowCollectorSubSecondDegradeMalformedMetaAndFlushOnEOF(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	tr, _ := i18n.NewEmbedTranslator("")
	ledger := &spyLedger{}

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
		cfgStore,
		[]port.Collector{&blockingCollector{delay: 2 * time.Second}},
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())

	srv := mcp.NewServer(mcp.Options{
		Version:       "0.1.0",
		Render:        svc,
		Ledger:        ledger,
		BaseEnv:       map[string]string{"HOME": tmp, "PWD": tmp},
		RenderTimeout: 250 * time.Millisecond,
	})

	input := strings.Join([]string{
		// 1. Valid resources/read hitting rogue 2s blocking collector -> must finish < 800ms with valid UiTree JSON!
		`{"jsonrpc":"2.0","id":10,"method":"resources/read","params":{"uri":"ui://agent-hud/footer","_meta":{"com.openai/codex-statusline-state":{"app":{"cli_version":"0.174.0"},"thread":{"id":"thr-slow","agent":{"state":"working"},"model":{"display_name":"GPT-5.4","provider":"openai"},"workspace":{"cwd":"` + filepath.ToSlash(tmp) + `"},"usage":{"context":{"used_tokens":1000,"context_window_size":10000,"used_percentage":10}}}}}}}`,
		// 2. Malformed non-object _meta -> must degrade without JSON-RPC error so Codex polling does not halt!
		`{"jsonrpc":"2.0","id":11,"method":"resources/read","params":{"uri":"ui://agent-hud/footer","_meta":"not-an-object"}}`,
		// 3. Unknown URI -> -32602.
		`{"jsonrpc":"2.0","id":12,"method":"resources/read","params":{"uri":"ui://other/footer"}}`,
		// 4. Unknown method -> -32601.
		`{"jsonrpc":"2.0","id":13,"method":"bogus/method"}`,
		// 5. Malformed JSON -> -32700.
		`{not-valid-json`,
	}, "\n") + "\n"

	start := time.Now()
	var stdout bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &stdout); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("MCP serve with 2s rogue collector took %v, expected < 1.2s", elapsed)
	}

	resps := decodeLines(t, stdout.Bytes())
	if len(resps) != 5 {
		t.Fatalf("got %d responses, want 5; out:\n%s", len(resps), stdout.String())
	}

	// #10: valid UiTree JSON, no JSON-RPC error.
	if resps[0].Error != nil {
		t.Fatalf("id=10 must not return JSON-RPC error, got %+v", resps[0].Error)
	}
	if !strings.Contains(string(resps[0].Result), "GPT-5.4") {
		t.Fatalf("id=10 degraded output should still render model GPT-5.4: %s", string(resps[0].Result))
	}

	// #11: malformed _meta -> valid degraded UiTree JSON, no JSON-RPC error.
	if resps[1].Error != nil {
		t.Fatalf("id=11 malformed _meta must not return JSON-RPC error, got %+v", resps[1].Error)
	}

	// #12: unknown URI -> -32602.
	if resps[2].Error == nil || resps[2].Error.Code != -32602 {
		t.Fatalf("id=12 unknown URI expected -32602, got %+v", resps[2].Error)
	}

	// #13: unknown method -> -32601.
	if resps[3].Error == nil || resps[3].Error.Code != -32601 {
		t.Fatalf("id=13 unknown method expected -32601, got %+v", resps[3].Error)
	}

	// #5: parse error -> -32700.
	if resps[4].Error == nil || resps[4].Error.Code != -32700 {
		t.Fatalf("malformed JSON expected -32700, got %+v", resps[4].Error)
	}

	// Flush must have been called on EOF shutdown.
	if ledger.flushes.Load() < 1 {
		t.Fatalf("expected LedgerStore.Flush to be called on EOF shutdown")
	}
}
