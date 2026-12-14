package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

// ConfigService implements ConfigUseCase over a ConfigStore port.
type ConfigService struct {
	store port.ConfigStore
}

// NewConfigService constructs a ConfigService.
func NewConfigService(store port.ConfigStore) *ConfigService {
	return &ConfigService{store: store}
}

// Get returns the full effective configuration or the value at dotPath as JSON/string.
func (s *ConfigService) Get(cwd, dotPath string) (string, error) {
	if s.store == nil {
		return "", fmt.Errorf("config store unavailable")
	}
	prof, _, err := s.store.LoadEffective(cwd, "")
	if err != nil {
		return "", err
	}
	// Populate effective Theme and Layout defaults strictly on a display copy for serialization
	// so explicit-override markers and underlying sparse profiles are never polluted.
	display := config.CloneProfile(prof)
	display.Theme = display.EffectiveTheme()
	padL := display.EffectivePaddingLeft()
	padR := display.EffectivePaddingRight()
	padT := display.EffectivePaddingTop()
	rowGap := display.EffectiveRowGap()
	minGap := display.EffectiveMinGap()
	display.Layout.PaddingLeft = &padL
	display.Layout.PaddingRight = &padR
	display.Layout.PaddingTop = &padT
	display.Layout.RowGap = &rowGap
	display.Layout.AlignMode = display.EffectiveAlignMode()
	display.Layout.MinGap = &minGap
	display.Layout.Path = display.EffectivePathSpec()

	raw, err := json.MarshalIndent(display, "", "  ")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dotPath) == "" {
		return string(raw), nil
	}

	parts, err := config.ParseConfigPath(dotPath)
	if err != nil {
		return "", err
	}

	var tree any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return "", err
	}
	cur := tree
	for _, seg := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", fmt.Errorf("config key %q not found", dotPath)
		}
		next, exists := m[seg]
		if !exists {
			return "", fmt.Errorf("config key %q not found", dotPath)
		}
		cur = next
	}
	if str, ok := cur.(string); ok {
		return str, nil
	}
	if num, ok := cur.(json.Number); ok {
		return num.String(), nil
	}
	out, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// Set parses key=value assignments and delegates to ConfigStore.Set.
func (s *ConfigService) Set(cwd string, project bool, assignments []string) error {
	if s.store == nil {
		return fmt.Errorf("config store unavailable")
	}
	if len(assignments) == 0 {
		return fmt.Errorf("usage: agent-hud config set [--project] <key=value>")
	}
	kvs := make(map[string]string, len(assignments))
	for _, a := range assignments {
		k, v, ok := strings.Cut(a, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return fmt.Errorf("invalid assignment %q (expected key=value)", a)
		}
		kvs[strings.TrimSpace(k)] = v
	}
	return s.store.Set(project, cwd, kvs)
}

// Unset removes keys from the selected config scope.
func (s *ConfigService) Unset(cwd string, project bool, keys []string) error {
	if s.store == nil {
		return fmt.Errorf("config store unavailable")
	}
	if len(keys) == 0 {
		return fmt.Errorf("usage: agent-hud config unset [--project] <key>")
	}
	return s.store.Unset(project, cwd, keys)
}

// Undo restores the last pre-edit backup for the selected config scope.
func (s *ConfigService) Undo(cwd string, project bool) error {
	if s.store == nil {
		return fmt.Errorf("config store unavailable")
	}
	return s.store.Undo(project, cwd)
}

// Reset restores clean default config template after saving an undo backup.
func (s *ConfigService) Reset(cwd string, project bool) error {
	if s.store == nil {
		return fmt.Errorf("config store unavailable")
	}
	return s.store.Reset(project, cwd)
}

// Schema returns the embedded JSON Schema bytes.
func (s *ConfigService) Schema() []byte {
	if s.store == nil {
		return nil
	}
	return s.store.SchemaJSON()
}

// LoadEditable loads a single-scope sparse configuration document with its SHA-256 digest.
func (s *ConfigService) LoadEditable(cwd string, project bool) (port.EditableConfig, error) {
	if s.store == nil {
		return port.EditableConfig{}, fmt.Errorf("config store unavailable")
	}
	return s.store.LoadEditable(project, cwd)
}

// SaveDraft persists validated draft edits under SHA-256 optimistic locking.
func (s *ConfigService) SaveDraft(cwd string, project bool, base, draft config.Profile, expectedSHA256 string, force bool) (string, error) {
	if s.store == nil {
		return "", fmt.Errorf("config store unavailable")
	}
	return s.store.SaveDraft(project, cwd, base, draft, expectedSHA256, force)
}
