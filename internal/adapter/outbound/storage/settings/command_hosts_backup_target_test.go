package settings_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// commandHostConfigEnvVar is, per file-based host, the environment variable that relocates the
// host's settings directory. Two values of it under one HOME make one host read two settings
// files — and share one data directory, where the backups live.
var commandHostConfigEnvVar = map[string]string{
	"kimi":    "KIMI_CODE_HOME",
	"qwen":    "QWEN_HOME",
	"cursor":  "CURSOR_CONFIG_DIR",
	"grok":    "GROK_HOME",
	"copilot": "COPILOT_HOME",
	"claude":  "CLAUDE_CONFIG_DIR",
	"agy":     "AGY_CONFIG_DIR",
}

// settingsFilesHosts are the hosts whose status line is one settings file under a relocatable
// directory: the five command hosts and the two built-in JSON hosts.
var settingsFilesHosts = []string{"kimi", "qwen", "cursor", "grok", "copilot", "claude", "agy"}

// foreignDocForDir returns, for host, a settings document owned by a third-party status-line tool
// whose command carries label, so that two documents of the same host are told apart by content.
func foreignDocForDir(host, label string) string {
	cmd := "/usr/local/bin/other-hud-" + label
	switch host {
	case "kimi":
		return "# Kimi TUI\n[status_line]\ncommand = \"" + cmd + "\"\nitems = [\"model-" + label + "\"]\n"
	case "qwen":
		return "{\n  \"theme\": \"" + label + "\",\n  \"ui\": {\n    \"statusLine\": { \"type\": \"command\", \"command\": \"" + cmd + "\" },\n    \"showTips\": false\n  }\n}\n"
	case "cursor":
		return "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + cmd + "\", \"padding\": 2 },\n  \"notifications\": { \"label\": \"" + label + "\" }\n}\n"
	case "grok":
		return "# Grok Build " + label + "\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + cmd + "\"\n\n[ui]\ntheme = \"" + label + "\"\n"
	case "copilot":
		return "// Copilot CLI settings " + label + "\n{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + cmd + "\" },\n  \"enableAutoUpdate\": true\n}\n"
	case "claude":
		return "{\n  \"theme\": \"" + label + "\",\n  \"statusLine\": {\n    \"type\": \"command\",\n    \"command\": \"" + cmd + "\"\n  }\n}\n"
	case "agy":
		return "{\"statusLine\":{\"command\":\"" + cmd + "\",\"enabled\":true,\"label\":\"" + label + "\"}}\n"
	}
	return ""
}

// foreignCmdForDir returns the third-party command foreignDocForDir spells for host and label.
func foreignCmdForDir(host, label string) string {
	return "/usr/local/bin/other-hud-" + label
}

// dirSettingsPath returns the settings file of host when its config directory is dir.
func dirSettingsPath(host, dir string) string {
	switch host {
	case "kimi":
		return filepath.Join(dir, "tui.toml")
	case "grok":
		return filepath.Join(dir, "config.toml")
	case "cursor":
		return filepath.Join(dir, "cli-config.json")
	default:
		return filepath.Join(dir, "settings.json")
	}
}

// jsonHostsReformatOnRestore are the two built-in JSON hosts whose store writes the whole settings
// document through encoding/json when it restores: the previous statusLine comes back exactly, the
// rest of the file in the encoder's layout. Their originals are compared by decoded content.
var jsonHostsReformatOnRestore = map[string]bool{"claude": true, "agy": true}

// assertRestored checks that a restored settings file of host holds its original again: byte for
// byte where the store edits in place, by decoded value where the host's store re-serializes.
func assertRestored(t *testing.T, host, sp, original, cmd string) {
	t.Helper()
	got := readFileT(t, sp)
	if !jsonHostsReformatOnRestore[host] {
		if got != original {
			t.Fatalf("restored %s file differs from its original\n got: %q\nwant: %q", host, got, original)
		}
		return
	}
	var gotDoc, wantDoc map[string]any
	if err := json.Unmarshal([]byte(got), &gotDoc); err != nil {
		t.Fatalf("restored %s file is not JSON: %v\n%s", host, err, got)
	}
	if err := json.Unmarshal([]byte(original), &wantDoc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDoc, wantDoc) {
		t.Fatalf("restored %s file differs from its original\n got: %q\nwant: %q", host, got, original)
	}
	if cmd == "" {
		return // the original carries no command (a preset, a null): the value comparison above is all
	}
	if extractCmd(t, gotDoc["statusLine"]) != cmd {
		t.Fatalf("restored %s statusLine command = %q, want %q", host, extractCmd(t, gotDoc["statusLine"]), cmd)
	}
}

func extractCmd(t *testing.T, v any) string {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("statusLine = %#v, want an object", v)
	}
	s, _ := m["command"].(string)
	return s
}

// envForDir returns an isolated environment in which host reads its settings from dir (through the
// host's own config-dir variable) and every other host keeps its default, blanked location.
func envForDir(t *testing.T, home, cfgHome, host, dir string) map[string]string {
	t.Helper()
	env := isolatedEnv(home, cfgHome)
	varName, ok := commandHostConfigEnvVar[host]
	if !ok {
		t.Fatalf("no config-dir variable registered for %q", host)
	}
	env[varName] = dir
	return env
}

// TestCommandHostBackupIsPerSettingsFile is the regression guard for backups that collided across
// config directories. The backup of a wire --replace used to be one file per HOST, whatever
// settings file the host was configured to read; so with two directories A and B of one host, the
// wire on B overwrote A's backup, unwire A restored B's status line into A, and unwire B deleted
// B's own status line — both files wrong, both third-party lines lost. The backup is now keyed by
// host AND settings file: each directory restores its own document, byte for byte, in either
// order, and each sees only its own backup.
func TestCommandHostBackupIsPerSettingsFile(t *testing.T) {
	for _, host := range settingsFilesHosts {
		for _, order := range []string{"A-then-B", "B-then-A"} {
			t.Run(host+"/"+order, func(t *testing.T) {
				if runtime.GOOS == "windows" && host == "agy" {
					t.Skip("the agy fixture is written for case-sensitive file systems")
				}
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				dirA, dirB := filepath.Join(home, "dirA"), filepath.Join(home, "dirB")
				spA, spB := dirSettingsPath(host, dirA), dirSettingsPath(host, dirB)
				docA, docB := foreignDocForDir(host, "a"), foreignDocForDir(host, "b")
				writeFile(t, spA, docA)
				writeFile(t, spB, docB)
				storeA := settings.NewJSONSettingsStore(settings.WithEnv(envForDir(t, home, cfgHome, host, dirA)))
				storeB := settings.NewJSONSettingsStore(settings.WithEnv(envForDir(t, home, cfgHome, host, dirB)))

				// 1. wire --replace on A, then on B: two backups, two different files.
				resA, err := storeA.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
				if err != nil {
					t.Fatalf("wire A: %v", err)
				}
				resB, err := storeB.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
				if err != nil {
					t.Fatalf("wire B: %v", err)
				}
				if !resA.Replaced || !resB.Replaced || resA.BackupPath == "" || resB.BackupPath == "" {
					t.Fatalf("both wires must replace with a backup: A=%+v B=%+v", resA, resB)
				}
				if resA.BackupPath == resB.BackupPath {
					t.Fatalf("two settings files share one backup (%s): A=%s B=%s", host, resA.BackupPath, resB.BackupPath)
				}
				// The name is the documented one, derived from the settings file.
				for _, r := range []port.WireResult{resA, resB} {
					want := filepath.Join(home, "data", "agent-hud", "backups", settings.BackupFileName(host, r.SettingsPath))
					if r.BackupPath != want {
						t.Fatalf("backup path = %q, want %q", r.BackupPath, want)
					}
				}

				// 2. Each directory is reported its own backup and no other: both wired, both with
				//    a backup. (That A "has a backup" while the only record was B's was the
				//    secondary symptom.)
				for _, c := range []struct {
					name  string
					store *settings.JSONSettingsStore
				}{{"A", storeA}, {"B", storeB}} {
					st, err := c.store.Inspect(host)
					if err != nil {
						t.Fatalf("inspect %s: %v", c.name, err)
					}
					if !st.Wired || !st.BackupExists {
						t.Fatalf("inspect %s after both wires = %+v, want Wired and BackupExists", c.name, st)
					}
				}

				// 3. unwire in the order under test; both files come back byte-identical to their
				//    own originals, each with its own command restored.
				type target struct {
					name, sp, doc, cmd string
					store              *settings.JSONSettingsStore
				}
				A := target{"A", spA, docA, foreignCmdForDir(host, "a"), storeA}
				B := target{"B", spB, docB, foreignCmdForDir(host, "b"), storeB}
				sequence := []target{A, B}
				if order == "B-then-A" {
					sequence = []target{B, A}
				}
				for i, tg := range sequence {
					un, err := tg.store.Unwire(host)
					if err != nil {
						t.Fatalf("unwire %s (step %d): %v", tg.name, i+1, err)
					}
					if !un.RestoredBackup || un.SkippedBackupReason != "" {
						t.Fatalf("unwire %s (step %d) did not restore its own backup: %+v", tg.name, i+1, un)
					}
					if un.RestoredCommand != tg.cmd {
						t.Fatalf("unwire %s (step %d) restored %q, want its own %q", tg.name, i+1, un.RestoredCommand, tg.cmd)
					}
					assertRestored(t, host, tg.sp, tg.doc, tg.cmd)
				}
				// 4. Both backups are consumed and neither directory reports one any more.
				for _, c := range []struct {
					name  string
					store *settings.JSONSettingsStore
				}{{"A", storeA}, {"B", storeB}} {
					st, err := c.store.Inspect(host)
					if err != nil || st.BackupExists || st.Wired || !st.ForeignOwner {
						t.Fatalf("inspect %s after both unwires = %+v err=%v, want no backup, the third party's line back", c.name, st, err)
					}
				}
			})
		}
	}
}

// TestCommandHostUnwireLeavesAnotherTargetsBackupAlone pins the "not ours" rule for a record of
// another settings file. Unwire of directory A, whose file no longer carries agent-hud (it was
// rewritten), finds only B's record (a legacy per-host one, which cannot say which file it is
// for): it must treat it as "no backup" — remove nothing, set nothing aside, never move it to
// .corrupt — and leave the file byte-identical.
func TestCommandHostUnwireLeavesAnotherTargetsBackupAlone(t *testing.T) {
	for _, host := range []string{"qwen", "kimi", "claude"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			dirA, dirB := filepath.Join(home, "dirA"), filepath.Join(home, "dirB")
			spA, spB := dirSettingsPath(host, dirA), dirSettingsPath(host, dirB)
			writeFile(t, spA, foreignDocForDir(host, "a"))
			writeFile(t, spB, foreignDocForDir(host, "b"))
			storeB := settings.NewJSONSettingsStore(settings.WithEnv(envForDir(t, home, cfgHome, host, dirB)))
			if _, err := storeB.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire B: %v", err)
			}
			// B's record, copied under the LEGACY per-host name: what a build before the target
			// key left behind, and what a user may still have on disk.
			backups := filepath.Join(home, "data", "agent-hud", "backups")
			ents, err := os.ReadDir(backups)
			if err != nil || len(ents) != 1 {
				t.Fatalf("expected exactly one backup after wire B: %v %v", ents, err)
			}
			legacy := filepath.Join(backups, host+"-statusline.json")
			raw, err := os.ReadFile(filepath.Join(backups, ents[0].Name()))
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, legacy, string(raw))

			// A: agent-hud's entry was put in by hand and the file was then rewritten without it.
			storeA := settings.NewJSONSettingsStore(settings.WithEnv(envForDir(t, home, cfgHome, host, dirA)))
			withoutOurs := commandHostDocsWithoutStatusLine[host]
			if host == "claude" {
				withoutOurs = "{\n  \"theme\": \"dark\"\n}\n"
			}
			writeFile(t, spA, withoutOurs)

			un, err := storeA.Unwire(host)
			if err != nil {
				t.Fatalf("unwire A: %v", err)
			}
			if un.RestoredBackup || un.SkippedBackupReason != "" {
				t.Fatalf("unwire A must neither restore nor set aside another target's record: %+v", un)
			}
			if got := readFileT(t, spA); got != withoutOurs {
				t.Fatalf("unwire A changed the settings file:\n got: %q\nwant: %q", got, withoutOurs)
			}
			// The legacy record is untouched: still there, not renamed, not deleted.
			if got := readFileT(t, legacy); got != string(raw) {
				t.Fatalf("the legacy record of another target was changed:\n got: %q\nwant: %q", got, raw)
			}
			if _, err := os.Stat(legacy + ".corrupt"); !os.IsNotExist(err) {
				t.Fatalf("the legacy record of another target was moved to .corrupt (stat err=%v)", err)
			}
			// And A does not advertise that record as its backup.
			if st, _ := storeA.Inspect(host); st.BackupExists {
				t.Fatalf("inspect A reports a backup that belongs to another settings file: %+v", st)
			}
		})
	}
}

// TestCommandHostUnwireRestoresFromALegacyRecord: a user who wired with a build that wrote the
// per-host backup file and upgraded must still be able to unwire. The legacy record has no target;
// it is restored when the file is still what that wire made of it, and the legacy file goes away
// with the restore. A wire --replace that finds only a legacy record writes the new target-keyed
// record and leaves the legacy file alone.
func TestCommandHostUnwireRestoresFromALegacyRecord(t *testing.T) {
	for _, host := range settingsFilesHosts {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			doc := commandHostForeignDocs[host]
			if host == "claude" {
				sp = filepath.Join(home, ".claude", "settings.json")
				doc = foreignDocForDir("claude", "a")
			}
			if host == "agy" {
				sp = filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
				doc = foreignDocForDir("agy", "a")
			}
			writeFile(t, sp, doc)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			// Produce a record with THIS build, then move it to the legacy name and strip the
			// target field: that is what an earlier build left on disk.
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			raw, err := os.ReadFile(res.BackupPath)
			if err != nil {
				t.Fatal(err)
			}
			var rec map[string]any
			if err := json.Unmarshal(raw, &rec); err != nil {
				t.Fatal(err)
			}
			delete(rec, "settingsPath")
			legacy, _ := json.MarshalIndent(rec, "", "  ")
			legacyPath := filepath.Join(home, "data", "agent-hud", "backups", host+"-statusline.json")
			writeFile(t, legacyPath, string(legacy)+"\n")
			if err := os.Remove(res.BackupPath); err != nil {
				t.Fatal(err)
			}

			// Unwire restores from the legacy record and removes it.
			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if !un.RestoredBackup || un.SkippedBackupReason != "" {
				t.Fatalf("a legacy record of this file must be restored: %+v", un)
			}
			assertRestored(t, host, sp, doc, foreignCmdForDir(host, "a"))
			if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
				t.Fatalf("the legacy record must go with the restore (stat err=%v)", err)
			}
			// A legacy record whose file changed since the wire is NOT transplanted from: the
			// entry is removed, nothing restored, and the record is kept.
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace (2): %v", err)
			}
			raw, _ = os.ReadFile(res.BackupPath)
			rec = map[string]any{}
			_ = json.Unmarshal(raw, &rec)
			delete(rec, "settingsPath")
			legacy, _ = json.MarshalIndent(rec, "", "  ")
			writeFile(t, legacyPath, string(legacy)+"\n")
			_ = os.Remove(res.BackupPath)
			changed := commandHostDocsWithoutStatusLine[host]
			if host == "claude" {
				changed = "{\n  \"theme\": \"light\"\n}\n"
			}
			if host == "agy" {
				changed = "{\"theme\":\"light\"}\n"
			}
			writeFile(t, sp, changed)
			un, err = store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire over a changed file: %v", err)
			}
			if un.RestoredBackup || un.SkippedBackupReason != "" {
				t.Fatalf("a legacy record must not be transplanted into a changed file: %+v", un)
			}
			if got := readFileT(t, sp); got != changed {
				t.Fatalf("unwire changed a file it is not part of:\n got: %q\nwant: %q", got, changed)
			}
			if _, err := os.Stat(legacyPath); err != nil {
				t.Fatalf("the legacy record must be kept when it was not used: %v", err)
			}

			// wire --replace over only a legacy record writes the new record and leaves the legacy
			// file alone.
			writeFile(t, sp, doc)
			if res, err = store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace (3): %v", err)
			}
			if want := settings.BackupFileName(host, res.SettingsPath); filepath.Base(res.BackupPath) != want {
				t.Fatalf("wire --replace over a legacy record wrote %q, want the target-keyed %q", res.BackupPath, want)
			}
			if got := readFileT(t, legacyPath); got != string(legacy)+"\n" {
				t.Fatalf("wire --replace must leave the legacy record alone:\n got: %q\nwant: %q", got, legacy)
			}
		})
	}
}

// TestCommandHostBackupKeyIsStableAcrossTheFirstWire: wire may be the first thing to create the
// settings file, and the file or its directory may be reached through a symlink. The backup key
// is derived from the settings file so that the wire that creates it and the unwire that follows
// produce the SAME key, and so that a symlinked settings file reached by two spellings shares one
// backup (the link is followed to the file it points at).
func TestCommandHostBackupKeyIsStableAcrossTheFirstWire(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	t.Run("first wire on a missing file, then unwire", func(t *testing.T) {
		home := t.TempDir()
		cfgHome := filepath.Join(home, "xdg-config")
		env := isolatedEnv(home, cfgHome)
		sp := commandHostPaths(home, cfgHome)["qwen"]
		// Neither the directory nor the file exists yet.
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		res, err := store.WireWithOptions("qwen", testBin, port.WireOptions{})
		if err != nil {
			t.Fatalf("first wire: %v", err)
		}
		// Now a third-party line is put in and replaced, so that a backup exists to restore.
		writeFile(t, sp, commandHostForeignDocs["qwen"])
		res, err = store.WireWithOptions("qwen", testBin, port.WireOptions{Replace: true})
		if err != nil {
			t.Fatalf("wire --replace: %v", err)
		}
		want := settings.BackupFileName("qwen", sp)
		if filepath.Base(res.BackupPath) != want {
			t.Fatalf("backup = %q, want %q", filepath.Base(res.BackupPath), want)
		}
		un, err := store.Unwire("qwen")
		if err != nil || !un.RestoredBackup {
			t.Fatalf("unwire: err=%v restored=%v, want the restore", err, un.RestoredBackup)
		}
		if got := readFileT(t, sp); got != commandHostForeignDocs["qwen"] {
			t.Fatalf("restored file differs:\n got: %q\nwant: %q", got, commandHostForeignDocs["qwen"])
		}
	})
	t.Run("a symlinked settings file reached by two spellings shares one backup", func(t *testing.T) {
		home := t.TempDir()
		cfgHome := filepath.Join(home, "xdg-config")
		realDir := filepath.Join(home, "real")
		linkDir := filepath.Join(home, "link")
		realSp := filepath.Join(realDir, "settings.json")
		writeFile(t, realSp, foreignDocForDir("qwen", "a"))
		if err := os.Symlink(realSp, filepath.Join(linkDir, "settings.json")); err != nil {
			if err := os.MkdirAll(linkDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(realSp, filepath.Join(linkDir, "settings.json")); err != nil {
				t.Skipf("symlinks are not permitted here: %v", err)
			}
		}
		linkSp := filepath.Join(linkDir, "settings.json")

		// Keyed through the symlinked FILE: both spellings resolve to the same parent+name.
		a := settings.BackupFileName("qwen", realSp)
		b := settings.BackupFileName("qwen", linkSp)
		// The two spellings have different parents (real/ vs link/), so they key differently
		// unless the FILE is resolved; wire and unwire resolve the file (resolveTargetAndPerm)
		// before keying, which is what makes them agree. Assert that at the store level.
		if a == b {
			t.Logf("note: both spellings key alike without resolving the file (%s)", a)
		}
		viaLink := settings.NewJSONSettingsStore(settings.WithEnv(envForDir(t, home, cfgHome, "qwen", linkDir)))
		viaReal := settings.NewJSONSettingsStore(settings.WithEnv(envForDir(t, home, cfgHome, "qwen", realDir)))
		resLink, err := viaLink.WireWithOptions("qwen", testBin, port.WireOptions{Replace: true})
		if err != nil {
			t.Fatalf("wire via the link: %v", err)
		}
		// Unwire through the OTHER spelling restores: same key, one backup.
		un, err := viaReal.Unwire("qwen")
		if err != nil || !un.RestoredBackup {
			t.Fatalf("unwire via the real path: err=%v restored=%v, want the restore through the other spelling", err, un.RestoredBackup)
		}
		if got := readFileT(t, realSp); got != foreignDocForDir("qwen", "a") {
			t.Fatalf("restored file differs:\n got: %q", got)
		}
		_ = resLink
	})
	t.Run("a symlinked config directory keys like its target", func(t *testing.T) {
		home := t.TempDir()
		realDir := filepath.Join(home, "real-dir")
		linkDir := filepath.Join(home, "link-dir")
		writeFile(t, filepath.Join(realDir, "settings.json"), "{}\n")
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Skipf("symlinks are not permitted here: %v", err)
		}
		if a, b := settings.BackupFileName("qwen", filepath.Join(realDir, "settings.json")), settings.BackupFileName("qwen", filepath.Join(linkDir, "settings.json")); a != b {
			t.Fatalf("a symlinked directory must key like its target: %q vs %q", a, b)
		}
	})
}

// TestCommandHostBackupNameIsStableAndInjective pins the name formula itself: stable for equal
// paths up to cleaning and absolutization, different for different files, a safe single segment.
func TestCommandHostBackupNameIsStableAndInjective(t *testing.T) {
	a := settings.BackupFileName("Qwen", "/home/u/.qwen/settings.json")
	b := settings.BackupFileName("qwen", "/home/u/.qwen/./settings.json")
	if a != b {
		t.Fatalf("the name must not depend on spelling: %q vs %q", a, b)
	}
	if !strings.HasPrefix(a, "qwen-statusline-") || !strings.HasSuffix(a, ".json") {
		t.Fatalf("unexpected name %q", a)
	}
	if strings.ContainsAny(a, "/\\") || strings.Contains(a, "..") {
		t.Fatalf("the name must be a single safe segment: %q", a)
	}
	if a == settings.BackupFileName("qwen", "/home/u/.qwen/other.json") {
		t.Fatalf("two settings files must not share a name")
	}
	if a == settings.BackupFileName("kimi", "/home/u/.qwen/settings.json") {
		t.Fatalf("two hosts must not share a name")
	}
	// Relative and absolute spellings of one file agree (the cwd is the same for both calls).
	rel := filepath.Join(t.TempDir(), "x.json")
	if x, y := settings.BackupFileName("qwen", rel), settings.BackupFileName("qwen", filepath.Clean(rel)); x != y {
		t.Fatalf("clean path keys differently: %q vs %q", x, y)
	}
}

// TestCommandHostRecordCarriesItsTarget pins the record format: the target is written as a short
// key, never as a path, and a record of another target is "no backup" for this one.
func TestCommandHostRecordCarriesItsTarget(t *testing.T) {
	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	env := isolatedEnv(home, cfgHome)
	sp := commandHostPaths(home, cfgHome)["cursor"]
	writeFile(t, sp, commandHostForeignDocs["cursor"])
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	res, err := store.WireWithOptions("cursor", testBin, port.WireOptions{Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(res.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Host         string `json:"host"`
		SettingsPath string `json:"settingsPath"`
		PreviousB64  string `json:"previousB64"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Host != "cursor" || len(rec.SettingsPath) != 12 {
		t.Fatalf("record = %+v, want host cursor and a 12-hex target key", rec)
	}
	for _, c := range rec.SettingsPath {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			t.Fatalf("target key %q is not hex", rec.SettingsPath)
		}
	}
	if strings.Contains(rec.SettingsPath, "/") || strings.Contains(string(raw), sp) {
		t.Fatalf("the record must carry a key, not the settings path:\n%s", raw)
	}
	decoded, err := base64.StdEncoding.DecodeString(rec.PreviousB64)
	if err != nil || string(decoded) != commandHostForeignDocs["cursor"] {
		t.Fatalf("previous document = %q err=%v, want the byte-exact original", decoded, err)
	}
}
