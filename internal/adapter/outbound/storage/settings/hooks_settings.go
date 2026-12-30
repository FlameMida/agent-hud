package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const hookCommandTimeoutSec = 2

type hookEventDef struct {
	EventName string
	Slug      string
	Matcher   string
	Grouped   bool
}

var claudeHookDefs = []hookEventDef{
	{EventName: "PreToolUse", Slug: "pre-tool", Matcher: "*", Grouped: true},
	{EventName: "PostToolUse", Slug: "post-tool", Matcher: "*", Grouped: true},
	{EventName: "PostToolUseFailure", Slug: "post-tool-failure", Matcher: "*", Grouped: true},
	{EventName: "PermissionRequest", Slug: "permission", Matcher: "*", Grouped: true},
	{EventName: "SubagentStart", Slug: "subagent-start", Matcher: "*", Grouped: true},
	{EventName: "SubagentStop", Slug: "subagent-stop", Matcher: "*", Grouped: true},
	{EventName: "UserPromptSubmit", Slug: "user-prompt", Matcher: "", Grouped: true},
	{EventName: "Stop", Slug: "stop", Matcher: "", Grouped: true},
}

var agyHookDefs = []hookEventDef{
	{EventName: "PreToolUse", Slug: "pre-tool", Matcher: "*", Grouped: true},
	{EventName: "PostToolUse", Slug: "post-tool", Matcher: "*", Grouped: true},
	{EventName: "SessionStart", Slug: "session-start", Grouped: false},
	{EventName: "PreInvocation", Slug: "pre-invocation", Grouped: false},
	{EventName: "PostInvocation", Slug: "post-invocation", Grouped: false},
	{EventName: "Stop", Slug: "stop", Grouped: false},
}

type hookHandlerEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

type hookMatcherGroup struct {
	Matcher string             `json:"matcher"`
	Hooks   []hookHandlerEntry `json:"hooks"`
}

type agyHooksBackup struct {
	Host        string          `json:"host"`
	TargetPath  string          `json:"targetPath,omitempty"`
	BackedUpAt  string          `json:"backedUpAt"`
	HadPrevious bool            `json:"hadPrevious"`
	Previous    json.RawMessage `json:"previous,omitempty"`
}

// AgyHooksPath resolves the official Antigravity global hooks file path, honoring
// ANTIGRAVITY_HOOKS_PATH / AGY_HOOKS_PATH overrides and defaulting to ~/.gemini/config/hooks.json.
func (s *JSONSettingsStore) AgyHooksPath() (string, error) {
	if p := strings.TrimSpace(s.envVal("ANTIGRAVITY_HOOKS_PATH")); p != "" {
		return expandTildePath(p, paths.HomeDir(s.env)), nil
	}
	if p := strings.TrimSpace(s.envVal("AGY_HOOKS_PATH")); p != "" {
		return expandTildePath(p, paths.HomeDir(s.env)), nil
	}
	home := paths.HomeDir(s.env)
	if home == "" {
		return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for agy hooks.json")
	}
	return filepath.Join(home, ".gemini", "config", "hooks.json"), nil
}

func (s *JSONSettingsStore) agyHooksBackupPath() string {
	return filepath.Join(paths.DataDir(s.env), "backups", "agy-hooks.json")
}

func formatHookCommand(binaryPath, host, eventSlug string) string {
	bin := strings.TrimSpace(binaryPath)
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(bin, " \t&()^") {
			return fmt.Sprintf(`"%s" hook --host %s --event %s`, bin, host, eventSlug)
		}
		return fmt.Sprintf("%s hook --host %s --event %s", bin, host, eventSlug)
	}
	if strings.ContainsAny(bin, " \t'\"$&()|;<>?*") {
		escaped := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
		return fmt.Sprintf("%s hook --host %s --event %s", escaped, host, eventSlug)
	}
	return fmt.Sprintf("%s hook --host %s --event %s", bin, host, eventSlug)
}

// upsertClaudeHooks merges agent-hud's 8 Claude hook events into doc["hooks"]
// while strictly preserving all user-defined events and matcher groups.
func upsertClaudeHooks(doc map[string]json.RawMessage, binaryPath string) error {
	hooksMap := make(map[string][]json.RawMessage)
	if raw, ok := doc["hooks"]; ok && len(strings.TrimSpace(string(raw))) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &hooksMap); err != nil {
			return fmt.Errorf("parse existing claude hooks: %w", err)
		}
	}

	for _, def := range claudeHookDefs {
		existing := hooksMap[def.EventName]
		kept, _ := stripOwnedClaudeGroups(existing)
		group := hookMatcherGroup{
			Matcher: def.Matcher,
			Hooks: []hookHandlerEntry{
				{
					Type:    "command",
					Command: formatHookCommand(binaryPath, "claude", def.Slug),
					Timeout: hookCommandTimeoutSec,
				},
			},
		}
		encoded, err := json.Marshal(group)
		if err != nil {
			return err
		}
		hooksMap[def.EventName] = append(kept, encoded)
	}

	encodedHooks, err := json.Marshal(hooksMap)
	if err != nil {
		return err
	}
	doc["hooks"] = encodedHooks
	return nil
}

// removeClaudeHooks surgically strips only agent-hud hook handlers from doc["hooks"],
// preserving every third-party event and matcher group verbatim.
func removeClaudeHooks(doc map[string]json.RawMessage) error {
	raw, ok := doc["hooks"]
	if !ok || len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return nil
	}
	hooksMap := make(map[string][]json.RawMessage)
	if err := json.Unmarshal(raw, &hooksMap); err != nil {
		// Leave unrecognizable hooks untouched.
		return nil
	}
	changed := false
	for ev, groups := range hooksMap {
		kept, removed := stripOwnedClaudeGroups(groups)
		if removed || len(kept) != len(groups) {
			changed = true
		}
		if len(kept) == 0 {
			if len(groups) > 0 && (removed || len(kept) != len(groups)) {
				delete(hooksMap, ev)
			}
		} else {
			hooksMap[ev] = kept
		}
	}
	if !changed {
		return nil
	}
	if len(hooksMap) == 0 {
		delete(doc, "hooks")
		return nil
	}
	encoded, err := json.Marshal(hooksMap)
	if err != nil {
		return err
	}
	doc["hooks"] = encoded
	return nil
}

func stripOwnedClaudeGroups(groups []json.RawMessage) ([]json.RawMessage, bool) {
	if len(groups) == 0 {
		return nil, false
	}
	kept := make([]json.RawMessage, 0, len(groups))
	anyRemoved := false
	for _, rawGroup := range groups {
		var obj map[string]json.RawMessage
		if json.Unmarshal(rawGroup, &obj) != nil {
			kept = append(kept, rawGroup)
			continue
		}
		rawHandlers, hasHooks := obj["hooks"]
		if !hasHooks {
			kept = append(kept, rawGroup)
			continue
		}
		var handlers []json.RawMessage
		if json.Unmarshal(rawHandlers, &handlers) != nil {
			kept = append(kept, rawGroup)
			continue
		}
		filtered := make([]json.RawMessage, 0, len(handlers))
		removedAny := false
		for _, rh := range handlers {
			var h hookHandlerEntry
			if json.Unmarshal(rh, &h) == nil && IsOwnedHookCommand("claude", "", h.Command) {
				removedAny = true
				continue
			}
			filtered = append(filtered, rh)
		}
		if !removedAny {
			kept = append(kept, rawGroup)
			continue
		}
		anyRemoved = true
		if len(filtered) == 0 {
			// Entire group belonged to agent-hud; drop it.
			continue
		}
		encHandlers, err := json.Marshal(filtered)
		if err != nil {
			kept = append(kept, rawGroup)
			continue
		}
		obj["hooks"] = encHandlers
		encGroup, err := json.Marshal(obj)
		if err != nil {
			kept = append(kept, rawGroup)
			continue
		}
		kept = append(kept, encGroup)
	}
	return kept, anyRemoved
}

func isClaudeHooksWired(doc map[string]json.RawMessage) bool {
	raw, ok := doc["hooks"]
	if !ok || len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return false
	}
	var hooksMap map[string][]hookMatcherGroup
	if json.Unmarshal(raw, &hooksMap) != nil {
		return false
	}
	for _, def := range claudeHookDefs {
		found := false
		for _, g := range hooksMap[def.EventName] {
			for _, h := range g.Hooks {
				if IsOwnedHookCommand("claude", def.Slug, h.Command) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func buildAgyHooksEntry(binaryPath string) (json.RawMessage, error) {
	entry := make(map[string]any, len(agyHookDefs))
	for _, def := range agyHookDefs {
		handler := hookHandlerEntry{
			Type:    "command",
			Command: formatHookCommand(binaryPath, "agy", def.Slug),
			Timeout: hookCommandTimeoutSec,
		}
		if def.Grouped {
			entry[def.EventName] = []hookMatcherGroup{
				{
					Matcher: def.Matcher,
					Hooks:   []hookHandlerEntry{handler},
				},
			}
		} else {
			entry[def.EventName] = []hookHandlerEntry{handler}
		}
	}
	return json.Marshal(entry)
}

// classifyAgyHooksEntry checks the top-level "agent-hud" key inside ~/.gemini/config/hooks.json.
// Returns (ownership, allEventsWired).
func classifyAgyHooksEntry(raw json.RawMessage) (OwnershipState, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return OwnershipNone, false
	}
	var evMap map[string][]json.RawMessage
	if json.Unmarshal(raw, &evMap) != nil {
		return OwnershipUnknown, false
	}
	if len(evMap) == 0 {
		return OwnershipNone, false
	}

	foundCmdCount := 0
	wiredSlugs := make(map[string]bool)

	for evName, items := range evMap {
		if len(items) == 0 {
			continue
		}
		for _, item := range items {
			// Try grouped form first ({matcher, hooks: [...]}).
			var g struct {
				Hooks []hookHandlerEntry `json:"hooks"`
			}
			if json.Unmarshal(item, &g) == nil && len(g.Hooks) > 0 {
				for _, h := range g.Hooks {
					if strings.TrimSpace(h.Command) == "" {
						return OwnershipUnknown, false
					}
					if !IsOwnedHookCommand("agy", "", h.Command) {
						return OwnershipForeign, false
					}
					foundCmdCount++
					for _, def := range agyHookDefs {
						if def.EventName == evName && IsOwnedHookCommand("agy", def.Slug, h.Command) {
							wiredSlugs[def.Slug] = true
						}
					}
				}
				continue
			}
			// Try flat handler form ({type, command, timeout}).
			var h hookHandlerEntry
			if json.Unmarshal(item, &h) == nil && strings.TrimSpace(h.Command) != "" {
				if !IsOwnedHookCommand("agy", "", h.Command) {
					return OwnershipForeign, false
				}
				foundCmdCount++
				for _, def := range agyHookDefs {
					if def.EventName == evName && IsOwnedHookCommand("agy", def.Slug, h.Command) {
						wiredSlugs[def.Slug] = true
					}
				}
				continue
			}
			return OwnershipUnknown, false
		}
	}
	if foundCmdCount == 0 {
		return OwnershipUnknown, false
	}
	allWired := true
	for _, def := range agyHookDefs {
		if !wiredSlugs[def.Slug] {
			allWired = false
			break
		}
	}
	return OwnershipOwned, allWired
}

func (s *JSONSettingsStore) inspectAgyHooks(hooksPath string) (OwnershipState, bool, error) {
	raw, err := readConfigFileBounded(hooksPath, true)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return OwnershipNone, false, nil
		}
		return OwnershipNone, false, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return OwnershipNone, false, nil
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return OwnershipUnknown, false, err
	}
	own, wired := classifyAgyHooksEntry(doc["agent-hud"])
	return own, wired, nil
}

// EnsureHooksOnly idempotently installs missing official hooks for an already agent-hud-owned
// Claude or Agy host without ever wiring an unwired host or replacing foreign ownership.
func (s *JSONSettingsStore) EnsureHooksOnly(host, binaryPath string) error {
	h := strings.ToLower(strings.TrimSpace(host))
	if h != "claude" && h != "agy" {
		return fmt.Errorf("EnsureHooksOnly only supports claude or agy, got %q", host)
	}
	if strings.TrimSpace(binaryPath) == "" {
		return fmt.Errorf("binary path cannot be empty")
	}

	unlockData, err := s.acquireDataSharedLock()
	if err != nil {
		return err
	}
	defer unlockData()

	if err := s.checkHostCanonicalCollisions(h); err != nil {
		return err
	}

	sp, err := s.settingsPath(h)
	if err != nil {
		return err
	}
	realSettings, perm, err := resolveCanonicalTargetAndPerm(sp)
	if err != nil {
		return err
	}
	unlockSettings, err := paths.AcquireFileLock(realSettings+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return fmt.Errorf("lock %s: %w", realSettings, err)
	}
	defer unlockSettings()

	raw, err := readConfigFileBounded(realSettings, true)
	if err != nil {
		return err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return fmt.Errorf("parse %s: %w", sp, err)
	}
	slOwn, slCmd := ClassifyStatusLineOwnership(h, doc["statusLine"])
	if slOwn != OwnershipOwned {
		return port.ErrForeignStatusLine
	}

	if h == "claude" {
		unlockWS, wsLockErr := s.acquireWireStateLock("claude")
		if wsLockErr != nil {
			return fmt.Errorf("lock wire-state for claude: %w", wsLockErr)
		}
		defer unlockWS()

		wsPrev, hasWSPrev, wsErr := s.readWireStateReadOnly("claude")
		if wsErr != nil {
			return fmt.Errorf("read wire-state for claude: %w", wsErr)
		}
		if hasWSPrev {
			if attrErr := verifyWireStateTargetAttribution("claude", wsPrev, realSettings, ""); attrErr != nil {
				return attrErr
			}
		}
		bkPath := s.backupPath("claude")
		if bRaw, bErr := readBackupFileBounded(bkPath); bErr == nil {
			var b statusLineBackup
			if uErr := json.Unmarshal(bRaw, &b); uErr != nil {
				return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", bkPath, uErr)
			}
			if attrErr := verifyBackupTargetAttribution(bkPath, b.SettingsPath, realSettings); attrErr != nil {
				return attrErr
			}
		} else if !errors.Is(bErr, os.ErrNotExist) {
			return bErr
		}

		if err := upsertClaudeHooks(doc, binaryPath); err != nil {
			return err
		}
		outBytes, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		outBytes = append(outBytes, '\n')
		if err := checkMaxWriteBytes(sp, outBytes, paths.MaxConfigFileBytes); err != nil {
			return err
		}
		candWS := wsPrev
		candWS.Host = "claude"
		candWS.BinaryPath = binaryPath
		candWS.SettingsPath = sp
		candWS.StatusLineCmd = slCmd
		candWS.HooksPath = sp
		candWS.HooksInstalled = true
		candWS.ContentSHA256 = sha256HexBytes(outBytes)
		if _, err := encodeWireState(candWS); err != nil {
			return err
		}
		if err := s.writeAtomic(realSettings, outBytes, perm); err != nil {
			return err
		}
		if wsErr := s.mergeWireStateUnlocked("claude", func(rec *WireStateRecord) {
			rec.BinaryPath = binaryPath
			rec.SettingsPath = sp
			rec.StatusLineCmd = slCmd
			rec.HooksPath = sp
			rec.HooksInstalled = true
			rec.ContentSHA256 = sha256HexBytes(outBytes)
		}); wsErr != nil {
			rollbackFileBytes(realSettings, true, raw, perm)
			return wsErr
		}
		return nil
	}

	// Agy: write top-level "agent-hud" key in ~/.gemini/config/hooks.json only if none or owned.
	hooksPath, err := s.AgyHooksPath()
	if err != nil {
		return err
	}
	realHooks, hooksPerm, err := resolveCanonicalTargetAndPerm(hooksPath)
	if err != nil {
		return err
	}
	unlockHooks, err := paths.AcquireFileLock(realHooks+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return fmt.Errorf("lock %s: %w", realHooks, err)
	}
	defer unlockHooks()

	unlockWS, wsLockErr := s.acquireWireStateLock("agy")
	if wsLockErr != nil {
		return fmt.Errorf("lock wire-state for agy: %w", wsLockErr)
	}
	defer unlockWS()

	wsPrev, hasWSPrev, wsErr := s.readWireStateReadOnly("agy")
	if wsErr != nil {
		return fmt.Errorf("read wire-state for agy: %w", wsErr)
	}
	if hasWSPrev {
		if attrErr := verifyWireStateTargetAttribution("agy", wsPrev, realSettings, realHooks); attrErr != nil {
			return attrErr
		}
	}
	if bkPath := s.backupPath("agy"); bkPath != "" {
		if bRaw, bErr := readBackupFileBounded(bkPath); bErr == nil {
			var b statusLineBackup
			if uErr := json.Unmarshal(bRaw, &b); uErr != nil {
				return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", bkPath, uErr)
			}
			if attrErr := verifyBackupTargetAttribution(bkPath, b.SettingsPath, realSettings); attrErr != nil {
				return attrErr
			}
		} else if !errors.Is(bErr, os.ErrNotExist) {
			return bErr
		}
	}
	if hbPath := s.agyHooksBackupPath(); hbPath != "" {
		if hbRaw, hbErr := readBackupFileBounded(hbPath); hbErr == nil {
			var hb agyHooksBackup
			if uErr := json.Unmarshal(hbRaw, &hb); uErr != nil {
				return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", hbPath, uErr)
			}
			if attrErr := verifyBackupTargetAttribution(hbPath, hb.TargetPath, realHooks); attrErr != nil {
				return attrErr
			}
		} else if !errors.Is(hbErr, os.ErrNotExist) {
			return hbErr
		}
	}

	hooksDoc := make(map[string]json.RawMessage)
	var origHooksBytes []byte
	hadOrigHooks := false
	if hRaw, rErr := readConfigFileBounded(realHooks, true); rErr == nil {
		origHooksBytes = hRaw
		hadOrigHooks = true
		if len(strings.TrimSpace(string(hRaw))) > 0 {
			parsed, pErr := parseSettingsObject(hRaw)
			if pErr != nil {
				return fmt.Errorf("parse %s: %w", hooksPath, pErr)
			}
			hooksDoc = parsed
		}
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return rErr
	}
	hooksOwn, _ := classifyAgyHooksEntry(hooksDoc["agent-hud"])
	if hooksOwn.IsBlockingConflict() {
		return port.ErrForeignStatusLine
	}

	entry, err := buildAgyHooksEntry(binaryPath)
	if err != nil {
		return err
	}
	hooksDoc["agent-hud"] = entry
	hooksOut, err := json.MarshalIndent(hooksDoc, "", "  ")
	if err != nil {
		return err
	}
	hooksOut = append(hooksOut, '\n')
	if err := checkMaxWriteBytes(hooksPath, hooksOut, paths.MaxConfigFileBytes); err != nil {
		return err
	}
	candWS := wsPrev
	candWS.Host = "agy"
	candWS.BinaryPath = binaryPath
	candWS.SettingsPath = sp
	candWS.StatusLineCmd = slCmd
	candWS.HooksPath = hooksPath
	candWS.HooksInstalled = true
	candWS.ContentSHA256 = sha256HexBytes(raw, hooksOut)
	if _, err := encodeWireState(candWS); err != nil {
		return err
	}
	if err := s.writeAtomic(realHooks, hooksOut, hooksPerm); err != nil {
		return err
	}
	if wsErr := s.mergeWireStateUnlocked("agy", func(rec *WireStateRecord) {
		rec.BinaryPath = binaryPath
		rec.SettingsPath = sp
		rec.StatusLineCmd = slCmd
		rec.HooksPath = hooksPath
		rec.HooksInstalled = true
		rec.ContentSHA256 = sha256HexBytes(raw, hooksOut)
	}); wsErr != nil {
		rollbackFileBytes(realHooks, hadOrigHooks, origHooksBytes, hooksPerm)
		return wsErr
	}
	return nil
}

func encodeAgyHooksBackup(b agyHooksBackup) ([]byte, error) {
	encoded, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := checkMaxWriteBytes("agy-hooks.json", encoded, paths.MaxConfigFileBytes); err != nil {
		return nil, err
	}
	return encoded, nil
}

func (s *JSONSettingsStore) writeAgyHooksBackup(path string, b agyHooksBackup) error {
	encoded, err := encodeAgyHooksBackup(b)
	if err != nil {
		return err
	}
	return s.writeAtomic(path, encoded, 0o600)
}

func rollbackFileBytes(targetPath string, hadOriginal bool, origBytes []byte, perm os.FileMode) {
	_ = rollbackFileBytesErr(targetPath, hadOriginal, origBytes, perm)
}

func rollbackFileBytesErr(targetPath string, hadOriginal bool, origBytes []byte, perm os.FileMode) error {
	if hadOriginal {
		return writeAtomicWithPerm(targetPath, origBytes, perm)
	}
	if err := os.Remove(targetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func currentTimeRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}
