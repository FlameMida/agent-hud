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
)

//go:embed locales/*.json
var embeddedLocales embed.FS

// EmbedTranslator serves embedded 5-language catalogs with optional external JSON overrides.
// Catalog JSON files are parsed lazily per requested locale to keep one-shot render startup sub-millisecond.
type EmbedTranslator struct {
	mu            sync.RWMutex
	catalogs      map[string]map[string]string
	loaded        map[string]bool
	embeddedFiles map[string]string
	customFiles   map[string]string
}

// NewEmbedTranslator creates a translator backed by embedded en/zh-CN/zh-TW/ja/ko catalogs
// and overlays any *.json files found under customLocalesDir.
func NewEmbedTranslator(customLocalesDir string) (*EmbedTranslator, error) {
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

	return &EmbedTranslator{
		catalogs:      make(map[string]map[string]string, 2),
		loaded:        make(map[string]bool, 2),
		embeddedFiles: embeddedFiles,
		customFiles:   customFiles,
	}, nil
}

func (t *EmbedTranslator) ensureCatalogLoaded(tag string) map[string]string {
	if tag == "" {
		return nil
	}
	t.mu.RLock()
	if t.loaded[tag] {
		cat := t.catalogs[tag]
		t.mu.RUnlock()
		return cat
	}
	t.mu.RUnlock()

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.loaded[tag] {
		return t.catalogs[tag]
	}
	t.loaded[tag] = true

	var merged map[string]string
	if embPath, ok := t.embeddedFiles[tag]; ok {
		if raw, err := embeddedLocales.ReadFile(embPath); err == nil {
			if msgs, pErr := parseLocaleJSON(raw); pErr == nil {
				merged = msgs
			}
		}
	}
	if customPath, ok := t.customFiles[tag]; ok {
		if raw, err := os.ReadFile(customPath); err == nil {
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
	if merged != nil {
		t.catalogs[tag] = merged
	}
	return merged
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

// ResolveLocale normalizes configured or environment locale tags (e.g., zh_CN.UTF-8 -> zh-CN).
func (t *EmbedTranslator) ResolveLocale(configured string, env map[string]string) string {
	cfg := strings.TrimSpace(configured)
	if cfg != "" && !strings.EqualFold(cfg, "auto") {
		if norm := canonicalizeTag(cfg); norm != "" {
			return norm
		}
	}
	if env != nil {
		for _, k := range []string{"AGENT_HUD_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
			if raw := strings.TrimSpace(env[k]); raw != "" {
				if norm := canonicalizeTag(raw); norm != "" {
					return norm
				}
			}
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
	switch low {
	case "c", "posix":
		return "en"
	case "zh", "zh-cn", "zh-sg", "zh-hans", "zh-hans-cn":
		return "zh-CN"
	case "zh-tw", "zh-hk", "zh-mo", "zh-hant", "zh-hant-tw":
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
