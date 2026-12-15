package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestLifecycleOutputRedactionWhitespacePreservationDTOAndRepairMasking(t *testing.T) {
	// 1. MaskSecretsPreserveWhitespace preserves leading/trailing/consecutive spaces and SGR,
	// while stripping non-SGR control codes and masking secrets/emails/agy scopes.
	rawSGR := "  \x1b[38;2;122;162;247mBearer sk-secret123456\x1b[0m  alice@example.com  agy-0123456789ab \x1b[2J  "
	gotSGR := layout.MaskSecretsPreserveWhitespace(rawSGR)
	if !strings.HasPrefix(gotSGR, "  \x1b[38;2;122;162;247m") || !strings.HasSuffix(gotSGR, "  ") {
		t.Fatalf("MaskSecretsPreserveWhitespace altered outer whitespace or SGR: %q", gotSGR)
	}
	if strings.Contains(gotSGR, "sk-secret123456") || strings.Contains(gotSGR, "alice@example.com") || strings.Contains(gotSGR, "agy-0123456789ab") {
		t.Fatalf("MaskSecretsPreserveWhitespace leaked secret: %q", gotSGR)
	}
	if strings.Contains(gotSGR, "\x1b[2J") {
		t.Fatalf("MaskSecretsPreserveWhitespace failed to strip non-SGR CSI: %q", gotSGR)
	}

	// 2. RedactProfileForOutput clears secrets in customSegments and nested hostOverrides,
	// preserves theme.separator=" | " whitespace and >60-char legal paths, and does not mutate input.
	longLegalPath := "/Users/developer/workspace/organization/very-long-repository-name-exceeding-sixty-chars/sub"
	orig := config.Profile{
		Theme: config.ThemeSpec{
			Separator: " | ",
		},
		Metrics: config.MetricsConfig{
			Default: config.MetricDisplaySpec{
				BarFilled: " = ",
				BarEmpty:  " - ",
			},
			Modules: map[string]config.MetricDisplaySpec{
				"context": {
					BarFilled: " sk-modsecret99 ",
				},
			},
		},
		CustomSegments: map[string]config.CustomSegmentSpec{
			"probe": {
				Command: "curl -H 'Authorization: Bearer tok_abcdef12345' " + longLegalPath + " --token=sk-live987654 alice@example.com agy-0123456789ab",
				Label:   "  probe alice@example.com  ",
			},
		},
		HostOverrides: map[string]*config.Profile{
			"codex": {
				Theme: config.ThemeSpec{
					Separator: "  ::  ",
				},
				CustomSegments: map[string]config.CustomSegmentSpec{
					"nested": {
						Command: "echo sk-nested123456 bob@example.org agy-fedcba987654",
					},
				},
			},
		},
	}

	redacted := app.RedactProfileForOutput(orig)
	if redacted.Theme.Separator != " | " {
		t.Fatalf("theme.separator = %q, want %q", redacted.Theme.Separator, " | ")
	}
	if redacted.Metrics.Default.BarFilled != " = " || redacted.Metrics.Default.BarEmpty != " - " {
		t.Fatalf("bar glyphs trimmed: %+v", redacted.Metrics.Default)
	}
	if strings.Contains(redacted.Metrics.Modules["context"].BarFilled, "sk-modsecret99") {
		t.Fatalf("module barFilled leaked secret: %q", redacted.Metrics.Modules["context"].BarFilled)
	}
	if !strings.HasPrefix(redacted.Metrics.Modules["context"].BarFilled, " ") || !strings.HasSuffix(redacted.Metrics.Modules["context"].BarFilled, " ") {
		t.Fatalf("module barFilled lost outer spaces: %q", redacted.Metrics.Modules["context"].BarFilled)
	}
	probe := redacted.CustomSegments["probe"]
	if strings.Contains(probe.Command, "tok_abcdef12345") || strings.Contains(probe.Command, "sk-live987654") || strings.Contains(probe.Command, "alice@example.com") || strings.Contains(probe.Command, "agy-0123456789ab") {
		t.Fatalf("probe.Command leaked secret: %q", probe.Command)
	}
	if !strings.Contains(probe.Command, longLegalPath) {
		t.Fatalf("probe.Command truncated >60-char legal path: %q", probe.Command)
	}
	if !strings.HasPrefix(probe.Label, "  ") || !strings.HasSuffix(probe.Label, "  ") || strings.Contains(probe.Label, "alice@example.com") {
		t.Fatalf("probe.Label not whitespace-preserving redacted: %q", probe.Label)
	}
	nested := redacted.HostOverrides["codex"]
	if nested.Theme.Separator != "  ::  " {
		t.Fatalf("nested separator = %q, want %q", nested.Theme.Separator, "  ::  ")
	}
	if strings.Contains(nested.CustomSegments["nested"].Command, "sk-nested123456") || strings.Contains(nested.CustomSegments["nested"].Command, "bob@example.org") || strings.Contains(nested.CustomSegments["nested"].Command, "agy-fedcba987654") {
		t.Fatalf("nested customSegment leaked secret: %q", nested.CustomSegments["nested"].Command)
	}
	// Ensure original was NOT mutated.
	if !strings.Contains(orig.CustomSegments["probe"].Command, "sk-live987654") {
		t.Fatalf("RedactProfileForOutput mutated orig.CustomSegments")
	}
	if !strings.Contains(orig.HostOverrides["codex"].CustomSegments["nested"].Command, "sk-nested123456") {
		t.Fatalf("RedactProfileForOutput mutated orig.HostOverrides")
	}

	// 3. RedactRepairReport masks Actions[].Message and PostReport (including tokens, emails, Pi paths).
	repairIn := port.RepairReport{
		OK: false,
		Actions: []port.RepairAction{
			{
				ID:      "host.pi",
				Target:  "pi",
				Status:  "failed",
				Message: "failed to load /Users/alice@example.com/pi-pkg with token=sk-repairsecret123 and agy-0123456789ab",
			},
		},
		PostReport: port.DoctorReport{
			ConfigError: "invalid config for alice@example.com token=ghp_1234567890ab",
			Hosts: []port.HostCheck{
				{
					Host:          "pi",
					SettingsPath:  "/Users/alice@example.com/.pi/agent/settings.json",
					StatusMessage: "error Bearer secret_tok_999",
				},
			},
		},
	}
	repairOut := app.RedactRepairReport(repairIn)
	rawRepair, err := json.Marshal(repairOut)
	if err != nil {
		t.Fatal(err)
	}
	repairStr := string(rawRepair)
	for _, secret := range []string{"alice@example.com", "sk-repairsecret123", "agy-0123456789ab", "ghp_1234567890ab", "secret_tok_999"} {
		if strings.Contains(repairStr, secret) {
			t.Fatalf("RedactRepairReport leaked %q in %s", secret, repairStr)
		}
	}

	// 4. Normalized DTO serialization: exact keys, explicit false/[]/"" and zero null slices.
	mustMarshalMap := func(name string, v any) map[string]any {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
		return m
	}
	assertEmptySlice := func(name string, m map[string]any, key string) {
		t.Helper()
		val, ok := m[key]
		if !ok {
			t.Fatalf("%s missing key %q in %v", name, key, m)
		}
		arr, ok := val.([]any)
		if !ok || arr == nil || len(arr) != 0 {
			t.Fatalf("%s[%q] = %#v, want empty JSON array []", name, key, val)
		}
	}
	assertKeyExists := func(name string, m map[string]any, key string, want any) {
		t.Helper()
		val, ok := m[key]
		if !ok {
			t.Fatalf("%s missing key %q in %v", name, key, m)
		}
		if val != want {
			t.Fatalf("%s[%q] = %#v, want %#v", name, key, val, want)
		}
	}

	themeItem := mustMarshalMap("ThemeCatalogItem", port.ThemeCatalogItem{
		Name:   "default",
		Colors: config.ColorPalette{Model: "#7aa2f7"},
	})
	assertKeyExists("ThemeCatalogItem", themeItem, "capsule", false)
	colorsMap, ok := themeItem["colors"].(map[string]any)
	if !ok || colorsMap["model"] != "#7aa2f7" {
		t.Fatalf("ThemeCatalogItem.colors = %#v", themeItem["colors"])
	}

	mut := mustMarshalMap("ConfigMutationReport", port.ConfigMutationReport{Action: "undo", Scope: "global"})
	assertKeyExists("ConfigMutationReport", mut, "ok", false)
	assertKeyExists("ConfigMutationReport", mut, "newSha256", "")
	assertKeyExists("ConfigMutationReport", mut, "undoAvailable", false)

	initCfg := mustMarshalMap("InitConfigStatus", port.InitConfigStatus{})
	assertKeyExists("InitConfigStatus", initCfg, "rawSha256", "")
	assertKeyExists("InitConfigStatus", initCfg, "globalExists", false)

	initApply := mustMarshalMap("InitApplyReport", app.RedactInitApplyReport(port.InitApplyReport{}))
	assertEmptySlice("InitApplyReport", initApply, "conflictHosts")
	assertEmptySlice("InitApplyReport", initApply, "hosts")
	binMap, ok := initApply["binary"].(map[string]any)
	if !ok {
		t.Fatalf("InitApplyReport.binary missing")
	}
	assertKeyExists("InitApplyReport.binary", binMap, "stableExists", false)
	assertKeyExists("InitApplyReport.binary", binMap, "pathShadowed", false)

	initDetect := mustMarshalMap("InitDetectReport", app.RedactInitDetectReport(port.InitDetectReport{}))
	assertEmptySlice("InitDetectReport", initDetect, "hosts")
	assertEmptySlice("InitDetectReport", initDetect, "themes")
	assertEmptySlice("InitDetectReport", initDetect, "presets")
	assertEmptySlice("InitDetectReport", initDetect, "locales")
	assertEmptySlice("InitDetectReport", initDetect, "pathStyles")

	postCheck := mustMarshalMap("InitPostCheck", port.InitPostCheck{})
	assertKeyExists("InitPostCheck", postCheck, "smokeRenderOk", false)
	assertKeyExists("InitPostCheck", postCheck, "configValid", false)

	plan := mustMarshalMap("UninstallPlan", app.RedactUninstallPlan(port.UninstallPlan{
		Dependencies: []port.HostDependencySnapshot{{Host: "agy", ResolvedHooksTarget: "/tmp/hooks.json"}},
		JournalSummary: &port.UninstallJournal{
			RunID: "run-1",
			Steps: []port.UninstallJournalStep{{ID: "daemon.shutdown", DaemonInstanceID: "inst-1"}},
		},
	}))
	assertEmptySlice("UninstallPlan", plan, "blockingReasons")
	assertEmptySlice("UninstallPlan", plan, "steps")
	assertEmptySlice("UninstallPlan", plan, "manualFollowups")
	deps := plan["dependencies"].([]any)
	dep0 := deps[0].(map[string]any)
	assertKeyExists("HostDependencySnapshot", dep0, "resolvedHooksTarget", "/tmp/hooks.json")
	assertEmptySlice("HostDependencySnapshot", dep0, "boundBinaryPaths")
	assertEmptySlice("HostDependencySnapshot", dep0, "activeArtifacts")
	assertEmptySlice("HostDependencySnapshot", dep0, "pendingRestoreDigests")
	assertEmptySlice("HostDependencySnapshot", dep0, "observedPackageDigests")
	assertKeyExists("HostDependencySnapshot", dep0, "pluginEnabled", false)
	assertKeyExists("HostDependencySnapshot", dep0, "probeComplete", false)

	js := plan["journalSummary"].(map[string]any)
	jsteps := js["steps"].([]any)
	jstep0 := jsteps[0].(map[string]any)
	assertKeyExists("UninstallJournalStep", jstep0, "daemonInstanceId", "inst-1")
	assertEmptySlice("UninstallJournalStep", jstep0, "expectedRestoredSources")
	assertEmptySlice("UninstallJournalStep", jstep0, "affectedPaths")
	assertKeyExists("UninstallJournalStep", jstep0, "unresolvedFlushFailure", false)

	uninstRep := mustMarshalMap("UninstallReport", app.RedactUninstallReport(port.UninstallReport{RunID: "run-1"}))
	assertKeyExists("UninstallReport", uninstRep, "runId", "run-1")
	assertKeyExists("UninstallReport", uninstRep, "resumed", false)
	assertKeyExists("UninstallReport", uninstRep, "manualActionRequired", false)
	assertEmptySlice("UninstallReport", uninstRep, "steps")
	assertEmptySlice("UninstallReport", uninstRep, "manualFollowups")

	receipt := mustMarshalMap("DaemonShutdownReceipt", port.DaemonShutdownReceipt{
		InstanceID:        "inst-1",
		StageErrors:       []string{},
		PersistenceErrors: []string{},
	})
	assertKeyExists("DaemonShutdownReceipt", receipt, "instanceId", "inst-1")
	assertEmptySlice("DaemonShutdownReceipt", receipt, "stageErrors")
	assertEmptySlice("DaemonShutdownReceipt", receipt, "persistenceErrors")

	doc := mustMarshalMap("DoctorReport", app.RedactDoctorReport(port.DoctorReport{
		Hosts:  []port.HostCheck{{Host: "claude"}},
		Daemon: &port.DaemonCheck{SocketPath: "/tmp/d.sock"},
	}))
	assertEmptySlice("DoctorReport", doc, "securityWarnings")
	docHost0 := doc["hosts"].([]any)[0].(map[string]any)
	assertKeyExists("HostCheck", docHost0, "foreignOwner", false)
	assertKeyExists("HostCheck", docHost0, "hooksWired", false)
	assertKeyExists("HostCheck", docHost0, "wireStatePresent", false)
	assertKeyExists("HostCheck", docHost0, "wireStateDrift", false)
	docDaemon := doc["daemon"].(map[string]any)
	assertKeyExists("DaemonCheck", docDaemon, "staleSocket", false)
	assertKeyExists("DaemonCheck", docDaemon, "versionMismatch", false)

	emptyDoc := mustMarshalMap("DoctorReport(empty)", app.RedactDoctorReport(port.DoctorReport{}))
	assertEmptySlice("DoctorReport(empty)", emptyDoc, "hosts")
	assertEmptySlice("DoctorReport(empty)", emptyDoc, "securityWarnings")

	emptyRepair := mustMarshalMap("RepairReport(empty)", app.RedactRepairReport(port.RepairReport{}))
	assertEmptySlice("RepairReport(empty)", emptyRepair, "actions")

	wireRes := mustMarshalMap("WireResult", port.WireResult{Host: "claude"})
	assertKeyExists("WireResult", wireRes, "replaced", false)

	// Verify ConflictDigest is never serialized in HostWireStatus.
	hws := mustMarshalMap("HostWireStatus", port.HostWireStatus{Host: "claude", ConflictDigest: "secret-digest"})
	if _, exists := hws["conflictDigest"]; exists {
		t.Fatalf("HostWireStatus leaked conflictDigest")
	}
	if _, exists := hws["ConflictDigest"]; exists {
		t.Fatalf("HostWireStatus leaked ConflictDigest")
	}
	assertKeyExists("HostWireStatus", hws, "hooksWired", false)
	assertKeyExists("HostWireStatus", hws, "wireStatePresent", false)
	assertKeyExists("HostWireStatus", hws, "wireStateDrift", false)
}
