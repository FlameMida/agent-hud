package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

// ConfigService implements ConfigUseCase and ConfigLifecycleUseCase over a ConfigStore port.
type ConfigService struct {
	store      port.ConfigStore
	previewSvc port.PreviewUseCase
}

var _ port.ConfigLifecycleUseCase = (*ConfigService)(nil)

// NewConfigService constructs a ConfigService.
func NewConfigService(store port.ConfigStore) *ConfigService {
	return &ConfigService{store: store}
}

// SetPreviewUseCase injects the preview renderer used by PreviewDraft.
func (s *ConfigService) SetPreviewUseCase(p port.PreviewUseCase) {
	s.previewSvc = p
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
	display.Context.BudgetMode = display.ContextBudgetMode()
	costEnabled := display.CostEnabled()
	display.Cost.Enabled = &costEnabled
	agyLocalDb := display.AgyLocalDbEnabled()
	display.Behavior.AgyLocalDb = &agyLocalDb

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

// Inspect returns redacted sparse editable and merged effective config state.
func (s *ConfigService) Inspect(cwd string, project bool) (port.ConfigInspectReport, error) {
	if s.store == nil {
		return port.ConfigInspectReport{}, fmt.Errorf("config store unavailable")
	}
	scope := "global"
	if project {
		scope = "project"
	}
	hasUndo := false
	patchStore, hasPatch := s.store.(port.ConfigPatchStore)
	if hasPatch {
		hasUndo = patchStore.HasUndo(project, cwd)
	}

	ed, err := s.store.LoadEditable(project, cwd)
	if err != nil {
		errCode := "corrupt_config"
		low := strings.ToLower(err.Error())
		if project && strings.Contains(low, "cwd is required") {
			errCode = "invalid_args"
		} else if errors.Is(err, os.ErrPermission) {
			errCode = "runtime_error"
		}
		return port.ConfigInspectReport{
			OK:               false,
			Scope:            scope,
			Path:             redactPathStr(ed.Path),
			Exists:           ed.Exists,
			Valid:            false,
			ErrorCode:        errCode,
			Error:            layout.RedactText(err.Error()),
			RawSHA256:        ed.RawSHA256,
			HasUndo:          hasUndo,
			HostOverrideKeys: []string{},
			SecurityWarnings: []config.SecurityWarning{},
		}, err
	}
	if ed.Exists {
		if vErr := config.ValidateProfile(ed.Profile, project); vErr != nil {
			return port.ConfigInspectReport{
				OK:               false,
				Scope:            scope,
				Path:             redactPathStr(ed.Path),
				Exists:           ed.Exists,
				Valid:            false,
				ErrorCode:        "corrupt_config",
				Error:            layout.RedactText(vErr.Error()),
				RawSHA256:        ed.RawSHA256,
				HasUndo:          hasUndo,
				HostOverrideKeys: []string{},
				SecurityWarnings: []config.SecurityWarning{},
			}, vErr
		}
	}

	var editableRaw map[string]any
	if hasPatch && ed.Exists {
		if rawMap, rErr := patchStore.LoadRawSparse(project, cwd); rErr == nil {
			editableRaw = RedactRawMapForOutput(rawMap)
		}
	}

	effCWD := cwd
	if !project && strings.TrimSpace(cwd) == "" {
		effCWD = ""
	}
	eff, warnings, effErr := s.store.LoadEffective(effCWD, "")
	if effErr != nil && !errors.Is(effErr, port.ErrConfigRecoveredFromUndo) && !errors.Is(effErr, port.ErrWorkspaceConfigInvalid) {
		return port.ConfigInspectReport{
			OK:               false,
			Scope:            scope,
			Path:             redactPathStr(ed.Path),
			Exists:           ed.Exists,
			Valid:            false,
			ErrorCode:        "corrupt_config",
			Error:            layout.RedactText(effErr.Error()),
			RawSHA256:        ed.RawSHA256,
			HasUndo:          hasUndo,
			HostOverrideKeys: []string{},
			SecurityWarnings: redactSecurityWarnings(warnings),
		}, effErr
	}

	hostKeys := make([]string, 0, len(ed.Profile.HostOverrides))
	for k := range ed.Profile.HostOverrides {
		hostKeys = append(hostKeys, layout.RedactText(k))
	}
	sort.Strings(hostKeys)

	return port.ConfigInspectReport{
		OK:               true,
		Scope:            scope,
		Path:             redactPathStr(ed.Path),
		Exists:           ed.Exists,
		Valid:            true,
		RawSHA256:        ed.RawSHA256,
		HasUndo:          hasUndo,
		EditableRaw:      editableRaw,
		EditableProfile:  RedactProfileForOutput(ed.Profile),
		EffectiveProfile: RedactProfileForOutput(eff),
		HostOverrideKeys: hostKeys,
		SecurityWarnings: redactSecurityWarnings(warnings),
	}, nil
}

// Apply executes an atomic combined set+unset patch with redacted output.
func (s *ConfigService) Apply(req port.ConfigPatchRequest) (port.ConfigPatchResult, error) {
	if s.store == nil {
		return port.ConfigPatchResult{}, fmt.Errorf("config store unavailable")
	}
	patchStore, ok := s.store.(port.ConfigPatchStore)
	if !ok {
		return port.ConfigPatchResult{}, fmt.Errorf("config store does not support atomic patch")
	}
	res, err := patchStore.ApplyPatch(req)
	if err != nil {
		return port.ConfigPatchResult{}, err
	}
	res.Path = redactPathStr(res.Path)
	res.ChangedKeys = redactStringSliceText(res.ChangedKeys)
	res.RemovedKeys = redactStringSliceText(res.RemovedKeys)
	if res.EffectiveProfile != nil {
		rp := RedactProfileForOutput(*res.EffectiveProfile)
		res.EffectiveProfile = &rp
	}
	res.SecurityWarnings = redactSecurityWarnings(res.SecurityWarnings)
	return res, nil
}

// Themes returns the built-in theme presets and valid option catalogs.
func (s *ConfigService) Themes() port.ThemeCatalogReport {
	names := config.ThemeNames()
	items := make([]port.ThemeCatalogItem, 0, len(names))
	for _, name := range names {
		if t, ok := config.ThemePreset(name); ok {
			items = append(items, port.ThemeCatalogItem{
				Name:      t.Name,
				Separator: t.Separator,
				Capsule:   t.Capsule,
				Colors:    t.Colors,
			})
		}
	}
	return port.ThemeCatalogReport{
		OK:           true,
		Themes:       items,
		Presets:      []string{"full", "compact", "minimal", "zen"},
		PathStyles:   []string{"basename", "tail", "fish", "full"},
		Locales:      []string{"auto", "en", "zh-CN", "zh-TW", "ja", "ko"},
		ValueFormats: []string{"percent", "fraction", "both", "none"},
		BarStyles:    []string{"none", "bar", "blocks", "squares"},
		Icons:        []string{"nerd", "unicode", "ascii"},
		AlignModes:   []string{"between", "flow"},
	}
}

// PreviewDraft renders a zero-write draft preview with whitespace-preserving SGR-aware redaction.
func (s *ConfigService) PreviewDraft(ctx context.Context, req port.ConfigPreviewRequest) (port.ConfigPreviewReport, error) {
	if s.previewSvc == nil {
		return port.ConfigPreviewReport{}, fmt.Errorf("preview service unavailable")
	}
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	if hostID == "" {
		hostID = "claude"
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "ansi"
	}
	if format != "ansi" && format != "uitree" {
		return port.ConfigPreviewReport{}, fmt.Errorf("invalid format %q (expected ansi or uitree)", req.Format)
	}
	width := req.Width
	if width == 0 {
		width = 120
	}
	if width < 0 {
		return port.ConfigPreviewReport{}, fmt.Errorf("invalid width %d (must be >= 0)", req.Width)
	}

	setMap := make(map[string]string, len(req.Set)+1)
	for k, v := range req.Set {
		setMap[k] = v
	}
	if strings.TrimSpace(req.PathStyle) != "" {
		if _, exists := setMap["layout.path.style"]; !exists {
			setMap["layout.path.style"] = strings.TrimSpace(req.PathStyle)
		}
	}

	var draftPtr *config.Profile
	if s.store != nil {
		if ps, ok := s.store.(port.ConfigPatchStore); ok && (len(setMap) > 0 || len(req.Unset) > 0 || req.Project) {
			patchRes, err := ps.ApplyPatch(port.ConfigPatchRequest{
				Project: req.Project,
				CWD:     req.CWD,
				Set:     setMap,
				Unset:   req.Unset,
				DryRun:  true,
			})
			if err != nil {
				return port.ConfigPreviewReport{}, err
			}
			if patchRes.EffectiveProfile != nil {
				redacted := RedactProfileForOutput(*patchRes.EffectiveProfile)
				draftPtr = &redacted
			}
		} else {
			if loaded, _, err := s.store.LoadEffective(req.CWD, ""); err == nil ||
				errors.Is(err, port.ErrConfigRecoveredFromUndo) ||
				errors.Is(err, port.ErrWorkspaceConfigInvalid) {
				redacted := RedactProfileForOutput(loaded)
				draftPtr = &redacted
			}
		}
	}

	pReq := port.PreviewRequest{
		HostID:        hostID,
		Width:         width,
		Preset:        req.Preset,
		Theme:         req.Theme,
		Locale:        req.Locale,
		HUDLocale:     req.HUDLocale,
		Icons:         req.Icons,
		Format:        format,
		CWD:           req.CWD,
		Env:           req.Env,
		DraftProfile:  draftPtr,
		StateOverride: req.StateOverride,
	}

	rawOut, err := s.previewSvc.Preview(ctx, pReq)
	if err != nil {
		return port.ConfigPreviewReport{}, err
	}

	if format == "uitree" {
		trimmed := strings.TrimSpace(string(rawOut))
		if trimmed == "" || trimmed == "null" {
			return port.ConfigPreviewReport{
				OK:         true,
				Host:       hostID,
				Width:      width,
				Format:     format,
				Output:     "null",
				Lines:      []string{"null"},
				PlainLines: []string{},
			}, nil
		}
		redactedJSON, rErr := redactJSONStringsPreserveWhitespace([]byte(trimmed))
		if rErr != nil {
			redactedJSON = layout.MaskSecretsPreserveWhitespace(trimmed)
		}
		ansiReq := pReq
		ansiReq.Format = "ansi"
		plainLines := []string{}
		if ansiRaw, aErr := s.previewSvc.Preview(ctx, ansiReq); aErr == nil && len(ansiRaw) > 0 {
			for _, ln := range strings.Split(strings.TrimSuffix(string(ansiRaw), "\n"), "\n") {
				masked := layout.MaskSecretsPreserveWhitespace(ln)
				plainLines = append(plainLines, layout.SanitizeText(masked))
			}
		}
		return port.ConfigPreviewReport{
			OK:         true,
			Host:       hostID,
			Width:      width,
			Format:     format,
			Output:     redactedJSON,
			Lines:      []string{redactedJSON},
			PlainLines: plainLines,
		}, nil
	}

	rawStr := strings.TrimSuffix(string(rawOut), "\n")
	lines := []string{}
	plainLines := []string{}
	if len(rawOut) > 0 {
		for _, ln := range strings.Split(rawStr, "\n") {
			masked := layout.MaskSecretsPreserveWhitespace(ln)
			lines = append(lines, masked)
			plainLines = append(plainLines, layout.SanitizeText(masked))
		}
	}
	return port.ConfigPreviewReport{
		OK:         true,
		Host:       hostID,
		Width:      width,
		Format:     format,
		Output:     strings.Join(lines, "\n"),
		Lines:      lines,
		PlainLines: plainLines,
	}, nil
}

func redactJSONStringsPreserveWhitespace(raw []byte) (string, error) {
	var tree any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return "", err
	}
	redacted := walkRedactJSONPreserveWhitespace(tree)
	out, err := json.Marshal(redacted)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func walkRedactJSONPreserveWhitespace(v any) any {
	switch val := v.(type) {
	case string:
		return layout.MaskSecretsPreserveWhitespace(val)
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, child := range val {
			out[k] = walkRedactJSONPreserveWhitespace(child)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, child := range val {
			out[i] = walkRedactJSONPreserveWhitespace(child)
		}
		return out
	default:
		return v
	}
}
