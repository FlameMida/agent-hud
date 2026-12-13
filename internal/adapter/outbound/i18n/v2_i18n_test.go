package i18n_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFiveLanguageV2KeysPresentAndNonEmpty(t *testing.T) {
	langs := []string{"en", "zh-CN", "zh-TW", "ja", "ko"}
	v2Keys := []string{
		"hud.config_undo_recovered_notice",
		"doctor.pi_legacy_npm_notice",
		"doctor.daemon_mismatch_notice",
		"doctor.fix_summary",
	}

	for _, lang := range langs {
		raw, err := os.ReadFile(filepath.Join("locales", lang+".json"))
		if err != nil {
			t.Fatalf("read locales/%s.json: %v", lang, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("parse locales/%s.json: %v", lang, err)
		}
		for _, k := range v2Keys {
			if strings.TrimSpace(m[k]) == "" {
				t.Errorf("locale %s missing or empty v2 key %q", lang, k)
			}
		}
	}
}
