package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// qwenOurs is agent-hud's render command for qwen as the tests' binary spells it.
const qwenOurs = testBin + " render --host qwen"

// qwenEntry renders a classic (nested) statusLine entry with the given command.
func qwenEntry(cmd string) string {
	return "{\n  \"theme\": \"dark\",\n  \"ui\": {\n    \"statusLine\": {\n      \"type\": \"command\",\n      \"command\": \"" + cmd + "\",\n      \"respectUserColors\": true\n    }\n  }\n}\n"
}

// qwenTopEntry renders a next-generation (top-level) statusLine entry with the given command.
func qwenTopEntry(cmd string) string {
	return "{\n  \"theme\": \"dark\",\n  \"statusLine\": {\n    \"type\": \"command\",\n    \"command\": \"" + cmd + "\"\n  }\n}\n"
}

// qwenStore prepares an isolated store whose qwen settings file holds doc.
func qwenStore(t *testing.T, doc string) (*settings.JSONSettingsStore, string, map[string]string) {
	t.Helper()
	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	env := isolatedEnv(home, cfgHome)
	sp := commandHostPaths(home, cfgHome)["qwen"]
	writeFile(t, sp, doc)
	return settings.NewJSONSettingsStore(settings.WithEnv(env)), sp, env
}

// TestQwenManagesTheSlotTheHostReads: Qwen Code has two generations reading two different slots of
// the same settings.json — the classic CLI (0.x) reads `ui.statusLine`, the next-generation CLI
// (@qwen-code/cli 1.0) reads the top-level `statusLine`. Everything used to be hard-wired to the
// nested slot, so a next-gen file's third-party status line was invisible: doctor said "not
// wired", wire added a nested entry the host never reads, and unwire reported success while
// agent-hud's top-level entry stayed. agent-hud now manages the slot that is present and keeps the
// whole exit-3 / backup / restore contract for both; a fresh file still gets the nested slot.
func TestQwenManagesTheSlotTheHostReads(t *testing.T) {
	t.Run("top-level third party: protected, backed up, restored", func(t *testing.T) {
		const other = "/usr/local/bin/other-hud"
		store, sp, _ := qwenStore(t, qwenTopEntry(other))
		st, err := store.Inspect("qwen")
		if err != nil || st.Wired || !st.ForeignOwner || st.Command != other {
			t.Fatalf("Inspect = %+v err=%v, want ForeignOwner with the top-level command", st, err)
		}
		if _, err := store.WireWithOptions("qwen", testBin, port.WireOptions{}); !errors.Is(err, port.ErrForeignStatusLine) {
			t.Fatalf("wire without --replace: err=%v, want ErrForeignStatusLine", err)
		}
		if _, err := store.Unwire("qwen"); !errors.Is(err, port.ErrForeignStatusLine) {
			t.Fatalf("unwire over the third party: err=%v, want ErrForeignStatusLine", err)
		}
		if got := readFileT(t, sp); got != qwenTopEntry(other) {
			t.Fatalf("a refused command changed the file:\n got: %q", got)
		}
		res, err := store.WireWithOptions("qwen", testBin, port.WireOptions{Replace: true})
		if err != nil || !res.Replaced || res.BackupPath == "" {
			t.Fatalf("wire --replace = %+v err=%v, want Replaced and a backup", res, err)
		}
		wired := readFileT(t, sp)
		if !strings.Contains(wired, qwenOurs) || strings.Contains(wired, `"ui"`) || strings.Contains(wired, other) {
			t.Fatalf("wire --replace must write the TOP-LEVEL slot only:\n%s", wired)
		}
		if st, _ := store.Inspect("qwen"); !st.Wired || st.ForeignOwner {
			t.Fatalf("Inspect after wire = %+v, want Wired", st)
		}
		un, err := store.Unwire("qwen")
		if err != nil || !un.RestoredBackup || un.RestoredCommand != other {
			t.Fatalf("unwire = %+v err=%v, want the restore of %q", un, err, other)
		}
		if got := readFileT(t, sp); got != qwenTopEntry(other) {
			t.Fatalf("unwire did not restore the file byte for byte\n got: %q\nwant: %q", got, qwenTopEntry(other))
		}
	})

	t.Run("top-level agent-hud: wired, unwire removes it, no backup", func(t *testing.T) {
		store, sp, _ := qwenStore(t, qwenTopEntry(qwenOurs))
		st, err := store.Inspect("qwen")
		if err != nil || !st.Wired || st.ForeignOwner || st.Command != qwenOurs {
			t.Fatalf("Inspect = %+v err=%v, want Wired with agent-hud's top-level command", st, err)
		}
		res, err := store.WireWithOptions("qwen", testBin, port.WireOptions{})
		if err != nil || res.Replaced || res.BackupPath != "" {
			t.Fatalf("re-wire over agent-hud's own top-level entry = %+v err=%v, want a plain update", res, err)
		}
		if got := readFileT(t, sp); strings.Count(got, qwenOurs) != 1 || strings.Contains(got, `"ui"`) {
			t.Fatalf("re-wire must not add a second (nested) entry:\n%s", got)
		}
		un, err := store.Unwire("qwen")
		if err != nil || un.RestoredBackup {
			t.Fatalf("unwire = %+v err=%v, want a plain removal", un, err)
		}
		got := readFileT(t, sp)
		if strings.Contains(got, "agent-hud") || strings.Contains(got, "statusLine") {
			t.Fatalf("unwire left agent-hud's top-level entry behind:\n%s", got)
		}
		if st, _ := store.Inspect("qwen"); st.Wired || st.ForeignOwner {
			t.Fatalf("Inspect after unwire = %+v, want not wired", st)
		}
	})

	t.Run("fresh file: nested slot, with respectUserColors", func(t *testing.T) {
		home := t.TempDir()
		cfgHome := filepath.Join(home, "xdg-config")
		env := isolatedEnv(home, cfgHome)
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		if _, err := store.WireWithOptions("qwen", testBin, port.WireOptions{}); err != nil {
			t.Fatal(err)
		}
		got := readFileT(t, commandHostPaths(home, cfgHome)["qwen"])
		if !strings.Contains(got, `"ui"`) || !strings.Contains(got, `"respectUserColors": true`) || strings.Contains(got, "\n  \"statusLine\"") {
			t.Fatalf("a fresh file must get the classic nested slot with respectUserColors:\n%s", got)
		}
	})

	t.Run("a top-level null is a present slot: an existing choice, never overwritten silently", func(t *testing.T) {
		const doc = "{\n  \"theme\": \"dark\",\n  \"statusLine\": null\n}\n"
		store, sp, _ := qwenStore(t, doc)
		st, err := store.Inspect("qwen")
		if err != nil || st.Wired || !st.ForeignOwner {
			t.Fatalf("Inspect = %+v err=%v, want ForeignOwner for an explicit null", st, err)
		}
		if _, err := store.WireWithOptions("qwen", testBin, port.WireOptions{}); !errors.Is(err, port.ErrForeignStatusLine) {
			t.Fatalf("wire without --replace over a top-level null: err=%v, want ErrForeignStatusLine", err)
		}
		if got := readFileT(t, sp); got != doc {
			t.Fatalf("the refused wire changed the file:\n%s", got)
		}
		if _, err := store.WireWithOptions("qwen", testBin, port.WireOptions{Replace: true}); err != nil {
			t.Fatal(err)
		}
		if got := readFileT(t, sp); !strings.Contains(got, qwenOurs) || strings.Contains(got, `"ui"`) {
			t.Fatalf("wire --replace must manage the top-level slot:\n%s", got)
		}
		if _, err := store.Unwire("qwen"); err != nil {
			t.Fatal(err)
		}
		if got := readFileT(t, sp); got != doc {
			t.Fatalf("the top-level null must come back as null\n got: %q\nwant: %q", got, doc)
		}
	})

	t.Run("the nested slot stays the classic contract", func(t *testing.T) {
		const other = "/usr/local/bin/other-hud"
		store, sp, _ := qwenStore(t, qwenEntry(other))
		if st, _ := store.Inspect("qwen"); !st.ForeignOwner || st.Command != other {
			t.Fatalf("Inspect = %+v, want the nested third party", st)
		}
		if _, err := store.WireWithOptions("qwen", testBin, port.WireOptions{Replace: true}); err != nil {
			t.Fatal(err)
		}
		if got := readFileT(t, sp); !strings.Contains(got, qwenOurs) || strings.Contains(got, "\n  \"statusLine\"") {
			t.Fatalf("wire --replace must manage the nested slot:\n%s", got)
		}
		if _, err := store.Unwire("qwen"); err != nil {
			t.Fatal(err)
		}
		if got := readFileT(t, sp); got != qwenEntry(other) {
			t.Fatalf("unwire did not restore byte for byte:\n%s", got)
		}
	})
}

// TestQwenBothSlotsIsRefused: a document holding status lines under BOTH keys is ambiguous — the
// generation the host runs cannot be told from the file — so wire and unwire refuse with an
// explanation that names both keys, leave the file byte-identical and write no backup, and Inspect
// reports neither "wired" nor a bare "not wired". The one exception is a file in which every copy
// is agent-hud's own, the state an earlier build left behind after a wire over a next-gen file:
// unwire cleans every copy.
func TestQwenBothSlotsIsRefused(t *testing.T) {
	const other = "/usr/local/bin/other-hud"
	oursNested := "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + qwenOurs + "\" },\n  \"ui\": { \"statusLine\": { \"type\": \"command\", \"command\": \"" + other + "\" } }\n}\n"
	oursTop := "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + other + "\" },\n  \"ui\": { \"statusLine\": { \"type\": \"command\", \"command\": \"" + qwenOurs + "\" } }\n}\n"
	twoThirdParties := "{\n  \"statusLine\": { \"command\": \"\" },\n  \"ui\": { \"statusLine\": { \"type\": \"preset\" } }\n}\n"
	for name, doc := range map[string]string{"ours-top,third-party-nested": oursNested, "third-party-top,ours-nested": oursTop, "two-non-agent-hud-values": twoThirdParties} {
		t.Run(name, func(t *testing.T) {
			store, sp, env := qwenStore(t, doc)
			for _, what := range []string{"wire", "wire --replace", "unwire"} {
				var err error
				switch what {
				case "wire":
					_, err = store.WireWithOptions("qwen", testBin, port.WireOptions{})
				case "wire --replace":
					_, err = store.WireWithOptions("qwen", testBin, port.WireOptions{Replace: true})
				default:
					_, err = store.Unwire("qwen")
				}
				if err == nil || errors.Is(err, port.ErrForeignStatusLine) {
					t.Fatalf("%s on a two-slot document: err=%v, want the explained refusal (not exit 3, whose --replace advice cannot work)", what, err)
				}
				for _, want := range []string{"qwen", "statusLine", "ui.statusLine", "remove"} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("%s: the refusal must name %q: %v", what, want, err)
					}
				}
				if strings.Contains(err.Error(), "internal error") {
					t.Fatalf("%s: the refusal must not be an internal error: %v", what, err)
				}
			}
			if got := readFileT(t, sp); got != doc {
				t.Fatalf("a refused command changed the file:\n got: %q\nwant: %q", got, doc)
			}
			if !noBackupFor(t, env, "qwen", sp) {
				t.Fatalf("a refused wire left a backup behind")
			}
			st, err := store.Inspect("qwen")
			if err != nil {
				t.Fatal(err)
			}
			if st.Wired || st.StatusMessage == "" || st.StatusMessage == "not wired" || strings.HasPrefix(st.StatusMessage, "foreign statusLine configured") {
				t.Fatalf("Inspect on a two-slot document = %+v, want neither wired nor a bare not wired", st)
			}
			if !strings.Contains(st.StatusMessage, "statusLine") || !strings.Contains(st.StatusMessage, "ui.statusLine") {
				t.Fatalf("Inspect must explain the ambiguity: %+v", st)
			}
		})
	}

	t.Run("ours in both slots: unwire cleans every copy", func(t *testing.T) {
		doc := "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + qwenOurs + "\" },\n  \"theme\": \"dark\",\n  \"ui\": { \"statusLine\": { \"type\": \"command\", \"command\": \"" + qwenOurs + "\", \"respectUserColors\": true } }\n}\n"
		store, sp, _ := qwenStore(t, doc)
		if st, _ := store.Inspect("qwen"); !st.Wired {
			t.Fatalf("a file whose every copy is agent-hud's must read as wired: %+v", st)
		}
		un, err := store.Unwire("qwen")
		if err != nil {
			t.Fatalf("unwire: %v", err)
		}
		if un.RestoredBackup || un.SkippedBackupReason != "" {
			t.Fatalf("unwire = %+v, want a plain removal", un)
		}
		got := readFileT(t, sp)
		if strings.Contains(got, "agent-hud") || strings.Contains(got, "statusLine") {
			t.Fatalf("unwire left a copy of agent-hud's entry behind:\n%s", got)
		}
		if !strings.Contains(got, `"theme": "dark"`) {
			t.Fatalf("unwire lost an unrelated setting:\n%s", got)
		}
	})
}

// TestQwenTopLevelThroughTheStoreRoundTripsAfterAHandMadeNestedCopy: the state the buggy build
// leaves behind (a next-gen file that was wired: third-party top-level, agent-hud nested) is
// ambiguous and refused — so that the user is told, instead of unwire reporting success over a
// live third-party line. Pin that the refusal names the file.
func TestQwenLegacyBothSlotsStateIsRefusedWithThePath(t *testing.T) {
	doc := "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/usr/local/bin/other-hud\", \"padding\": 0 },\n  \"theme\": \"dark\",\n  \"ui\": { \"statusLine\": { \"type\": \"command\", \"command\": \"" + qwenOurs + "\", \"respectUserColors\": true } }\n}\n"
	store, sp, _ := qwenStore(t, doc)
	_, err := store.Unwire("qwen")
	if err == nil {
		t.Fatal("unwire must refuse the two-slot document the buggy build leaves behind")
	}
	if !strings.Contains(err.Error(), sp) {
		t.Fatalf("the refusal must name the settings file: %v", err)
	}
	if _, err := os.Stat(sp); err != nil {
		t.Fatal(err)
	}
}
