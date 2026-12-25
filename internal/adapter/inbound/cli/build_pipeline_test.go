package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildRenderPipeline_DisablesBackgroundTriggersUnderGoTest(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
	}

	// Default buildRenderPipeline under `go test` sees *.test / *.test.exe and MUST disable both triggers.
	p := buildRenderPipeline(env, "claude", false)
	if !p.syncTrigger.Disabled() {
		t.Fatal("buildRenderPipeline must disable syncTrigger when running under go test binary")
	}
	if !p.updateTrigger.Disabled() {
		t.Fatal("buildRenderPipeline must disable updateTrigger when running under go test binary")
	}

	// Explicit override enables both triggers bound to the verified regular file.
	fakeBin := filepath.Join(tmp, "agent-hud")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	pWithOverride := buildRenderPipeline(env, "claude", false, fakeBin)
	if pWithOverride.syncTrigger.Disabled() {
		t.Fatal("explicit trustedExeOverride should enable syncTrigger")
	}
	if pWithOverride.updateTrigger.Disabled() {
		t.Fatal("explicit trustedExeOverride should enable updateTrigger")
	}
}
