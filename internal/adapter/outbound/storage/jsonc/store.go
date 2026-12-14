package jsonc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/tailscale/hujson"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
	"github.com/FlameMida/agent-hud/schemas"
)

const (
	defaultSchemaURL      = "https://github.com/FlameMida/agent-hud/schemas/config.schema.json"
	defaultConfigHeader   = "// agent-hud configuration (JSONC — comments are preserved on edits)\n"
	defaultConfigTemplate = `// agent-hud configuration (JSONC — comments are preserved on CLI edits)
{
  "preset": "full",
  "locale": "en",
  "hudLocale": "inherit"
}
`
)

// Store reads and losslessly edits global config.jsonc and workspace .agent-hud.jsonc.
type Store struct {
	configDir string
}

// NewStore creates a JSONC config store rooted at configDir.
func NewStore(configDir string) *Store {
	return &Store{configDir: configDir}
}

func (s *Store) globalPaths() (cfgPath, undoPath string) {
	return filepath.Join(s.configDir, "config.jsonc"), filepath.Join(s.configDir, "config.undo.jsonc")
}

func (s *Store) projectPaths(cwd string) (cfgPath, undoPath string) {
	return filepath.Join(cwd, ".agent-hud.jsonc"), filepath.Join(cwd, ".agent-hud.undo.jsonc")
}

func (s *Store) targetPaths(targetProject bool, cwd string) (cfgPath, undoPath string, err error) {
	if targetProject {
		if strings.TrimSpace(cwd) == "" {
			return "", "", fmt.Errorf("workspace cwd is required for --project config")
		}
		p, u := s.projectPaths(cwd)
		return p, u, nil
	}
	if strings.TrimSpace(s.configDir) == "" {
		return "", "", fmt.Errorf("config directory is not configured")
	}
	p, u := s.globalPaths()
	return p, u, nil
}

// LoadEffective reads global config (or overridePath) and merges workspace .agent-hud.jsonc safely.
func (s *Store) LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	base, _ := config.PresetProfile("full")

	globalPath := overridePath
	if globalPath == "" && s.configDir != "" {
		globalPath = filepath.Join(s.configDir, "config.jsonc")
	}

	effective := base
	if globalPath != "" {
		raw, err := os.ReadFile(globalPath)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return base, nil, fmt.Errorf("read config %s: %w", globalPath, err)
			}
		} else {
			parsed, _, pErr := parseProfileJSONC(raw)
			if pErr != nil {
				return base, nil, fmt.Errorf("parse config %s: %w", globalPath, pErr)
			}
			effective = applyGlobalProfile(base, parsed)
		}
	}

	if overridePath != "" || strings.TrimSpace(cwd) == "" {
		return effective, nil, nil
	}

	wsPath := filepath.Join(cwd, ".agent-hud.jsonc")
	wsRaw, err := os.ReadFile(wsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return effective, nil, nil
		}
		return effective, nil, fmt.Errorf("read workspace config %s: %w", wsPath, err)
	}

	wsProfile, hasCustomKey, pErr := parseProfileJSONC(wsRaw)
	if pErr != nil {
		return effective, nil, fmt.Errorf("parse workspace config %s: %w", wsPath, pErr)
	}
	merged, warnings := config.MergeWorkspaceOverlay(effective, wsProfile, hasCustomKey)
	for i := range warnings {
		warnings[i].SourcePath = wsPath
	}
	return merged, warnings, nil
}

func applyGlobalProfile(base, loaded config.Profile) config.Profile {
	// Reuse MergeWorkspaceOverlay for non-custom fields, then copy global CustomSegments explicitly.
	merged, _ := config.MergeWorkspaceOverlay(base, loaded, false)
	if len(loaded.CustomSegments) > 0 {
		merged.CustomSegments = make(map[string]config.CustomSegmentSpec, len(loaded.CustomSegments))
		for k, v := range loaded.CustomSegments {
			merged.CustomSegments[k] = v
		}
	}
	if len(loaded.HostOverrides) > 0 {
		for h, ov := range loaded.HostOverrides {
			if ov != nil && len(ov.CustomSegments) > 0 {
				if merged.HostOverrides == nil {
					merged.HostOverrides = make(map[string]*config.Profile)
				}
				if merged.HostOverrides[h] == nil {
					cp := *ov
					merged.HostOverrides[h] = &cp
				} else {
					merged.HostOverrides[h].CustomSegments = ov.CustomSegments
				}
			}
		}
	}
	return merged
}

// parseProfileJSONC reads a profile out of config.jsonc. It accepts every document the editors
// here accept (see Parse).
func parseProfileJSONC(raw []byte) (config.Profile, bool, error) {
	v, err := Parse(raw)
	if err != nil {
		return config.Profile{}, false, err
	}
	hasCustom := v.Find("/customSegments") != nil

	std := v.Clone()
	std.Standardize()

	var p config.Profile
	if err := json.Unmarshal(std.Pack(), &p); err != nil {
		return config.Profile{}, hasCustom, err
	}
	return p, hasCustom, nil
}

// Set validates all assignments up front, backs up the prior file for Undo, and updates JSONC in-place
// while preserving comments and blank lines. A setting that already has the value it is given is
// left as it is written, and a command that changes nothing writes nothing.
func (s *Store) Set(targetProject bool, cwd string, kvs map[string]string) error {
	if len(kvs) == 0 {
		return fmt.Errorf("no config assignments provided")
	}
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}

	keys := make([]string, 0, len(kvs))
	for k := range kvs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	type validatedOp struct {
		ptr string
		val any
		// askedFor is the value as typed when that is a JSON document of its own, else nil.
		askedFor []byte
	}
	ops := make([]validatedOp, 0, len(keys))
	for _, k := range keys {
		ptr, typed, vErr := config.ValidateAndCoerceSet(k, kvs[k], targetProject)
		if vErr != nil {
			return vErr
		}
		ops = append(ops, validatedOp{ptr: ptr, val: typed, askedFor: typedDocument(kvs[k], typed)})
	}

	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	src := origBytes
	if !exists || len(strings.TrimSpace(string(src))) == 0 {
		src = []byte("{\n}\n")
	}

	// From a private copy, as Unset and SaveDraft parse theirs. A document aliases the bytes it was
	// parsed from, and an edit that removes a member writes into them (Unset says how); origBytes is
	// what the undo backup holds and what the result is compared with. Set only swaps values and
	// appends members, so none of its edits does today; the copy keeps the three paths alike, so that
	// an edit added here cannot corrupt the backup unnoticed.
	doc, err := Parse(bytes.Clone(src))
	if err != nil {
		return fmt.Errorf("parse %s: %w", cfgPath, err)
	}

	for _, op := range ops {
		// A setting that already holds the value as typed is left as it is written, whatever the
		// coercion makes of that value. Rows typed in the row shorthand [["git","quota"]] are handed
		// on as [{"left":["git","quota"]}] and 85.0 as 85, so a file compared with the coerced value
		// alone would have the very value it holds replaced, to no effect but the loss of the
		// shorthand and of the comments inside it.
		if len(op.askedFor) > 0 && holdsDocumentAt(&doc, op.ptr, op.askedFor) {
			continue
		}
		if err := setPointerLossless(&doc, op.ptr, op.val); err != nil {
			return fmt.Errorf("apply %s: %w", op.ptr, err)
		}
	}

	// A command that changes nothing writes nothing: the file keeps its time stamp and the undo
	// backup still holds what the last real change replaced.
	packed := doc.Pack()
	if exists && sameDocument(origBytes, packed) {
		return nil
	}
	// Nothing is written that does not read back.
	if _, ok := decodeVerbatimJSONC(packed); !ok {
		return fmt.Errorf("internal error: setting %s would leave %s unreadable; nothing was written", strings.Join(keys, ", "), cfgPath)
	}

	if exists {
		if err := writeFileAtomic(undoPath, origBytes); err != nil {
			return fmt.Errorf("write undo backup: %w", err)
		}
	}
	return writeFileAtomic(cfgPath, doc.Pack())
}

// Unset removes validated keys from JSONC while preserving every comment that does not belong to
// the removed setting itself (removeMember states the rules), so a key that was added by Set and is
// removed again leaves the document as it was. An object that the removal leaves without a member
// and that keeps no comment goes with the setting (removeWithin): the file does not end up with
// the empty "layout": {} of a setting that is gone. One that keeps a comment stays, and so does
// anything behind a name that is written twice.
func (s *Store) Unset(targetProject bool, cwd string, keys []string) error {
	if len(keys) == 0 {
		return fmt.Errorf("no config keys provided")
	}
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}

	ptrs := make([]string, 0, len(keys))
	for _, k := range keys {
		ptr, vErr := config.ValidateUnsetPath(k, targetProject)
		if vErr != nil {
			return vErr
		}
		ptrs = append(ptrs, ptr)
	}

	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	// The document is parsed from a private copy: it aliases the bytes it is parsed from, and
	// removing a member rewrites parts of them in place (the comment an earlier member keeps
	// behind its comma, to begin with). origBytes is what the undo backup must hold, byte for
	// byte, and what the result is checked against, so it must not be what the edit writes into.
	// It used to be parsed in place, and the backup then held a file that no longer parsed.
	doc, err := Parse(bytes.Clone(origBytes))
	if err != nil {
		return fmt.Errorf("parse %s: %w", cfgPath, err)
	}

	// A root that is not an object holds no setting to remove. hujson removes a member by name
	// from whatever object the pointer leads to and is silent when the name is not there, so this
	// used to answer success and leave an array or a scalar as the document.
	if _, isObject := doc.Value.(*hujson.Object); !isObject {
		return fmt.Errorf("cannot unset from %s: the document's root is not a JSON object", cfgPath)
	}

	changed := false
	// The objects that went with their last setting (removePointerReporting).
	var gone []string
	for _, ptr := range ptrs {
		removed, pruned, rErr := removePointerReporting(&doc, ptr)
		if rErr != nil {
			return fmt.Errorf("remove %s: %w", ptr, rErr)
		}
		changed = changed || removed
		gone = append(gone, pruned...)
	}
	if !changed {
		return nil
	}

	// What the document says about every other setting must survive the removal untouched.
	packed := doc.Pack()
	if err := removalPreservesMeaning(origBytes, packed, append(append([]string(nil), ptrs...), gone...)); err != nil {
		return err
	}
	if err := writeFileAtomic(undoPath, origBytes); err != nil {
		return fmt.Errorf("write undo backup: %w", err)
	}
	return writeFileAtomic(cfgPath, packed)
}

// Undo restores the most recent backup captured prior to the last write.
func (s *Store) Undo(targetProject bool, cwd string) error {
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}
	backup, err := os.ReadFile(undoPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no undo backup found at %s", undoPath)
		}
		return err
	}
	return writeFileAtomic(cfgPath, backup)
}

// Reset backs up the current file and writes a clean default JSONC template.
func (s *Store) Reset(targetProject bool, cwd string) error {
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}
	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	if exists {
		if err := writeFileAtomic(undoPath, origBytes); err != nil {
			return fmt.Errorf("write undo backup: %w", err)
		}
	}
	return writeFileAtomic(cfgPath, []byte(defaultConfigTemplate))
}

// SchemaJSON returns the embedded JSON Schema document.
func (s *Store) SchemaJSON() []byte {
	return schemas.ConfigSchemaJSON
}

// LoadEditable loads a single-scope sparse JSONC file and its SHA-256 digest without merging scopes.
func (s *Store) LoadEditable(targetProject bool, cwd string) (port.EditableConfig, error) {
	cfgPath, _, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return port.EditableConfig{}, err
	}
	scope := "global"
	if targetProject {
		scope = "project"
	}
	raw, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return port.EditableConfig{}, err
	}
	if !exists {
		return port.EditableConfig{
			Scope:     scope,
			Path:      cfgPath,
			Exists:    false,
			RawSHA256: "",
		}, nil
	}
	digest := sha256Hex(raw)
	parsed, _, pErr := parseProfileJSONC(raw)
	if pErr != nil {
		return port.EditableConfig{
			Scope:     scope,
			Path:      cfgPath,
			Exists:    true,
			RawSHA256: digest,
		}, fmt.Errorf("parse config %s: %w", cfgPath, pErr)
	}
	return port.EditableConfig{
		Scope:     scope,
		Path:      cfgPath,
		Exists:    true,
		RawSHA256: digest,
		Profile:   parsed,
	}, nil
}

// SaveDraft validates and losslessly persists draft changes under exclusive file lock and SHA-256 optimistic lock.
func (s *Store) SaveDraft(targetProject bool, cwd string, base, draft config.Profile, expectedSHA256 string, force bool) (string, error) {
	if err := config.ValidateProfile(draft, targetProject); err != nil {
		return "", err
	}
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return "", err
	}

	unlock, err := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
	if err != nil {
		return "", fmt.Errorf("acquire config lock: %w", err)
	}
	defer unlock()

	diskBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return "", err
	}
	diskSHA := ""
	if exists {
		diskSHA = sha256Hex(diskBytes)
	}
	if !force && diskSHA != expectedSHA256 {
		return "", fmt.Errorf("%w: %s", port.ErrConfigConflict, cfgPath)
	}

	var outBytes []byte
	if !exists || len(strings.TrimSpace(string(diskBytes))) == 0 {
		outBytes, err = buildFreshJSONC(draft)
		if err != nil {
			return "", err
		}
	} else {
		// From a private copy, for the reason Unset gives: diskBytes is written back as the undo
		// backup and compared with the result, and the edit rewrites the bytes it parses.
		doc, parseErr := Parse(bytes.Clone(diskBytes))
		var diskProfile config.Profile
		var profErr error
		if parseErr == nil {
			diskProfile, _, profErr = parseProfileJSONC(diskBytes)
		}
		if parseErr != nil || profErr != nil {
			if !force {
				if parseErr != nil {
					return "", fmt.Errorf("parse %s: %w", cfgPath, parseErr)
				}
				return "", fmt.Errorf("parse %s: %w", cfgPath, profErr)
			}
			// Corrupt disk file under force=true: rebuild valid JSONC with $schema after backing up raw corrupt bytes.
			rebuilt := config.CloneProfile(draft)
			if rebuilt.Schema == "" {
				rebuilt.Schema = defaultSchemaURL
			}
			outBytes, err = buildFreshJSONC(rebuilt)
			if err != nil {
				return "", err
			}
		} else {
			// Compute minimal diff against actual disk profile so force=true converges cleanly
			// while preserving 100% of existing comments, blank lines, and shorthand arrays.
			ops := config.DiffProfile(diskProfile, draft)
			// removed lists what the removal check has to account for: every setting a remove
			// operation names and the objects that went with their last setting. onlyRemoved
			// comes from the operations alone. The length of removed is the wrong signal for
			// it: it counts pruned objects, which are not operations, and says nothing about
			// the settings the draft changes. The two lengths agree exactly when the draft
			// changes as many settings as the removals empty objects, and a Studio session
			// that changes one field and decrements the padding to 0 is just that shape; the
			// check then compared the document with the edit applied against the document
			// without it and refused a save that changed nothing it should not. In the other
			// direction, a removal that prunes nothing (a top-level setting, or an object that
			// keeps a comment) made the lengths differ and skipped the check altogether.
			removed := make([]string, 0, len(ops))
			onlyRemoved := true
			for _, op := range ops {
				if op.Remove {
					// The same comment rules as an unset: what the setting leaves behind stays, and
					// an object left without a member and without a comment goes with the setting.
					_, pruned, rErr := removePointerReporting(&doc, op.Pointer)
					if rErr != nil {
						return "", fmt.Errorf("remove %s: %w", op.Pointer, rErr)
					}
					removed = append(removed, op.Pointer)
					removed = append(removed, pruned...)
					continue
				}
				onlyRemoved = false
				if sErr := setPointerLossless(&doc, op.Pointer, op.Value); sErr != nil {
					return "", fmt.Errorf("apply %s: %w", op.Pointer, sErr)
				}
			}
			outBytes = doc.Pack()
			// Nothing is written that does not read back. A draft that only removes settings must
			// leave every other setting meaning what it meant on disk.
			if onlyRemoved {
				if mErr := removalPreservesMeaning(diskBytes, outBytes, removed); mErr != nil {
					return "", mErr
				}
			} else if _, ok := decodeVerbatimJSONC(outBytes); !ok {
				return "", fmt.Errorf("internal error: saving the draft would leave %s unreadable; nothing was written", cfgPath)
			}
		}
	}

	// A draft that changes nothing writes nothing: the file keeps its time stamp and the undo
	// backup still holds what the last real change replaced. It used to be written out again
	// as it was, with the undo backup replaced by the very content it was there to bring back.
	if exists && sameDocument(diskBytes, outBytes) {
		return diskSHA, nil
	}

	if exists {
		if err := writeFileAtomic(undoPath, diskBytes); err != nil {
			return "", fmt.Errorf("write undo backup: %w", err)
		}
	}
	if err := writeFileAtomic(cfgPath, outBytes); err != nil {
		return "", err
	}
	return sha256Hex(outBytes), nil
}

func buildFreshJSONC(draft config.Profile) ([]byte, error) {
	doc, err := hujson.Parse([]byte(defaultConfigHeader + "{\n}\n"))
	if err != nil {
		return nil, err
	}
	ops := config.DiffProfile(config.Profile{}, draft)
	for _, op := range ops {
		if op.Remove {
			continue
		}
		if err := setPointerLossless(&doc, op.Pointer, op.Value); err != nil {
			return nil, fmt.Errorf("apply %s: %w", op.Pointer, err)
		}
	}
	doc.Format()
	return doc.Pack(), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func setPointerLossless(doc *hujson.Value, ptr string, val any) error {
	tokens := splitJSONPointer(ptr)
	if len(tokens) == 0 {
		return fmt.Errorf("empty JSON pointer")
	}

	// Walk down existing ancestor objects. Duplicate names resolve to the LAST member, the one a
	// JSON decoder honors (hujson's Find would return the first).
	eol := lineEnding(doc)
	cur := doc
	for i := 0; i < len(tokens); i++ {
		obj, ok := cur.Value.(*hujson.Object)
		if !ok {
			return fmt.Errorf("ancestor at depth %d is not a JSON object", i)
		}
		key := tokens[i]

		// If the target leaf already exists, swap only its Value in-place so all BeforeExtra and
		// AfterExtra comments (including inline comments on the same line) remain untouched.
		if idx := lastMember(obj, key); idx >= 0 {
			if i == len(tokens)-1 {
				parsedVal, pErr := parseIndentedValue(val, strings.Repeat("  ", len(tokens)))
				if pErr != nil {
					return pErr
				}
				if sameSetting(&obj.Members[idx].Value, &parsedVal) {
					return nil
				}
				useLineEnding(&parsedVal, eol)
				obj.Members[idx].Value.Value = parsedVal.Value
				return nil
			}
			cur = &obj.Members[idx].Value
			continue
		}

		// Insert the missing subtree with clean local 2-space indentation without reformatting
		// unrelated sections of the user's JSONC document.
		nested := val
		for j := len(tokens) - 1; j > i; j-- {
			nested = map[string]any{tokens[j]: nested}
		}

		depth := i + 1
		memberIndent := strings.Repeat("  ", depth)
		parentIndent := strings.Repeat("  ", depth-1)

		quotedKey, err := json.Marshal(key)
		if err != nil {
			return err
		}
		parsedVal, err := parseIndentedValue(nested, memberIndent)
		if err != nil {
			return err
		}
		useLineEnding(&parsedVal, eol)

		// A comment that shared the last line of the document with the current last member belongs
		// to that member, not to the one appended below: hand it back before anything is emitted
		// after it. One the object kept on the line of its opening brace belongs to the object: it
		// is written in front of the first member instead, on that same line. A trailing comma
		// moves to the member appended last, so the document keeps its style.
		comma := inheritedComma(obj)
		header := takeBraceLineComment(obj, eol)
		peelEndOfLineComment(obj)

		obj.Members = append(obj.Members, hujson.ObjectMember{
			// The new member starts on a line of its own, whatever the last member keeps behind
			// its value: the comma is written after that, so it ends up on the comma's line, where
			// the document had it.
			Name: hujson.Value{
				BeforeExtra: hujson.Extra(header + eol + memberIndent),
				Value:       hujson.Literal(quotedKey),
			},
			Value: hujson.Value{
				BeforeExtra: hujson.Extra(" "),
				Value:       parsedVal.Value,
				AfterExtra:  comma,
			},
		})
		// The line break and indentation in front of the object's closing brace.
		ensureClosingNewline(obj, eol+parentIndent)
		return nil
	}
	return nil
}

// sameSetting reports whether the member already holds the value the coercion hands on. A setting
// that is set to the value it already has is then left exactly as it is written: re-encoding it
// would drop the comments inside an array or an object and normalize its layout, to no effect.
// Store.Set also compares the member with the value as typed (holdsDocumentAt), which covers a
// file that holds the shorthand the coercion has unfolded.
//
// Both values are decoded with their numbers kept verbatim before they are compared, so "2" and
// "2.0" are different (the document then gets the literal that was asked for), while two spellings
// of one string (an escaped "ja" and "ja") are the same and the user's is kept. A value that
// cannot be decoded is never the same, so it is replaced.
func sameSetting(existing, parsed *hujson.Value) bool {
	return holdsDocument(existing, parsed.Pack())
}

// holdsDocumentAt reports whether the member at ptr already is the JSON document raw. The member
// is looked up the way setPointerLossless edits it: through the LAST of duplicate names, the one a
// JSON reader honors. A pointer that leads to no existing member holds nothing.
func holdsDocumentAt(doc *hujson.Value, ptr string, raw []byte) bool {
	tokens := splitJSONPointer(ptr)
	cur := doc
	for i, key := range tokens {
		obj, ok := cur.Value.(*hujson.Object)
		if !ok {
			return false
		}
		idx := lastMember(obj, key)
		if idx < 0 {
			return false
		}
		if i == len(tokens)-1 {
			return holdsDocument(&obj.Members[idx].Value, raw)
		}
		cur = &obj.Members[idx].Value
	}
	return false
}

// typedDocument returns the value as typed when that is a JSON document of its own, and nil when
// it is not. The text of a string setting is not one: it is the value itself, quotes included
// (`locale="ja"` sets the string "ja" with its quotes). An array, an object, a number or a boolean
// typed on the command line is the document the user asked for, and the coercion may hand it on in
// another shape (rows: the shorthand [["git","quota"]] becomes [{"left":["git","quota"]}]), so the
// file is compared with the typed one as well as with the coerced one. A list that is not JSON
// ("git,quota") has no document: the file is compared with the coerced value, as before.
func typedDocument(raw string, typed any) []byte {
	if _, isText := typed.(string); isText {
		return nil
	}
	if _, ok := decodeVerbatim([]byte(raw)); !ok {
		return nil
	}
	return []byte(raw)
}

// holdsDocument reports whether the member value existing already is the JSON document raw: both
// decoded as a JSON reader sees them, comments apart and with their numbers kept as written, so
// "2" and "2.0" are different while two spellings of one string are the same. A value that cannot
// be decoded is never the same, so it is replaced.
func holdsDocument(existing *hujson.Value, raw []byte) bool {
	a, ok := decodeVerbatimJSONC(existing.Pack())
	if !ok {
		return false
	}
	b, ok := decodeVerbatimJSONC(raw)
	return ok && reflect.DeepEqual(a, b)
}

// sameDocument reports whether two JSONC documents mean the same thing, comments, whitespace and
// the spelling of numbers apart.
func sameDocument(a, b []byte) bool {
	x, ok := decodeVerbatimJSONC(a)
	if !ok {
		return false
	}
	y, ok := decodeVerbatimJSONC(b)
	return ok && reflect.DeepEqual(x, y)
}

// decodeVerbatimJSONC strips what JSONC allows beyond JSON and decodes the rest with its numbers
// kept as written.
func decodeVerbatimJSONC(raw []byte) (any, bool) {
	strict, err := StandardizeToJSON(raw)
	if err != nil {
		return nil, false
	}
	return decodeVerbatim(strict)
}

// decodeVerbatim decodes one JSON document with numbers kept as written. Anything behind that one
// document makes the input no document at all.
func decodeVerbatim(raw []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if rest, err := io.ReadAll(dec.Buffered()); err != nil || len(bytes.TrimSpace(rest)) > 0 {
		return nil, false
	}
	return v, true
}

func parseIndentedValue(val any, prefixIndent string) (hujson.Value, error) {
	encoded, err := json.MarshalIndent(val, prefixIndent, "  ")
	if err != nil {
		return hujson.Value{}, err
	}
	return hujson.Parse(encoded)
}

func splitJSONPointer(ptr string) []string {
	trimmed := strings.TrimPrefix(ptr, "/")
	if trimmed == "" {
		return nil
	}
	raw := strings.Split(trimmed, "/")
	out := make([]string, len(raw))
	for i, tok := range raw {
		tok = strings.ReplaceAll(tok, "~1", "/")
		tok = strings.ReplaceAll(tok, "~0", "~")
		out[i] = tok
	}
	return out
}

func readFileOrEmpty(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return b, true, nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agent-hud-cfg-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
