package i18n

import (
	"embed"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

//go:embed locales/*.json
var embeddedLocales embed.FS

type catalogSnapshot struct {
	catalogs map[string]map[string]string
	loaded   map[string]bool
}

func cloneCatalogSnapshot(src *catalogSnapshot) *catalogSnapshot {
	if src == nil {
		return &catalogSnapshot{
			catalogs: make(map[string]map[string]string, 2),
			loaded:   make(map[string]bool, 2),
		}
	}
	cats := make(map[string]map[string]string, len(src.catalogs)+1)
	for k, v := range src.catalogs {
		cats[k] = v
	}
	loaded := make(map[string]bool, len(src.loaded)+1)
	for k, v := range src.loaded {
		loaded[k] = v
	}
	return &catalogSnapshot{
		catalogs: cats,
		loaded:   loaded,
	}
}

// EmbedTranslator serves embedded 5-language catalogs with optional external JSON overrides.
// Catalog JSON files are parsed lazily per requested locale outside any mutex and published
// via atomic.Pointer immutable snapshots so lock-free MemoryOnlyView reads never block or hit disk.
type EmbedTranslator struct {
	mu            sync.Mutex
	snap          atomic.Pointer[catalogSnapshot]
	embSnap       atomic.Pointer[catalogSnapshot]
	embeddedFiles map[string]string
	customFiles   map[string]string
	readFile      func(string) ([]byte, error)
}

func readBoundedCustomLocale(path string) ([]byte, error) {
	return paths.ReadBoundedRegularFile(path, paths.BoundedReadOptions{
		MaxBytes: paths.MaxLocaleFileBytes,
	})
}

// NewEmbedTranslator creates a translator backed by embedded en/zh-CN/zh-TW/ja/ko catalogs
// and overlays any *.json files found under customLocalesDir.
func NewEmbedTranslator(customLocalesDir string) (*EmbedTranslator, error) {
	return NewEmbedTranslatorWithReadFile(customLocalesDir, readBoundedCustomLocale)
}

// NewEmbedTranslatorWithReadFile creates a translator with a custom external pack reader (useful for tests).
func NewEmbedTranslatorWithReadFile(customLocalesDir string, readFile func(string) ([]byte, error)) (*EmbedTranslator, error) {
	if readFile == nil {
		readFile = readBoundedCustomLocale
	}
	entries, err := fs.ReadDir(embeddedLocales, "locales")
	if err != nil {
		return nil, fmt.Errorf("read embedded locales: %w", err)
	}
	embeddedFiles := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		tag := canonicalizeTag(strings.TrimSuffix(entry.Name(), ".json"))
		if tag != "" {
			embeddedFiles[tag] = "locales/" + entry.Name()
		}
	}

	var customFiles map[string]string
	if customLocalesDir != "" {
		if dirEntries, dErr := os.ReadDir(customLocalesDir); dErr == nil && len(dirEntries) > 0 {
			customFiles = make(map[string]string, len(dirEntries))
			for _, entry := range dirEntries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				tag := canonicalizeTag(strings.TrimSuffix(entry.Name(), ".json"))
				if tag != "" {
					customFiles[tag] = filepath.Join(customLocalesDir, entry.Name())
				}
			}
		}
	}

	tr := &EmbedTranslator{
		embeddedFiles: embeddedFiles,
		customFiles:   customFiles,
		readFile:      readFile,
	}
	tr.snap.Store(cloneCatalogSnapshot(nil))
	tr.embSnap.Store(cloneCatalogSnapshot(nil))
	return tr, nil
}

func (t *EmbedTranslator) ensureCatalogLoaded(tag string) map[string]string {
	if tag == "" {
		return nil
	}
	if s := t.snap.Load(); s != nil && s.loaded[tag] {
		return s.catalogs[tag]
	}

	// Read embedded and optional external custom pack OUTSIDE any lock.
	var merged map[string]string
	if embPath, ok := t.embeddedFiles[tag]; ok {
		if raw, err := embeddedLocales.ReadFile(embPath); err == nil {
			if msgs, pErr := parseLocaleJSON(raw); pErr == nil {
				merged = msgs
			}
		}
	}
	if customPath, ok := t.customFiles[tag]; ok {
		if raw, err := t.readFile(customPath); err == nil {
			if msgs, pErr := parseLocaleJSON(raw); pErr == nil {
				if merged == nil {
					merged = msgs
				} else {
					for k, v := range msgs {
						merged[k] = v
					}
				}
			}
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.snap.Load()
	if cur != nil && cur.loaded[tag] {
		return cur.catalogs[tag]
	}
	next := cloneCatalogSnapshot(cur)
	next.loaded[tag] = true
	if merged != nil {
		next.catalogs[tag] = merged
	}
	t.snap.Store(next)
	return merged
}

// MemoryOnlyView returns a pure in-memory, lock-free layout.Translator backed by the published
// atomic snapshot and in-memory embed.FS. It never waits on EmbedTranslator.mu and never performs os.ReadFile.
func (t *EmbedTranslator) MemoryOnlyView() layout.Translator {
	return memoryOnlyTranslatorView{parent: t}
}

var _ port.MemoryOnlyTranslator = (*EmbedTranslator)(nil)

type memoryOnlyTranslatorView struct {
	parent *EmbedTranslator
}

func (v memoryOnlyTranslatorView) Text(locale, key string, data map[string]any) string {
	tmpl := v.lookup(locale, key)
	return interpolate(tmpl, data)
}

func (v memoryOnlyTranslatorView) HUD(locale, hudLocale, key string, data map[string]any) string {
	eff := strings.TrimSpace(hudLocale)
	if eff == "" || strings.EqualFold(eff, "inherit") {
		eff = locale
	}
	return v.Text(eff, key, data)
}

func (v memoryOnlyTranslatorView) HasLocaleCatalog(tag string) bool {
	if v.parent == nil || isUnsetOrPOSIXLocale(tag) {
		return false
	}
	norm := canonicalizeTag(tag)
	if norm == "" {
		return false
	}
	snap := v.parent.snap.Load()
	checkKey := func(k string) bool {
		if _, ok := v.parent.embeddedFiles[k]; ok {
			return true
		}
		if snap != nil && snap.loaded[k] && snap.catalogs[k] != nil {
			return true
		}
		return false
	}
	if checkKey(norm) {
		return true
	}
	if base, _, ok := strings.Cut(norm, "-"); ok && base != "" {
		if base == "zh" {
			return checkKey("zh-CN")
		}
		return checkKey(base)
	}
	return false
}

func (v memoryOnlyTranslatorView) ResolveLocale(configured string, env map[string]string) string {
	return resolveLocaleWithChecker(configured, env, v.HasLocaleCatalog)
}

func (v memoryOnlyTranslatorView) lookup(locale, key string) string {
	if v.parent == nil {
		return key
	}
	tag := canonicalizeTag(locale)
	for _, cand := range fallbackChain(tag) {
		if cat := v.ensureMemoryCatalog(cand); cat != nil {
			if val, exists := cat[key]; exists && val != "" {
				return val
			}
		}
	}
	return key
}

func (v memoryOnlyTranslatorView) ensureMemoryCatalog(tag string) map[string]string {
	if tag == "" || v.parent == nil {
		return nil
	}
	if s := v.parent.snap.Load(); s != nil && s.loaded[tag] {
		return s.catalogs[tag]
	}
	if es := v.parent.embSnap.Load(); es != nil && es.loaded[tag] {
		return es.catalogs[tag]
	}
	embPath, ok := v.parent.embeddedFiles[tag]
	if !ok {
		return nil
	}
	var msgs map[string]string
	if raw, err := embeddedLocales.ReadFile(embPath); err == nil {
		if parsed, pErr := parseLocaleJSON(raw); pErr == nil {
			msgs = parsed
		}
	}
	for {
		cur := v.parent.embSnap.Load()
		if cur != nil && cur.loaded[tag] {
			return cur.catalogs[tag]
		}
		next := cloneCatalogSnapshot(cur)
		next.loaded[tag] = true
		if msgs != nil {
			next.catalogs[tag] = msgs
		}
		if v.parent.embSnap.CompareAndSwap(cur, next) {
			return msgs
		}
	}
}

func parseLocaleJSON(raw []byte) (map[string]string, error) {
	// Fast path: flat {"key": "value"} string catalog (all built-in catalogs) via Go 1.27 json/v2.
	var flat map[string]string
	if err := jsonv2.Unmarshal(raw, &flat); err == nil {
		return flat, nil
	}
	// Fallback for external packs mixing string entries and go-i18n {"other": "..."} objects.
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rawMap))
	for k, v := range rawMap {
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			out[k] = s
			continue
		}
		var obj struct {
			Other string `json:"other"`
		}
		if err := json.Unmarshal(v, &obj); err == nil && obj.Other != "" {
			out[k] = obj.Other
		}
	}
	return out, nil
}

// Text resolves a diagnostic or UI message in the requested locale using the fallback chain:
// targetLocale -> baseLang -> en -> key.
func (t *EmbedTranslator) Text(locale, key string, data map[string]any) string {
	tmpl := t.lookup(locale, key)
	return interpolate(tmpl, data)
}

// HUD resolves a short HUD label using hudLocale, falling back to locale when hudLocale is "" or "inherit".
func (t *EmbedTranslator) HUD(locale, hudLocale, key string, data map[string]any) string {
	eff := strings.TrimSpace(hudLocale)
	if eff == "" || strings.EqualFold(eff, "inherit") {
		eff = locale
	}
	return t.Text(eff, key, data)
}

// HasLocaleCatalog reports whether tag (or its base language) has a known embedded or indexed
// custom catalog strictly in memory without performing any disk I/O.
func (t *EmbedTranslator) HasLocaleCatalog(tag string) bool {
	if t == nil || isUnsetOrPOSIXLocale(tag) {
		return false
	}
	norm := canonicalizeTag(tag)
	if norm == "" {
		return false
	}
	checkKey := func(k string) bool {
		if _, ok := t.embeddedFiles[k]; ok {
			return true
		}
		if _, ok := t.customFiles[k]; ok {
			return true
		}
		return false
	}
	if checkKey(norm) {
		return true
	}
	if base, _, ok := strings.Cut(norm, "-"); ok && base != "" {
		if base == "zh" {
			return checkKey("zh-CN")
		}
		return checkKey(base)
	}
	return false
}

// ResolveLocale normalizes configured or environment locale tags (e.g., zh_CN.UTF-8 -> zh-CN).
func (t *EmbedTranslator) ResolveLocale(configured string, env map[string]string) string {
	return resolveLocaleWithChecker(configured, env, t.HasLocaleCatalog)
}

func isUnsetOrPOSIXLocale(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "auto") {
		return true
	}
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	low := strings.ToLower(strings.TrimSpace(s))
	return low == "" || low == "c" || low == "posix"
}

func resolveLocaleWithChecker(configured string, env map[string]string, hasCatalog func(string) bool) string {
	cfg := strings.TrimSpace(configured)
	if cfg != "" && !strings.EqualFold(cfg, "auto") {
		if norm := canonicalizeTag(cfg); norm != "" {
			return norm
		}
	}
	tryCandidate := func(raw string) (string, bool) {
		if isUnsetOrPOSIXLocale(raw) {
			return "", false
		}
		norm := canonicalizeTag(raw)
		if norm == "" {
			return "", false
		}
		if hasCatalog != nil && !hasCatalog(raw) {
			return "", false
		}
		return norm, true
	}
	if env != nil {
		for _, k := range []string{"AGENT_HUD_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
			if norm, ok := tryCandidate(env[k]); ok {
				return norm
			}
		}
		if langList := strings.TrimSpace(env["LANGUAGE"]); langList != "" {
			for _, part := range strings.Split(langList, ":") {
				if norm, ok := tryCandidate(part); ok {
					return norm
				}
			}
		}
		if norm, ok := tryCandidate(env["AGENT_HUD_SYSTEM_LOCALE"]); ok {
			return norm
		}
	}
	return "en"
}

func (t *EmbedTranslator) lookup(locale, key string) string {
	if t == nil {
		return key
	}
	tag := canonicalizeTag(locale)
	for _, cand := range fallbackChain(tag) {
		if cat := t.ensureCatalogLoaded(cand); cat != nil {
			if val, exists := cat[key]; exists && val != "" {
				return val
			}
		}
	}
	return key
}

func fallbackChain(tag string) []string {
	var chain []string
	add := func(s string) {
		if s == "" {
			return
		}
		for _, existing := range chain {
			if existing == s {
				return
			}
		}
		chain = append(chain, s)
	}

	add(tag)
	if base, _, ok := strings.Cut(tag, "-"); ok {
		if base == "zh" {
			add("zh-CN")
		} else {
			add(base)
		}
	}
	add("en")
	return chain
}

func canonicalizeTag(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip encoding / modifier suffixes like ".UTF-8" or "@euro".
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ReplaceAll(s, "_", "-")
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "zh-hant") {
		return "zh-TW"
	}
	if strings.HasPrefix(low, "zh-hans") {
		return "zh-CN"
	}
	switch low {
	case "c", "posix":
		return "en"
	case "zh", "zh-cn", "zh-sg":
		return "zh-CN"
	case "zh-tw", "zh-hk", "zh-mo":
		return "zh-TW"
	case "ja", "ja-jp":
		return "ja"
	case "ko", "ko-kr":
		return "ko"
	case "en", "en-us", "en-gb":
		return "en"
	}

	parts := strings.Split(s, "-")
	if len(parts) == 1 {
		return strings.ToLower(parts[0])
	}
	parts[0] = strings.ToLower(parts[0])
	for i := 1; i < len(parts); i++ {
		if len(parts[i]) == 2 {
			parts[i] = strings.ToUpper(parts[i])
		} else if len(parts[i]) == 4 {
			parts[i] = strings.ToUpper(parts[i][:1]) + strings.ToLower(parts[i][1:])
		}
	}
	return strings.Join(parts, "-")
}

func interpolate(tmpl string, data map[string]any) string {
	if len(data) == 0 || !strings.Contains(tmpl, "{{") {
		return tmpl
	}
	out := tmpl
	for k, v := range data {
		out = strings.ReplaceAll(out, "{{."+k+"}}", fmt.Sprint(v))
	}
	return out
}
