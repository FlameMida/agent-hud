package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

func isolatedConfigEnv(t *testing.T) (env map[string]string, cfgDir, wsDir string) {
	t.Helper()
	tmp := t.TempDir()
	cfgHome := filepath.Join(tmp, "cfg")
	cfgDir = filepath.Join(cfgHome, "agent-hud")
	wsDir = filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	env = map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": cfgHome,
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
		"PWD":             wsDir,
		"COLUMNS":         "120",
	}
	return env, cfgDir, wsDir
}

func TestCLIConfigApplyAtomicOptimisticLockCrossHostRedactionAndConflict(t *testing.T) {
	ctx := context.Background()
	env, cfgDir, _ := isolatedConfigEnv(t)
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	initial := `// user-header-comment
{
  "preset": "full",
  "thresholds": {
    "context": { "warn": 70, "critical": 85 }
  },
  "customSegments": {
    "secretProbe": {
      "command": "curl -H 'Authorization: Bearer sk-verysecret12345' https://api.test?api_key=mysecret alice@example.com",
      "label": "  probe  "
    }
  },
  "hostOverrides": {
    "codex": {
      "theme": { "name": "capsule" }
    }
  }
}
`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. config inspect --json returns rawSha256=S1 and zero secret leak.
	var out, errBuf bytes.Buffer
	code := cli.Run(ctx, []string{"config", "inspect", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("config inspect exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), "sk-verysecret12345") || strings.Contains(out.String(), "mysecret") || strings.Contains(out.String(), "alice@example.com") {
		t.Fatalf("config inspect leaked secret:\n%s", out.String())
	}
	var insp port.ConfigInspectReport
	if err := json.Unmarshal(out.Bytes(), &insp); err != nil {
		t.Fatalf("unmarshal inspect: %v", err)
	}
	s1 := insp.RawSHA256
	if s1 == "" || !insp.OK || !insp.Valid {
		t.Fatalf("unexpected inspect report: %+v", insp)
	}

	// 2. Atomic set+unset with S1 -> exit 0, newSha256 != S1, preserves comments, zero secret leak.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{
		"config", "apply",
		"--expected-sha256", s1,
		"--set", "theme.name=nord",
		"--set", "layout.paddingLeft=3",
		"--unset", "hostOverrides.codex.theme.name",
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("config apply exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if strings.Contains(out.String(), "sk-verysecret12345") || strings.Contains(out.String(), "mysecret") || strings.Contains(out.String(), "alice@example.com") {
		t.Fatalf("config apply leaked secret:\n%s", out.String())
	}
	var patchRes port.ConfigPatchResult
	if err := json.Unmarshal(out.Bytes(), &patchRes); err != nil {
		t.Fatalf("unmarshal patch result: %v", err)
	}
	if !patchRes.OK || !patchRes.Changed || patchRes.NewSHA256 == s1 || !patchRes.UndoAvailable {
		t.Fatalf("unexpected patch result: %+v", patchRes)
	}
	onDisk, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(onDisk), "// user-header-comment") {
		t.Fatalf("comment lost in config.jsonc:\n%s", string(onDisk))
	}

	// 3. Reusing stale S1 -> exit 1, errorCode="config_conflict".
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{
		"config", "apply",
		"--expected-sha256", s1,
		"--set", "theme.name=capsule",
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 1 {
		t.Fatalf("stale SHA exit=%d, want 1 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var errEnv map[string]any
	if err := json.Unmarshal(out.Bytes(), &errEnv); err != nil {
		t.Fatalf("unmarshal conflict error: %v (%s)", err, out.String())
	}
	if errEnv["ok"] != false || errEnv["errorCode"] != "config_conflict" {
		t.Fatalf("unexpected conflict envelope: %v", errEnv)
	}

	// 4. No-op patch does not overwrite undo backup.
	undoPath := filepath.Join(cfgDir, "config.undo.jsonc")
	undoBefore, _ := os.ReadFile(undoPath)
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{
		"config", "apply",
		"--expected-sha256", patchRes.NewSHA256,
		"--set", "theme.name=nord",
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("no-op apply exit=%d stdout=%s", code, out.String())
	}
	var noopRes port.ConfigPatchResult
	_ = json.Unmarshal(out.Bytes(), &noopRes)
	if noopRes.Changed {
		t.Fatalf("expected no-op Changed=false")
	}
	undoAfter, _ := os.ReadFile(undoPath)
	if string(undoAfter) != string(undoBefore) {
		t.Fatalf("no-op apply modified undo backup")
	}

	// 5. Cross-host inherited threshold conflict (warn=70 + hostOverrides.codex.critical=65) -> exit 2, zero write.
	diskBefore, _ := os.ReadFile(cfgPath)
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{
		"config", "apply",
		"--set", "hostOverrides.codex.thresholds.context.critical=65",
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 2 {
		t.Fatalf("cross-host threshold conflict exit=%d, want 2 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	diskAfter, _ := os.ReadFile(cfgPath)
	if string(diskAfter) != string(diskBefore) {
		t.Fatalf("invalid cross-host patch modified disk")
	}
}

func TestCLIConfigApplyNativeJSONCoercionStdinExactBoundsAndInvalidCases(t *testing.T) {
	ctx := context.Background()

	negCases := []struct {
		name      string
		args      []string
		stdin     string
		wantCodes []string
	}{
		{
			name:      "project_customSegments",
			args:      []string{"config", "apply", "--project", "--patch-json", `{"set":{"customSegments.bad.command":"echo hi"}}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "inexact_float_for_int",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"layout.paddingLeft":3.5}}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "unknown_top_level_key",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"theme.name":"nord"},"extra":1}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "duplicate_json_keys",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"theme.name":"nord","theme.name":"capsule"}}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "path_aliases",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"layout.paddingLeft":2,"/layout/paddingLeft":3}}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "valid_parent_child_overlap",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"layout.path.style":"fish"},"unset":["layout.path"]}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "recursive_null_value",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"theme.name":null}}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "null_element_in_array",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"layout.narrow.hideSegments":["session",null]}}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "json_object_value",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"layout.path":{"style":"fish"}}}`, "--json"},
			wantCodes: []string{"validation_error"},
		},
		{
			name:      "mixed_patch_json_and_set",
			args:      []string{"config", "apply", "--patch-json", `{"set":{"theme.name":"nord"}}`, "--set", "theme.icons=ascii", "--json"},
			wantCodes: []string{"invalid_args"},
		},
		{
			name:      "patch_stdin_262145_bytes_exceeds_limit",
			args:      []string{"config", "apply", "--patch-stdin", "--json"},
			stdin:     `{"set":{"theme.name":"nord"}}` + strings.Repeat(" ", 262145-len(`{"set":{"theme.name":"nord"}}`)),
			wantCodes: []string{"validation_error", "invalid_args"},
		},
	}

	for _, tc := range negCases {
		t.Run(tc.name, func(t *testing.T) {
			env, cfgDir, wsDir := isolatedConfigEnv(t)
			var out, errBuf bytes.Buffer
			var r io.Reader
			if tc.stdin != "" {
				r = strings.NewReader(tc.stdin)
			}
			args := append([]string(nil), tc.args...)
			if strings.Contains(strings.Join(args, " "), "--project") {
				args = append(args, "--cwd", wsDir)
			}
			code := cli.Run(ctx, args, r, &out, &errBuf, env)
			if code != 2 {
				t.Fatalf("%s exit=%d, want 2 (stdout=%s stderr=%s)", tc.name, code, out.String(), errBuf.String())
			}
			var envObj map[string]any
			if err := json.Unmarshal(out.Bytes(), &envObj); err != nil {
				t.Fatalf("%s invalid error JSON: %v (%q)", tc.name, err, out.String())
			}
			if envObj["ok"] != false {
				t.Fatalf("%s expected ok=false: %v", tc.name, envObj)
			}
			gotCode, _ := envObj["errorCode"].(string)
			matched := false
			for _, wc := range tc.wantCodes {
				if gotCode == wc {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("%s errorCode=%q, want one of %v", tc.name, gotCode, tc.wantCodes)
			}
			if _, err := os.Stat(filepath.Join(cfgDir, "config.jsonc")); !os.IsNotExist(err) {
				t.Fatalf("%s unexpectedly wrote global config", tc.name)
			}
			if _, err := os.Stat(filepath.Join(wsDir, ".agent-hud.jsonc")); !os.IsNotExist(err) {
				t.Fatalf("%s unexpectedly wrote workspace config", tc.name)
			}
		})
	}

	// Positive cases: native bool/array/1.0/2.4e1, exact 262144-byte stdin, and --dry-run zero files/locks.
	t.Run("native_coercion_and_exact_262144_stdin", func(t *testing.T) {
		env, cfgDir, _ := isolatedConfigEnv(t)
		payload := `{"set":{"cost.showDaily":false,"layout.narrow.hideSegments":["environment","session"],"layout.paddingLeft":1.0,"layout.path.maxLength":2.4e1}}`
		padded := payload + strings.Repeat(" ", 262144-len(payload))
		if len(padded) != 262144 {
			t.Fatalf("padded len = %d", len(padded))
		}
		var out, errBuf bytes.Buffer
		code := cli.Run(ctx, []string{"config", "apply", "--patch-stdin", "--json"}, strings.NewReader(padded), &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("exact 262144-byte stdin exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		store := jsonc.NewStore(cfgDir)
		ed, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatal(err)
		}
		if ed.Profile.Layout.PaddingLeft == nil || *ed.Profile.Layout.PaddingLeft != 1 {
			t.Fatalf("paddingLeft = %v, want 1", ed.Profile.Layout.PaddingLeft)
		}
		if ed.Profile.Layout.Path.MaxLength == nil || *ed.Profile.Layout.Path.MaxLength != 24 {
			t.Fatalf("maxLength = %v, want 24", ed.Profile.Layout.Path.MaxLength)
		}
		if ed.Profile.Cost.ShowDaily == nil || *ed.Profile.Cost.ShowDaily != false {
			t.Fatalf("showDaily = %v, want false", ed.Profile.Cost.ShowDaily)
		}
		if len(ed.Profile.Layout.Narrow.HideSegments) != 2 {
			t.Fatalf("hideSegments = %v, want 2 entries", ed.Profile.Layout.Narrow.HideSegments)
		}
	})

	t.Run("dry_run_zero_files_and_locks", func(t *testing.T) {
		env, cfgDir, wsDir := isolatedConfigEnv(t)
		var out, errBuf bytes.Buffer
		code := cli.Run(ctx, []string{
			"config", "apply",
			"--project", "--cwd", wsDir,
			"--patch-json", `{"set":{"theme.name":"capsule"}}`,
			"--dry-run", "--json",
		}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("dry-run exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var res port.ConfigPatchResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if !res.OK || !res.DryRun || res.EffectiveProfile == nil || res.EffectiveProfile.Theme.Name != "capsule" {
			t.Fatalf("unexpected dry-run result: %+v", res)
		}
		if _, err := os.Stat(cfgDir); !os.IsNotExist(err) {
			t.Fatalf("dry-run created config dir")
		}
		entries, _ := os.ReadDir(wsDir)
		if len(entries) != 0 {
			t.Fatalf("dry-run created files in wsDir: %v", entries)
		}
	})
}

func TestCLIConfigInspectCorruptAndUndoResetJSONReports(t *testing.T) {
	ctx := context.Background()

	// 1. Valid config -> apply -> undo --json -> reset --json (assert exact ConfigMutationReport JSON keys).
	env, _, _ := isolatedConfigEnv(t)
	var out, errBuf bytes.Buffer
	if code := cli.Run(ctx, []string{"config", "apply", "--set", "preset=compact", "--json"}, nil, &out, &errBuf, env); code != 0 {
		t.Fatalf("initial apply exit=%d stdout=%s", code, out.String())
	}
	out.Reset()
	if code := cli.Run(ctx, []string{"config", "apply", "--set", "preset=minimal", "--json"}, nil, &out, &errBuf, env); code != 0 {
		t.Fatalf("second apply exit=%d stdout=%s", code, out.String())
	}

	for _, action := range []string{"undo", "reset"} {
		out.Reset()
		errBuf.Reset()
		code := cli.Run(ctx, []string{"config", action, "--json"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("config %s --json exit=%d stdout=%s stderr=%s", action, code, out.String(), errBuf.String())
		}
		var m map[string]any
		if err := json.Unmarshal(out.Bytes(), &m); err != nil {
			t.Fatalf("unmarshal %s JSON: %v (%s)", action, err, out.String())
		}
		if m["ok"] != true || m["action"] != action || m["scope"] != "global" {
			t.Fatalf("unexpected %s report: %v", action, m)
		}
		for _, k := range []string{"path", "newSha256", "undoAvailable"} {
			if _, ok := m[k]; !ok {
				t.Fatalf("config %s --json missing key %q: %v", action, k, m)
			}
		}
	}

	// 2. Corrupt config with no undo -> inspect --json exits 2 with explicit fields; undo --json exits 2 no_undo_backup.
	env2, cfgDir2, _ := isolatedConfigEnv(t)
	if err := os.MkdirAll(cfgDir2, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir2, "config.jsonc"), []byte(`{ "preset": "full", CORRUPT`), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code := cli.Run(ctx, []string{"config", "inspect", "--json"}, nil, &out, &errBuf, env2)
	if code != 2 {
		t.Fatalf("corrupt inspect exit=%d, want 2 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var inspMap map[string]any
	if err := json.Unmarshal(out.Bytes(), &inspMap); err != nil {
		t.Fatalf("unmarshal corrupt inspect: %v (%s)", err, out.String())
	}
	if inspMap["ok"] != false || inspMap["valid"] != false || inspMap["errorCode"] != "corrupt_config" || inspMap["hasUndo"] != false {
		t.Fatalf("unexpected corrupt inspect map: %v", inspMap)
	}
	if sha, ok := inspMap["rawSha256"].(string); !ok || sha == "" {
		t.Fatalf("corrupt inspect missing rawSha256: %v", inspMap)
	}
	if hok, ok := inspMap["hostOverrideKeys"].([]any); !ok || hok == nil || len(hok) != 0 {
		t.Fatalf("corrupt inspect hostOverrideKeys = %#v, want []", inspMap["hostOverrideKeys"])
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{"config", "undo", "--json"}, nil, &out, &errBuf, env2)
	if code != 2 {
		t.Fatalf("undo without backup exit=%d, want 2 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var noUndo map[string]any
	if err := json.Unmarshal(out.Bytes(), &noUndo); err != nil {
		t.Fatalf("unmarshal no-undo error: %v (%s)", err, out.String())
	}
	if noUndo["ok"] != false || noUndo["errorCode"] != "no_undo_backup" {
		t.Fatalf("unexpected no-undo envelope: %v", noUndo)
	}
}

func TestCLIConfigThemesAndPreviewPreservesSeparatorWhitespaceANSIAndMasksExternalLocale(t *testing.T) {
	ctx := context.Background()
	env, cfgDir, wsDir := isolatedConfigEnv(t)
	if err := os.MkdirAll(filepath.Join(cfgDir, "locales"), 0o700); err != nil {
		t.Fatal(err)
	}

	globalCfg := `{
  "locale": "zh-CN",
  "hudLocale": "zh-CN",
  "theme": {
    "name": "nord",
    "separator": " | "
  },
  "cost": {
    "enabled": true
  },
  "layout": {
    "rows": [
      { "left": ["status", "model", "cache", "custom:probe"], "right": ["cost"] }
    ]
  },
  "customSegments": {
    "probe": {
      "command": "echo sk-configsecret123",
      "label": "  tag sk-labelsecret456  "
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(globalCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	wsCfg := `{"layout":{"paddingLeft":2}}` + "\n"
	if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(wsCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	extLocale := `{"hud.cache": "缓存 sk-localesecret789 alice@example.com"}`
	if err := os.WriteFile(filepath.Join(cfgDir, "locales", "zh-CN.json"), []byte(extLocale), 0o600); err != nil {
		t.Fatal(err)
	}

	// (a) config themes --json returns 6 themes with valid colors.
	var out, errBuf bytes.Buffer
	code := cli.Run(ctx, []string{"config", "themes", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("config themes exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var catalog port.ThemeCatalogReport
	if err := json.Unmarshal(out.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if !catalog.OK || len(catalog.Themes) != 6 {
		t.Fatalf("expected 6 themes, got %+v", catalog)
	}
	for _, th := range catalog.Themes {
		if th.Name == "" || th.Colors.Model == "" {
			t.Fatalf("invalid theme catalog item: %+v", th)
		}
	}

	// (b) ANSI preview preserves SGR, preserves " | " spaces, masks config & external locale secrets.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{
		"config", "preview",
		"--project", "--cwd", wsDir,
		"--host", "claude",
		"--format", "ansi",
		"--set", "theme.name=tokyo-night",
		"--width", "120",
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("config preview ansi exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var ansiRep port.ConfigPreviewReport
	if err := json.Unmarshal(out.Bytes(), &ansiRep); err != nil {
		t.Fatalf("unmarshal ansi preview: %v (%s)", err, out.String())
	}
	if !ansiRep.OK || !strings.Contains(ansiRep.Output, "\x1b[") {
		t.Fatalf("expected ANSI SGR in preview output: %+v", ansiRep)
	}
	joinedPlain := strings.Join(ansiRep.PlainLines, "\n")
	if !strings.Contains(joinedPlain, " | ") {
		t.Fatalf("separator whitespace ' | ' lost in plainLines: %q", joinedPlain)
	}
	if strings.Contains(joinedPlain, "\x1b[") {
		t.Fatalf("SGR leaked into plainLines: %q", joinedPlain)
	}
	for _, secret := range []string{"sk-configsecret123", "sk-labelsecret456", "sk-localesecret789", "alice@example.com"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("ANSI preview leaked secret %q: %s", secret, out.String())
		}
	}

	// (c) UiTree preview keeps zh-CN baseline, valid UiTree JSON, and readable plainLines.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{
		"config", "preview",
		"--project", "--cwd", wsDir,
		"--host", "codex",
		"--format", "uitree",
		"--set", "theme.name=tokyo-night",
		"--width", "120",
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("config preview uitree exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var uiRep port.ConfigPreviewReport
	if err := json.Unmarshal(out.Bytes(), &uiRep); err != nil {
		t.Fatalf("unmarshal uitree preview: %v", err)
	}
	var parsedTree any
	if err := json.Unmarshal([]byte(uiRep.Output), &parsedTree); err != nil || parsedTree == nil {
		t.Fatalf("uitree output is not valid non-null JSON: %v (%s)", err, uiRep.Output)
	}
	uiPlain := strings.Join(uiRep.PlainLines, "\n")
	if !strings.Contains(uiPlain, "缓存") || !strings.Contains(uiPlain, "今日") {
		t.Fatalf("uitree preview lost zh-CN baseline in plainLines: %q", uiPlain)
	}
	for _, secret := range []string{"sk-configsecret123", "sk-labelsecret456", "sk-localesecret789", "alice@example.com"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("uitree preview leaked secret %q", secret)
		}
	}

	// (d) Valid empty frame "null" -> plainLines serializes as [].
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{
		"config", "preview",
		"--host", "codex",
		"--format", "uitree",
		"--set", `layout.rows=[["custom:nonexistent"]]`,
		"--width", "120",
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("empty uitree preview exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var emptyMap map[string]any
	if err := json.Unmarshal(out.Bytes(), &emptyMap); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(emptyMap["output"].(string)) != "null" {
		t.Fatalf("expected 'null' empty uitree output, got %q", emptyMap["output"])
	}
	if pl, ok := emptyMap["plainLines"].([]any); !ok || pl == nil || len(pl) != 0 {
		t.Fatalf("empty uitree plainLines = %#v, want []", emptyMap["plainLines"])
	}

	// Verify disk configs remain completely unmodified.
	afterGlobal, _ := os.ReadFile(filepath.Join(cfgDir, "config.jsonc"))
	if string(afterGlobal) != globalCfg {
		t.Fatalf("preview modified global config.jsonc")
	}
	afterWS, _ := os.ReadFile(filepath.Join(wsDir, ".agent-hud.jsonc"))
	if string(afterWS) != wsCfg {
		t.Fatalf("preview modified workspace .agent-hud.jsonc")
	}
}

func TestCLINonTTYSetupConfigPreservedWithHeadlessInspect(t *testing.T) {
	ctx := context.Background()
	env, cfgDir, _ := isolatedConfigEnv(t)
	cfgStore := jsonc.NewStore(cfgDir)
	var wizCalls, stuCalls atomic.Int32
	runner := cli.NewRunner(cli.Deps{
		Config:      app.NewConfigService(cfgStore),
		ConfigStore: cfgStore,
		IsTTY:       func(_ io.Reader, _ io.Writer) bool { return false },
		RunWizard: func(_ context.Context, _ tui.Deps, _ tui.WizardOptions, _ io.Reader, _ io.Writer) (tui.WizardResult, error) {
			wizCalls.Add(1)
			return tui.WizardResult{}, nil
		},
		RunStudio: func(_ context.Context, _ tui.Deps, _ tui.StudioOptions, _ io.Reader, _ io.Writer) (bool, error) {
			stuCalls.Add(1)
			return false, nil
		},
	})

	for _, tc := range []struct {
		args     []string
		wantHint string
	}{
		{[]string{"setup"}, "init"},
		{[]string{"config"}, "config inspect"},
		{[]string{"config", "--wizard"}, "config inspect"},
	} {
		var out, errBuf bytes.Buffer
		code := runner.Run(ctx, tc.args, strings.NewReader(""), &out, &errBuf, env)
		if code != 2 {
			t.Fatalf("non-TTY %v exit=%d, want 2", tc.args, code)
		}
		if !strings.Contains(errBuf.String(), tc.wantHint) {
			t.Fatalf("non-TTY %v stderr=%q, want hint %q", tc.args, errBuf.String(), tc.wantHint)
		}
	}
	if wizCalls.Load() != 0 || stuCalls.Load() != 0 {
		t.Fatalf("TUI launched in non-TTY")
	}
	if _, err := os.Stat(cfgDir); !os.IsNotExist(err) {
		t.Fatalf("non-TTY interactive commands wrote to disk")
	}

	var out, errBuf bytes.Buffer
	code := runner.Run(ctx, []string{"config", "inspect", "--json"}, strings.NewReader(""), &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("non-TTY config inspect --json exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var rep port.ConfigInspectReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || !rep.OK {
		t.Fatalf("invalid inspect JSON: err=%v rep=%+v", err, rep)
	}
}

func TestCLIConfigApply_UpdatePatchJSONNativeIntStringRejectAndHostOverride(t *testing.T) {
	ctx := context.Background()
	env, _, _ := isolatedConfigEnv(t)

	// 1. Native JSON integer succeeds and config inspect reads back 48.
	var out, errBuf bytes.Buffer
	code := cli.Run(ctx, []string{
		"config", "apply",
		"--patch-json", `{"set":{"update.checkIntervalHours":48,"update.mode":"notify"}}`,
		"--json",
	}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("valid update patch-json exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{"config", "inspect", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("config inspect exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	var insp port.ConfigInspectReport
	if err := json.Unmarshal(out.Bytes(), &insp); err != nil {
		t.Fatal(err)
	}
	if insp.EffectiveProfile.UpdateModeValue() != "notify" || insp.EffectiveProfile.UpdateCheckIntervalHoursValue() != 48 {
		t.Fatalf("inspect read back (%q, %d), want (notify, 48)",
			insp.EffectiveProfile.UpdateModeValue(), insp.EffectiveProfile.UpdateCheckIntervalHoursValue())
	}

	// 2. Reject JSON string "48", float 48.5, out-of-range 0 / 169, and hostOverrides.claude.update.mode.
	badPatches := []string{
		`{"set":{"update.checkIntervalHours":"48"}}`,
		`{"set":{"update.checkIntervalHours":48.5}}`,
		`{"set":{"update.checkIntervalHours":0}}`,
		`{"set":{"update.checkIntervalHours":169}}`,
		`{"set":{"hostOverrides.claude.update.mode":"off"}}`,
	}
	for _, patch := range badPatches {
		out.Reset()
		errBuf.Reset()
		c := cli.Run(ctx, []string{"config", "apply", "--patch-json", patch, "--json"}, nil, &out, &errBuf, env)
		if c != 2 {
			t.Fatalf("bad patch %s exit=%d, want 2 (stdout=%s stderr=%s)", patch, c, out.String(), errBuf.String())
		}
	}

	// 3. Regular CLI --set update.checkIntervalHours=72 remains compatible.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(ctx, []string{"config", "apply", "--set", "update.checkIntervalHours=72", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("CLI --set update.checkIntervalHours=72 exit=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
}
