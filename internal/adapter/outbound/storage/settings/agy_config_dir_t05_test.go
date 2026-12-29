package settings_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/agydb"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestAgyCLIConfigDirSharedPrecedenceAcrossAllFourConsumers(t *testing.T) {
	base := t.TempDir()
	dir1 := filepath.Join(base, "antigravity-cli-dir")
	dir2 := filepath.Join(base, "agy-cfg-dir")
	geminiHome := filepath.Join(base, "gemini-home")
	dir3 := filepath.Join(geminiHome, ".gemini", "antigravity-cli")
	homeDir := filepath.Join(base, "user-home")
	dir4 := filepath.Join(homeDir, ".gemini", "antigravity-cli")

	const convID = "conv-shared-root-1"
	for _, root := range []string{dir1, dir2, dir3, dir4} {
		txDir := filepath.Join(root, "brain", convID, ".system_generated", "logs")
		convDir := filepath.Join(root, "conversations")
		if err := os.MkdirAll(txDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(convDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(txDir, "transcript.jsonl"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "ANTIGRAVITY_CLI_CONFIG_DIR_wins_over_all",
			env: map[string]string{
				"ANTIGRAVITY_CLI_CONFIG_DIR": dir1,
				"AGY_CONFIG_DIR":             dir2,
				"GEMINI_CLI_HOME":            geminiHome,
				"HOME":                       homeDir,
			},
			want: dir1,
		},
		{
			name: "AGY_CONFIG_DIR_wins_over_GEMINI_CLI_HOME_and_HOME",
			env: map[string]string{
				"AGY_CONFIG_DIR":  dir2,
				"GEMINI_CLI_HOME": geminiHome,
				"HOME":            homeDir,
			},
			want: dir2,
		},
		{
			name: "GEMINI_CLI_HOME_wins_over_HOME",
			env: map[string]string{
				"GEMINI_CLI_HOME": geminiHome,
				"HOME":            homeDir,
			},
			want: dir3,
		},
		{
			name: "HOME_fallback",
			env: map[string]string{
				"HOME": homeDir,
			},
			want: dir4,
		},
		{
			name: "relative_override_fails_closed_across_all_consumers",
			env: map[string]string{
				"GEMINI_CLI_HOME": "relative/gemini",
				"HOME":            homeDir,
			},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. paths.AgyCLIConfigDir (shared root resolver)
			gotPath := paths.AgyCLIConfigDir(tc.env)
			if gotPath != tc.want {
				t.Fatalf("paths.AgyCLIConfigDir = %q, want %q", gotPath, tc.want)
			}

			// 2. settings.JSONSettingsStore
			stStore := settings.NewJSONSettingsStore(settings.WithEnv(tc.env))
			wireStatus, err := stStore.Inspect("agy")
			if tc.want == "" {
				if err == nil {
					t.Fatalf("settings.Inspect('agy') should fail closed for relative override, got %+v", wireStatus)
				}
			} else {
				if err != nil {
					t.Fatalf("settings.Inspect('agy'): %v", err)
				}
				wantSettings := filepath.Join(tc.want, "settings.json")
				if wireStatus.SettingsPath != wantSettings {
					t.Fatalf("settings.SettingsPath = %q, want %q", wireStatus.SettingsPath, wantSettings)
				}
			}

			// 3. transcript.Collector
			trCol := transcript.NewCollector(cache.NewFileCache(t.TempDir()), transcript.WithEnv(tc.env))
			gotTx := trCol.ResolvePath(&hud.CanonicalState{
				HostID:    "agy",
				Workspace: hud.WorkspaceInfo{SessionID: convID},
			})
			if tc.want == "" {
				if gotTx != "" {
					t.Fatalf("transcript.ResolvePath must fail closed, got %q", gotTx)
				}
			} else {
				wantTx := filepath.Join(tc.want, "brain", convID, ".system_generated", "logs", "transcript.jsonl")
				if gotTx != wantTx {
					t.Fatalf("transcript.ResolvePath = %q, want %q", gotTx, wantTx)
				}
			}

			// 4. agydb.Collector SWRDomainKey agrees with canonical conv root
			dbCol := agydb.NewCollector(cache.NewFileCache(t.TempDir()), agydb.WithEnv(tc.env))
			key := dbCol.SWRDomainKey(&hud.CanonicalState{
				HostID:    "agy",
				Workspace: hud.WorkspaceInfo{ConversationID: convID},
			})
			if tc.want == "" {
				if key != "" {
					t.Fatalf("agydb.SWRDomainKey must fail closed, got %q", key)
				}
			} else {
				if key == "" {
					t.Fatalf("agydb.SWRDomainKey unexpectedly empty for %q", tc.want)
				}
				// Also verify FastChangeSignature runs against the resolved dir without erroring on unrelated root.
				sig := dbCol.ChangeSignature(context.Background(), &hud.CanonicalState{
					HostID:    "agy",
					Workspace: hud.WorkspaceInfo{ConversationID: convID},
				})
				if sig.Status != port.ChangeSigAbsent {
					t.Fatalf("expected ChangeSigAbsent when no db exists yet, got %+v", sig)
				}
			}
		})
	}
}
