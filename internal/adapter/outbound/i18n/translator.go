package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed locales/*.json
var embeddedLocales embed.FS

// EmbedTranslator serves embedded 5-language catalogs with optional external JSON overrides.
type EmbedTranslator struct {
	catalogs map[string]map[string]string
}

// NewEmbedTranslator creates a translator backed by embedded en/zh-CN/zh-TW/ja/ko catalogs
// and overlays any *.json files found under customLocalesDir.
func NewEmbedTranslator(customLocalesDir string) (*EmbedTranslator, error) {
	tr := &EmbedTranslator{
		catalogs: make(map[string]map[string]string),
	}

	entries, err := fs.ReadDir(embeddedLocales, "locales")
	if err != nil {
		return nil, fmt.Errorf("read embedded locales: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, rErr := embeddedLocales.ReadFile("locales/" + entry.Name())
		if rErr != nil {
			return nil, fmt.Errorf("read embedded locale %s: %w", entry.Name(), rErr)
		}
		tag := canonicalizeTag(strings.TrimSuffix(entry.Name(), ".json"))
		msgs, pErr := parseLocaleJSON(raw)
		if pErr != nil {
			return nil, fmt.Errorf("parse embedded locale %s: %w", entry.Name(), pErr)
		}
		tr.mergeCatalog(tag, msgs)
	}

	if customLocalesDir != "" {
		dirEntries, dErr := os.ReadDir(customLocalesDir)
		if dErr == nil {
			for _, entry := range dirEntries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				raw, rErr := os.ReadFile(filepath.Join(customLocalesDir, entry.Name()))
				if rErr != nil {
					continue
				}
				msgs, pErr := parseLocaleJSON(raw)
				if pErr != nil {
					continue
				}
				tag := canonicalizeTag(strings.TrimSuffix(entry.Name(), ".json"))
				tr.mergeCatalog(tag, msgs)
			}
		}
	}

	return tr, nil
}

func (t *EmbedTranslator) mergeCatalog(tag string, msgs map[string]string) {
	if tag == "" {
		return
	}
	dst, ok := t.catalogs[tag]
	if !ok {
		dst = make(map[string]string, len(msgs))
		t.catalogs[tag] = dst
	}
	for k, v := range msgs {
		dst[k] = v
	}
}

func parseLocaleJSON(raw []byte) (map[string]string, error) {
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
		// Also support go-i18n message object form {"other": "..."}.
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
		if cat, ok := t.catalogs[cand]; ok {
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
