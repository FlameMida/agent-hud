package codex_test

import (
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
)

func TestCodexFullSnapshotNormalization(t *testing.T) {
	fixedNow := time.Unix(1_700_000_000, 0).UTC()
	norm := codex.NewNormalizerWithClock(func() time.Time { return fixedNow })

	if norm.ID() != "codex" {
		t.Fatalf("ID() = %q, want codex", norm.ID())
	}

	// DetectWidth: COLUMNS preferred (minus 2*horizPadding), else 120 - 2*horizPadding.
	if w := norm.DetectWidth(nil, map[string]string{"COLUMNS": "104"}, 2); w != 100 {
		t.Fatalf("DetectWidth(COLUMNS=104, pad=2) = %d, want 100", w)
	}
	if w := norm.DetectWidth(nil, nil, 0); w != 120 {
		t.Fatalf("DetectWidth(default) = %d, want 120", w)
	}

	raw := []byte(`{
		"app": { "cli_version": "0.174.0", "display_mode": "standard" },
		"account": {
			"rate_limits": [
				{
					"limit_id": "codex",
					"limit_name": "Codex",
					"primary_limit": { "used_percent": 42.4, "window_minutes": 300, "resets_at": 1700003600 },
					"secondary_limit": { "used_percent": 18.0, "window_minutes": 10080, "resets_at": 1700345600 }
				}
			]
		},
		"config": { "statusline_items": ["model"], "profile": "work" },
		"thread": {
			"id": "thr-1",
			"name": "Fix MCP statusline",
			"agent": { "state": "thinking" },
			"model": {
				"id": "gpt-5.4",
				"display_name": "GPT-5.4",
				"provider": "openai",
				"reasoning_level": "high",
				"service_tier": "fast"
			},
			"workspace": { "cwd": "/tmp/agent-hud" },
			"usage": {
				"context": { "context_window_size": 200000, "used_tokens": 40000, "used_percentage": 20 },
				"total": {
					"total_input_tokens": 100000,
					"cache_read_input_tokens": 80000,
					"cache_write_input_tokens": 10000,
					"other_input_tokens": 10000,
					"output_tokens": 25000
				},
				"cost": { "total_cost_usd": 0.35 }
			},
			"permissions": {
				"display_name": "Workspace Write",
				"type": "managed",
				"file_system": { "type": "restricted" },
				"network": "restricted"
			},
			"approval": { "policy": "on-request", "reviewer": "user" }
		}
	}`)

	st, err := norm.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize returned error: %v", err)
	}
	if st.HostID != "codex" {
		t.Fatalf("HostID = %q, want codex", st.HostID)
	}
	if st.Status.State != "working" || !st.Status.ActiveThinking {
		t.Fatalf("Status = %+v, want working + ActiveThinking=true", st.Status)
	}
	if st.Model.DisplayName != "GPT-5.4" || st.Model.ID != "gpt-5.4" || st.Model.Provider != "openai" || st.Model.Effort != "high" || !st.Model.FastMode {
		t.Fatalf("Model = %+v, want GPT-5.4 / gpt-5.4 / openai / high / FastMode=true", st.Model)
	}
	if st.Workspace.CWD != "/tmp/agent-hud" || st.Workspace.ProjectName != "agent-hud" || st.Workspace.SessionID != "thr-1" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Session == nil || st.Session.HostVersion != "0.174.0" || st.Session.Title != "Fix MCP statusline" {
		t.Fatalf("Session = %+v", st.Session)
	}
	if st.Context.Used != 40000 || st.Context.Limit != 200000 || !st.Context.HasLimit || st.Context.UsedPct != 20 || !st.Context.HasPct {
		t.Fatalf("Context = %+v", st.Context)
	}
	if st.Tokens == nil || st.Tokens.Total != 125000 || st.Tokens.CacheRatio == nil || st.Tokens.CacheRatio.UsedPct != 80 || st.Tokens.CacheRatio.HasLimit {
		t.Fatalf("Tokens = %+v (want CacheRatio.UsedPct=80, HasLimit=false)", st.Tokens)
	}
	if st.Cost == nil || !st.Cost.HasSession || st.Cost.SessionUSD != 0.35 {
		t.Fatalf("Cost = %+v", st.Cost)
	}
	if st.Env == nil || !st.Env.SandboxKnown || !st.Env.SandboxOn {
		t.Fatalf("Env = %+v, want SandboxKnown=true SandboxOn=true", st.Env)
	}
	if len(st.Quotas) != 2 {
		t.Fatalf("len(Quotas) = %d, want 2: %+v", len(st.Quotas), st.Quotas)
	}
	if st.Quotas[0].Label != "5h" || st.Quotas[0].Ratio.UsedPct != 42.4 || st.Quotas[0].ResetInSec != 3600 {
		t.Fatalf("Quotas[0] = %+v", st.Quotas[0])
	}
	if st.Quotas[1].Label != "7d" || st.Quotas[1].Ratio.UsedPct != 18.0 || st.Quotas[1].ResetInSec != 345600 {
		t.Fatalf("Quotas[1] = %+v", st.Quotas[1])
	}

	// Verify waiting -> confirm and unrestricted/disabled -> SandboxOn=false.
	stWait, _ := norm.Normalize([]byte(`{
		"thread": {
			"agent": {"state": "waiting"},
			"model": {"id": "o3", "provider": "openai", "service_tier": "flex"},
			"permissions": {"display_name": "Full Access", "type": "disabled"}
		}
	}`), nil)
	if stWait.Status.State != "confirm" {
		t.Fatalf("waiting state = %q, want confirm", stWait.Status.State)
	}
	if stWait.Model.DisplayName != "o3" || stWait.Model.RouteTag != "flex" || stWait.Model.FastMode {
		t.Fatalf("waiting model = %+v", stWait.Model)
	}
	if stWait.Env == nil || !stWait.Env.SandboxKnown || stWait.Env.SandboxOn {
		t.Fatalf("disabled permissions = %+v, want SandboxKnown=true SandboxOn=false", stWait.Env)
	}
}

func TestCodexMissingOptionalFieldsAndMalformedJSON(t *testing.T) {
	norm := codex.NewNormalizer()

	minimal, err := norm.Normalize([]byte(`{
		"app": {"cli_version": "0.174.0", "display_mode": "standard"},
		"account": {"rate_limits": []},
		"config": {"statusline_items": []},
		"thread": {
			"id": "thr-min",
			"name": null,
			"agent": {"state": "ready"},
			"model": {"display_name": "OR Model", "provider": "openrouter"},
			"workspace": {"cwd": "/tmp/or-proj"},
			"usage": {"context": {}}
		}
	}`), nil)
	if err != nil {
		t.Fatalf("minimal Normalize err: %v", err)
	}
	if minimal.Status.State != "ready" || minimal.Model.Provider != "openrouter" {
		t.Fatalf("minimal = %+v", minimal)
	}
	if minimal.Tokens != nil || minimal.Cost != nil || len(minimal.Quotas) != 0 {
		t.Fatalf("expected omitted optional metrics, got tokens=%+v cost=%+v quotas=%+v", minimal.Tokens, minimal.Cost, minimal.Quotas)
	}

	corrupt, err := norm.Normalize([]byte(`{"thread": {"model": {"display_name": "CutOff`), map[string]string{"PWD": "/tmp/fallback"})
	if err != nil {
		t.Fatalf("corrupt JSON must degrade without error, got %v", err)
	}
	if corrupt.HostID != "codex" || corrupt.Workspace.CWD != "/tmp/fallback" {
		t.Fatalf("corrupt fallback = %+v", corrupt)
	}

	// Missing used_tokens with used_percentage + context_window_size MUST NOT back-compute Used;
	// keep Used=0/UsedUnknown=true while preserving raw HostUsedPct=20.
	pctOnly, _ := norm.Normalize([]byte(`{
		"thread": {
			"usage": { "context": { "context_window_size": 200000, "used_percentage": 20 } }
		}
	}`), nil)
	if pctOnly.Context.Used != 0 || pctOnly.Context.HasHostUsed || !pctOnly.Context.UsedUnknown ||
		!pctOnly.Context.HasLimit || !pctOnly.Context.HasPct || pctOnly.Context.UsedPct != 20 ||
		!pctOnly.Context.HasHostUsedPct || pctOnly.Context.HostUsedPct != 20 {
		t.Fatalf("expected pct-only context without back-computed Used, got %+v", pctOnly.Context)
	}

	// Negative used_tokens MUST NOT set HasPct=true with 0%.
	negTok, _ := norm.Normalize([]byte(`{
		"thread": {
			"usage": { "context": { "context_window_size": 200000, "used_tokens": -5 } }
		}
	}`), nil)
	if negTok.Context.HasPct {
		t.Fatalf("negative used_tokens must not mark HasPct=true: %+v", negTok.Context)
	}
}

func TestCodexBuildQuotaBucketPopulatesResetAtUnixAndGatewayHost(t *testing.T) {
	now := time.Unix(1770000000, 0).UTC()
	norm := codex.NewNormalizerWithClock(func() time.Time { return now })

	raw := []byte(`{
		"account": {
			"rate_limits": [
				{
					"limit_id": "codex",
					"primary_limit": { "used_percent": 33.5, "window_minutes": 300, "resets_at": 1770003600 }
				}
			]
		},
		"thread": {
			"id": "thr-1",
			"usage": {
				"context": {
					"context_window_size": 400000,
					"used_tokens": 100000,
					"used_percentage": 25.0
				}
			}
		}
	}`)
	env := map[string]string{
		"OPENAI_BASE_URL": "https://user:secret@relay.example.com:8443/v1/chat?api_key=sk-123",
	}

	st, err := norm.Normalize(raw, env)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if len(st.Quotas) != 1 {
		t.Fatalf("expected 1 quota bucket, got %d", len(st.Quotas))
	}
	if st.Quotas[0].ResetAtUnix != 1770003600 {
		t.Fatalf("ResetAtUnix = %d, want 1770003600", st.Quotas[0].ResetAtUnix)
	}
	if st.Quotas[0].ResetSource != "absolute" {
		t.Fatalf("ResetSource = %q, want absolute", st.Quotas[0].ResetSource)
	}
	if st.GatewayHost != "relay.example.com" {
		t.Fatalf("GatewayHost = %q, want relay.example.com (stripped creds/path)", st.GatewayHost)
	}
	if st.Context.LimitSource != "host" || st.Context.PctSource != "host" {
		t.Fatalf("Context sources = (LimitSource=%q, PctSource=%q), want (host, host)", st.Context.LimitSource, st.Context.PctSource)
	}

	// Limit-only context (neither used_tokens nor used_percentage) -> UsedUnknown=true, HasPct=false.
	stUnknown, err := norm.Normalize([]byte(`{"thread":{"usage":{"context":{"context_window_size":200000}}}}`), nil)
	if err != nil {
		t.Fatalf("Normalize limit-only: %v", err)
	}
	if !stUnknown.Context.UsedUnknown || stUnknown.Context.HasPct || stUnknown.Context.Limit != 200000 {
		t.Fatalf("Codex limit-only context mismatch: %+v", stUnknown.Context)
	}

	// Explicit used_tokens=0 -> known zero (UsedUnknown=false, HasPct=true, UsedPct=0).
	stZero, err := norm.Normalize([]byte(`{"thread":{"usage":{"context":{"context_window_size":200000,"used_tokens":0}}}}`), nil)
	if err != nil {
		t.Fatalf("Normalize explicit zero: %v", err)
	}
	if stZero.Context.UsedUnknown || !stZero.Context.HasPct || stZero.Context.UsedPct != 0 || stZero.Context.Used != 0 {
		t.Fatalf("Codex explicit zero context mismatch: %+v", stZero.Context)
	}
}

func TestCodexDetectWidthAndRawCWD(t *testing.T) {
	norm := codex.NewNormalizer()

	for _, tc := range []struct {
		cols string
		want int
	}{
		{"1", 1}, {"2", 2}, {"8", 8}, {"16", 16},
	} {
		if got := norm.DetectWidth(nil, map[string]string{"COLUMNS": tc.cols}, 0); got != tc.want {
			t.Fatalf("DetectWidth(COLUMNS=%s) = %d, want %d", tc.cols, got, tc.want)
		}
	}
	if got := norm.DetectWidth(nil, nil, 0); got != 120 {
		t.Fatalf("DetectWidth(default) = %d, want 120", got)
	}

	// All 4 Codex CWD paths must preserve trailing space without TrimSpace.
	cases := []struct {
		name string
		raw  []byte
		env  map[string]string
	}{
		{
			name: "thread.workspace.cwd",
			raw:  []byte(`{"thread":{"workspace":{"cwd":"/tmp/repo "}}}`),
			env:  nil,
		},
		{
			name: "thread without workspace falls back to PWD",
			raw:  []byte(`{"thread":{"id":"t1"}}`),
			env:  map[string]string{"PWD": "/tmp/repo "},
		},
		{
			name: "no thread falls back to PWD",
			raw:  []byte(`{}`),
			env:  map[string]string{"PWD": "/tmp/repo "},
		},
		{
			name: "malformed JSON falls back to PWD",
			raw:  []byte(`{"thread": {`),
			env:  map[string]string{"PWD": "/tmp/repo "},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := norm.Normalize(tc.raw, tc.env)
			if err != nil {
				t.Fatalf("Normalize: %v", err)
			}
			if st.Workspace.CWD != "/tmp/repo " {
				t.Fatalf("Workspace.CWD = %q, want %q", st.Workspace.CWD, "/tmp/repo ")
			}
			if st.Workspace.ProjectName != "repo " {
				t.Fatalf("Workspace.ProjectName = %q, want %q", st.Workspace.ProjectName, "repo ")
			}
		})
	}
}
