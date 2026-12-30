package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const maxPatchStdinBytes = 256 * 1024 // exact 256 KiB = 262144 bytes

func (r *Runner) configLifecycle() (port.ConfigLifecycleUseCase, bool) {
	if r.deps.Config == nil {
		return nil, false
	}
	lc, ok := r.deps.Config.(port.ConfigLifecycleUseCase)
	return lc, ok
}

func (r *Runner) execConfigInspect(project bool, cwd string, asJSON, verbose bool, locale string, tr port.Translator, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config == nil {
		if asJSON {
			writeJSONError(stdout, "unavailable", "config service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config service unavailable")
		}
		return 1
	}
	lc, ok := r.configLifecycle()
	if !ok {
		if asJSON {
			writeJSONError(stdout, "unavailable", "config lifecycle service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config lifecycle service unavailable")
		}
		return 1
	}

	rep, err := lc.Inspect(cwd, project)
	if err != nil {
		if asJSON {
			if rep.ErrorCode != "" {
				enc, _ := json.MarshalIndent(rep, "", "  ")
				if stdout != nil {
					_, _ = fmt.Fprintln(stdout, string(enc))
				}
			} else {
				writeJSONError(stdout, "corrupt_config", err.Error())
			}
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
		}
		if rep.ErrorCode == "runtime_error" {
			return 1
		}
		return 2
	}

	if asJSON {
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return 0
	}
	if tr == nil {
		tr = r.deps.Translator
	}
	if locale == "" {
		locale = resolveCLILocale(env, r.deps.ConfigStore, tr)
	}
	pres := newCLIPresenter(stdout, stderr, env, tr, locale, verbose)
	pres.RenderConfigInspect(rep)
	return 0
}

type configApplyParams struct {
	Project      bool
	CWD          string
	SetFlags     []string
	UnsetFlags   []string
	PatchJSON    string
	PatchJSONSet bool
	PatchStdin   bool
	ExpectedSHA  string
	CheckSHA     bool
	DryRun       bool
	AsJSON       bool
	Verbose      bool
	Locale       string
	Tr           port.Translator
	Env          map[string]string
}

func (r *Runner) execConfigApply(p configApplyParams, stdin io.Reader, stdout, stderr io.Writer) int {
	if r.deps.Config == nil {
		if p.AsJSON {
			writeJSONError(stdout, "unavailable", "config service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config service unavailable")
		}
		return 1
	}

	hasInlineFlags := len(p.SetFlags) > 0 || len(p.UnsetFlags) > 0
	modes := 0
	if hasInlineFlags {
		modes++
	}
	if p.PatchJSONSet {
		modes++
	}
	if p.PatchStdin {
		modes++
	}
	if modes == 0 {
		msg := "must provide --set/--unset, --patch-json, or --patch-stdin"
		if p.AsJSON {
			writeJSONError(stdout, "invalid_args", msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return 2
	}
	if modes > 1 {
		msg := "--patch-json, --patch-stdin, and --set/--unset are mutually exclusive"
		if p.AsJSON {
			writeJSONError(stdout, "invalid_args", msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return 2
	}

	var setMap map[string]string
	var unsetList []string

	if hasInlineFlags {
		setMap = make(map[string]string, len(p.SetFlags))
		for _, a := range p.SetFlags {
			k, v, ok := strings.Cut(a, "=")
			k = strings.TrimSpace(k)
			if !ok || k == "" {
				msg := fmt.Sprintf("invalid --set assignment %q (expected key=value)", a)
				if p.AsJSON {
					writeJSONError(stdout, "invalid_args", msg)
				} else if stderr != nil {
					_, _ = fmt.Fprintln(stderr, msg)
				}
				return 2
			}
			if _, dup := setMap[k]; dup {
				msg := fmt.Sprintf("duplicate --set key %q", k)
				if p.AsJSON {
					writeJSONError(stdout, "validation_error", msg)
				} else if stderr != nil {
					_, _ = fmt.Fprintln(stderr, msg)
				}
				return 2
			}
			setMap[k] = v
		}
		unsetList = make([]string, 0, len(p.UnsetFlags))
		for _, k := range p.UnsetFlags {
			k = strings.TrimSpace(k)
			if k == "" {
				msg := "--unset key cannot be empty"
				if p.AsJSON {
					writeJSONError(stdout, "invalid_args", msg)
				} else if stderr != nil {
					_, _ = fmt.Fprintln(stderr, msg)
				}
				return 2
			}
			unsetList = append(unsetList, k)
		}
	} else {
		var rawPatch []byte
		if p.PatchStdin {
			if stdin == nil {
				msg := "stdin is empty for --patch-stdin"
				if p.AsJSON {
					writeJSONError(stdout, "invalid_args", msg)
				} else if stderr != nil {
					_, _ = fmt.Fprintln(stderr, msg)
				}
				return 2
			}
			b, rErr := io.ReadAll(io.LimitReader(stdin, maxPatchStdinBytes+1))
			if rErr != nil {
				if p.AsJSON {
					writeJSONError(stdout, "invalid_args", rErr.Error())
				} else if stderr != nil {
					_, _ = fmt.Fprintln(stderr, layout.RedactText(rErr.Error()))
				}
				return 2
			}
			if len(b) > maxPatchStdinBytes {
				msg := fmt.Sprintf("--patch-stdin exceeds maximum allowed size of %d bytes", maxPatchStdinBytes)
				if p.AsJSON {
					writeJSONError(stdout, "validation_error", msg)
				} else if stderr != nil {
					_, _ = fmt.Fprintln(stderr, msg)
				}
				return 2
			}
			rawPatch = b
		} else {
			if len(p.PatchJSON) > maxPatchStdinBytes {
				msg := fmt.Sprintf("--patch-json exceeds maximum allowed size of %d bytes", maxPatchStdinBytes)
				if p.AsJSON {
					writeJSONError(stdout, "validation_error", msg)
				} else if stderr != nil {
					_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
				}
				return 2
			}
			rawPatch = []byte(p.PatchJSON)
		}

		var pErr error
		setMap, unsetList, pErr = parseNativeJSONPatch(rawPatch, p.Project)
		if pErr != nil {
			if p.AsJSON {
				writeJSONError(stdout, "validation_error", pErr.Error())
			} else if stderr != nil {
				_, _ = fmt.Fprintln(stderr, layout.RedactText(pErr.Error()))
			}
			return 2
		}
	}

	lc, ok := r.configLifecycle()
	if !ok {
		if p.AsJSON {
			writeJSONError(stdout, "unavailable", "config lifecycle service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config lifecycle service unavailable")
		}
		return 1
	}

	res, err := lc.Apply(port.ConfigPatchRequest{
		Project:        p.Project,
		CWD:            p.CWD,
		Set:            setMap,
		Unset:          unsetList,
		CheckSHA256:    p.CheckSHA,
		ExpectedSHA256: p.ExpectedSHA,
		DryRun:         p.DryRun,
	})
	if err != nil {
		code, errCode := classifyConfigError(err)
		if p.AsJSON {
			writeJSONError(stdout, errCode, err.Error())
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
		}
		return code
	}

	if p.AsJSON {
		enc, _ := json.MarshalIndent(res, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return 0
	}
	tr := p.Tr
	if tr == nil {
		tr = r.deps.Translator
	}
	loc := p.Locale
	if loc == "" {
		loc = resolveCLILocale(p.Env, r.deps.ConfigStore, tr)
	}
	pres := newCLIPresenter(stdout, stderr, p.Env, tr, loc, p.Verbose)
	pres.RenderConfigApply(res)
	return 0
}

func classifyConfigError(err error) (exitCode int, errCode string) {
	switch {
	case errors.Is(err, port.ErrConfigConflict):
		return 1, "config_conflict"
	case errors.Is(err, port.ErrUninstallInProgress):
		return 1, "uninstall_in_progress"
	case errors.Is(err, port.ErrNoUndoBackup):
		return 2, "no_undo_backup"
	default:
		if errors.Is(err, os.ErrPermission) {
			return 1, "runtime_error"
		}
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "parse ") {
			return 2, "corrupt_config"
		}
		if strings.Contains(low, "cwd is required") {
			return 2, "invalid_args"
		}
		if strings.Contains(low, "acquire ") || strings.Contains(low, "write undo backup") ||
			strings.Contains(low, "permission denied") || strings.Contains(low, "i/o error") ||
			strings.Contains(low, "read-only file system") {
			return 1, "runtime_error"
		}
		return 2, "validation_error"
	}
}

func (r *Runner) execConfigThemes(asJSON, verbose bool, locale string, tr port.Translator, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config == nil {
		if asJSON {
			writeJSONError(stdout, "unavailable", "config service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config service unavailable")
		}
		return 1
	}
	lc, ok := r.configLifecycle()
	if !ok {
		if asJSON {
			writeJSONError(stdout, "unavailable", "config lifecycle service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config lifecycle service unavailable")
		}
		return 1
	}

	rep := lc.Themes()
	if asJSON {
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return 0
	}
	if tr == nil {
		tr = r.deps.Translator
	}
	if locale == "" {
		locale = resolveCLILocale(env, r.deps.ConfigStore, tr)
	}
	pres := newCLIPresenter(stdout, stderr, env, tr, locale, verbose)
	pres.RenderConfigThemes(rep)
	return 0
}

type configPreviewParams struct {
	Host       string
	Width      int
	Format     string
	Preset     string
	Theme      string
	PathStyle  string
	Locale     string
	HUDLocale  string
	Icons      string
	SetFlags   []string
	UnsetFlags []string
	Project    bool
	CWD        string
	AsJSON     bool
}

func (r *Runner) execConfigPreview(ctx context.Context, p configPreviewParams, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config == nil {
		if p.AsJSON {
			writeJSONError(stdout, "unavailable", "config service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config service unavailable")
		}
		return 1
	}
	setMap := make(map[string]string, len(p.SetFlags))
	for _, a := range p.SetFlags {
		k, v, ok := strings.Cut(a, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			msg := fmt.Sprintf("invalid --set assignment %q (expected key=value)", a)
			if p.AsJSON {
				writeJSONError(stdout, "invalid_args", msg)
			} else if stderr != nil {
				_, _ = fmt.Fprintln(stderr, msg)
			}
			return 2
		}
		setMap[k] = v
	}

	lc, ok := r.configLifecycle()
	if !ok {
		if p.AsJSON {
			writeJSONError(stdout, "unavailable", "config lifecycle service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config lifecycle service unavailable")
		}
		return 1
	}

	rep, err := lc.PreviewDraft(ctx, port.ConfigPreviewRequest{
		HostID:    p.Host,
		Width:     p.Width,
		Format:    p.Format,
		Preset:    p.Preset,
		Theme:     p.Theme,
		PathStyle: p.PathStyle,
		Locale:    p.Locale,
		HUDLocale: p.HUDLocale,
		Icons:     p.Icons,
		Set:       setMap,
		Unset:     p.UnsetFlags,
		Project:   p.Project,
		CWD:       p.CWD,
		Env:       env,
	})
	if err != nil {
		code, errCode := classifyConfigError(err)
		if p.AsJSON {
			writeJSONError(stdout, errCode, err.Error())
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
		}
		return code
	}

	if p.AsJSON {
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return 0
	}
	if stdout != nil && rep.Output != "" {
		_, _ = fmt.Fprintln(stdout, rep.Output)
	}
	return 0
}

func (r *Runner) execConfigUndoReset(action string, project bool, cwd string, asJSON, verbose bool, locale string, tr port.Translator, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config == nil {
		if asJSON {
			writeJSONError(stdout, "unavailable", "config service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config service unavailable")
		}
		return 1
	}
	var err error
	if action == "undo" {
		err = r.deps.Config.Undo(cwd, project)
	} else {
		err = r.deps.Config.Reset(cwd, project)
	}
	if err != nil {
		code, errCode := classifyConfigError(err)
		if asJSON {
			writeJSONError(stdout, errCode, err.Error())
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
		}
		return code
	}

	if !asJSON {
		if tr == nil {
			tr = r.deps.Translator
		}
		if locale == "" {
			locale = resolveCLILocale(env, r.deps.ConfigStore, tr)
		}
		cfgPath := ""
		if ed, loadErr := r.deps.Config.LoadEditable(cwd, project); loadErr == nil {
			cfgPath = ed.Path
		}
		pres := newCLIPresenter(stdout, stderr, env, tr, locale, verbose)
		if action == "undo" {
			pres.RenderConfigUndo(project, cfgPath)
		} else {
			pres.RenderConfigReset(project, cfgPath)
		}
		return 0
	}

	scope := "global"
	if project {
		scope = "project"
	}
	ed, loadErr := r.deps.Config.LoadEditable(cwd, project)
	if loadErr != nil {
		writeJSONError(stdout, "runtime_error", loadErr.Error())
		return 1
	}
	undoAvail := false
	if ps, ok := r.deps.ConfigStore.(port.ConfigPatchStore); ok {
		undoAvail = ps.HasUndo(project, cwd)
	}
	redactedPath, _ := layout.RedactPathSensitive(ed.Path)
	rep := port.ConfigMutationReport{
		OK:            true,
		Action:        action,
		Scope:         scope,
		Path:          redactedPath,
		NewSHA256:     ed.RawSHA256,
		UndoAvailable: undoAvail,
	}
	enc, _ := json.MarshalIndent(rep, "", "  ")
	if stdout != nil {
		_, _ = fmt.Fprintln(stdout, string(enc))
	}
	return 0
}

// parseNativeJSONPatch validates a raw JSON patch document using hujson AST to reject duplicate keys,
// unknown top-level keys, recursive null values, JSON object values, path aliases, and parent-child overlaps,
// coercing native JSON types into validated string values for ConfigPatchRequest.
func parseNativeJSONPatch(raw []byte, targetProject bool) (map[string]string, []string, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil, fmt.Errorf("patch JSON cannot be empty")
	}
	doc, err := hujson.Parse(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid patch JSON: %w", err)
	}
	if err := rejectDuplicateKeysAndNulls(&doc, ""); err != nil {
		return nil, nil, err
	}
	rootObj, ok := doc.Value.(*hujson.Object)
	if !ok {
		return nil, nil, fmt.Errorf("patch JSON root must be an object")
	}

	setMap := make(map[string]string)
	var unsetList []string
	var allParsed [][]string
	var allRaw []string

	for i := range rootObj.Members {
		nameLit, ok := rootObj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			return nil, nil, fmt.Errorf("invalid object key in patch root")
		}
		topKey := nameLit.String()
		val := &rootObj.Members[i].Value
		switch topKey {
		case "set":
			setObj, ok := val.Value.(*hujson.Object)
			if !ok {
				return nil, nil, fmt.Errorf("patch.set must be a JSON object")
			}
			for j := range setObj.Members {
				kLit, ok := setObj.Members[j].Name.Value.(hujson.Literal)
				if !ok {
					return nil, nil, fmt.Errorf("invalid key in patch.set")
				}
				k := kLit.String()
				parts, pErr := config.ParseConfigPath(k)
				if pErr != nil {
					return nil, nil, pErr
				}
				coerced, cErr := coercePatchASTValue(parts, &setObj.Members[j].Value, targetProject)
				if cErr != nil {
					return nil, nil, cErr
				}
				setMap[k] = coerced
				allParsed = append(allParsed, parts)
				allRaw = append(allRaw, k)
			}
		case "unset":
			arr, ok := val.Value.(*hujson.Array)
			if !ok {
				return nil, nil, fmt.Errorf("patch.unset must be a JSON array of strings")
			}
			for j := range arr.Elements {
				eLit, ok := arr.Elements[j].Value.(hujson.Literal)
				if !ok || len(eLit) == 0 || eLit[0] != '"' {
					return nil, nil, fmt.Errorf("patch.unset[%d] must be a JSON string", j)
				}
				k := eLit.String()
				parts, pErr := config.ParseConfigPath(k)
				if pErr != nil {
					return nil, nil, pErr
				}
				unsetList = append(unsetList, k)
				allParsed = append(allParsed, parts)
				allRaw = append(allRaw, k)
			}
		default:
			return nil, nil, fmt.Errorf("unknown top-level patch key %q (only \"set\" and \"unset\" are allowed)", topKey)
		}
	}

	if len(setMap) == 0 && len(unsetList) == 0 {
		return nil, nil, fmt.Errorf("patch must specify at least one key in \"set\" or \"unset\"")
	}
	for i := 0; i < len(allParsed); i++ {
		for j := i + 1; j < len(allParsed); j++ {
			if slicesEqual(allParsed[i], allParsed[j]) {
				return nil, nil, fmt.Errorf("duplicate or aliased patch path %q and %q", allRaw[i], allRaw[j])
			}
			if sliceIsStrictPrefix(allParsed[i], allParsed[j]) || sliceIsStrictPrefix(allParsed[j], allParsed[i]) {
				return nil, nil, fmt.Errorf("overlapping parent/child patch paths %q and %q", allRaw[i], allRaw[j])
			}
		}
	}

	return setMap, unsetList, nil
}

func rejectDuplicateKeysAndNulls(v *hujson.Value, path string) error {
	switch node := v.Value.(type) {
	case *hujson.Object:
		seen := make(map[string]struct{}, len(node.Members))
		for i := range node.Members {
			kLit, ok := node.Members[i].Name.Value.(hujson.Literal)
			if !ok {
				continue
			}
			k := kLit.String()
			if _, dup := seen[k]; dup {
				return fmt.Errorf("duplicate JSON key %q at %s", k, path)
			}
			seen[k] = struct{}{}
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			if err := rejectDuplicateKeysAndNulls(&node.Members[i].Value, childPath); err != nil {
				return err
			}
		}
	case *hujson.Array:
		for i := range node.Elements {
			if err := rejectDuplicateKeysAndNulls(&node.Elements[i], fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case hujson.Literal:
		if string(node) == "null" {
			return fmt.Errorf("null value is not allowed at %s", path)
		}
	}
	return nil
}

type targetFieldKind int

const (
	kindUnknown targetFieldKind = iota
	kindString
	kindBool
	kindInt
	kindFloat
	kindArray
)

func classifyConfigFieldKind(parts []string) targetFieldKind {
	if len(parts) == 0 {
		return kindUnknown
	}
	if parts[0] == "hostOverrides" && len(parts) >= 3 {
		if parts[2] == "hostOverrides" || parts[2] == "update" {
			return kindUnknown
		}
		return classifyConfigFieldKind(parts[2:])
	}
	switch parts[0] {
	case "$schema", "preset", "locale", "hudLocale":
		if len(parts) == 1 {
			return kindString
		}
	case "layout":
		if len(parts) == 2 {
			switch parts[1] {
			case "horizontalPadding", "paddingLeft", "paddingRight", "paddingTop", "rowGap", "minGap":
				return kindInt
			case "alignMode":
				return kindString
			case "rows":
				return kindArray
			}
		}
		if len(parts) == 3 && parts[1] == "path" {
			switch parts[2] {
			case "style":
				return kindString
			case "depth", "maxLength":
				return kindInt
			}
		}
		if len(parts) == 3 && parts[1] == "narrow" {
			switch parts[2] {
			case "breakpoint":
				return kindInt
			case "rows", "hideSegments":
				return kindArray
			}
		}
	case "metrics":
		var field string
		if len(parts) == 3 && parts[1] == "default" {
			field = parts[2]
		} else if len(parts) == 4 && parts[1] == "modules" && parts[2] != "" {
			field = parts[3]
		}
		switch field {
		case "valueFormat", "barStyle", "barFilled", "barEmpty":
			return kindString
		case "barWidth", "narrowBarWidth":
			return kindInt
		}
	case "theme":
		if len(parts) == 2 && (parts[1] == "name" || parts[1] == "icons" || parts[1] == "separator") {
			return kindString
		}
		if len(parts) == 3 && parts[1] == "colors" {
			return kindString
		}
	case "thresholds":
		if len(parts) == 3 && (parts[1] == "context" || parts[1] == "quota" || parts[1] == "memory") &&
			(parts[2] == "warn" || parts[2] == "critical") {
			return kindFloat
		}
	case "context":
		if len(parts) == 2 && parts[1] == "budgetMode" {
			return kindString
		}
	case "cost":
		if len(parts) == 2 {
			switch parts[1] {
			case "currency", "source":
				return kindString
			case "fxRateCNY":
				return kindFloat
			case "enabled", "showDaily", "showWeekly":
				return kindBool
			}
		}
	case "behavior":
		if len(parts) == 2 {
			switch parts[1] {
			case "activityRetentionSec":
				return kindInt
			case "offline", "agyLocalDb":
				return kindBool
			}
		}
	case "pricing":
		if len(parts) == 2 {
			switch parts[1] {
			case "autoRefresh":
				return kindBool
			case "refreshHours":
				return kindInt
			}
		}
		if len(parts) == 4 && parts[1] == "overrides" && strings.TrimSpace(parts[2]) != "" {
			switch parts[3] {
			case "input", "output", "cacheRead", "cacheWrite5m", "cacheWrite1h":
				return kindFloat
			case "contextWindow":
				return kindInt
			}
		}
		if len(parts) == 3 && parts[1] == "channelMultipliers" && strings.TrimSpace(parts[2]) != "" {
			return kindFloat
		}
	case "quota":
		if len(parts) == 2 {
			switch parts[1] {
			case "agyAutoSync":
				return kindBool
			case "agySyncCooldownSec":
				return kindInt
			}
		}
	case "update":
		if len(parts) == 2 {
			switch parts[1] {
			case "mode":
				return kindString
			case "checkIntervalHours":
				return kindInt
			}
		}
	case "customSegments":
		if len(parts) == 3 && parts[1] != "" {
			switch parts[2] {
			case "command", "label":
				return kindString
			case "timeoutMs", "cacheTTLMs":
				return kindInt
			}
		}
	}
	return kindUnknown
}

func coercePatchASTValue(parts []string, val *hujson.Value, targetProject bool) (string, error) {
	fieldPath := strings.Join(parts, ".")
	if targetProject {
		for _, p := range parts {
			if p == "customSegments" {
				return "", fmt.Errorf("security policy: cannot set %q in workspace project config (--project)", fieldPath)
			}
		}
	}

	switch node := val.Value.(type) {
	case *hujson.Object:
		return "", fmt.Errorf("patch value for %q cannot be a JSON object", fieldPath)
	case *hujson.Array:
		kind := classifyConfigFieldKind(parts)
		if kind != kindArray {
			return "", fmt.Errorf("patch value for %q cannot be a JSON array", fieldPath)
		}
		std := val.Clone()
		std.Standardize()
		packed := std.Pack()
		var compact any
		if err := json.Unmarshal(packed, &compact); err != nil {
			return "", fmt.Errorf("invalid array value for %q: %w", fieldPath, err)
		}
		out, err := json.Marshal(compact)
		if err != nil {
			return "", err
		}
		return string(out), nil
	case hujson.Literal:
		raw := string(node)
		if raw == "null" {
			return "", fmt.Errorf("null value is not allowed for %q", fieldPath)
		}
		if len(raw) > 0 && raw[0] == '"' {
			if len(parts) == 2 && parts[0] == "update" && parts[1] == "checkIntervalHours" {
				return "", fmt.Errorf("patch value for %q must be a JSON integer, not a JSON string", fieldPath)
			}
			return node.String(), nil
		}
		if raw == "true" || raw == "false" {
			kind := classifyConfigFieldKind(parts)
			if kind != kindBool {
				return "", fmt.Errorf("patch value for %q cannot be a JSON boolean", fieldPath)
			}
			return raw, nil
		}
		// Numeric JSON literal
		kind := classifyConfigFieldKind(parts)
		switch kind {
		case kindInt:
			return coerceExactJSONInt(raw, fieldPath)
		case kindFloat:
			f, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return "", fmt.Errorf("patch value %q for %q must be a finite JSON number", raw, fieldPath)
			}
			return raw, nil
		default:
			return "", fmt.Errorf("patch value %q for %q cannot be a JSON number", raw, fieldPath)
		}
	default:
		return "", fmt.Errorf("unsupported patch value for %q", fieldPath)
	}
}

func coerceExactJSONInt(raw, field string) (string, error) {
	if idx := strings.IndexAny(raw, "eE"); idx >= 0 {
		mantissa := raw[:idx]
		exp, err := strconv.ParseInt(raw[idx+1:], 10, 64)
		if err != nil {
			return "", fmt.Errorf("%s has invalid numeric exponent", field)
		}
		if exp > 30 || exp < -30 {
			allZero := true
			for _, ch := range mantissa {
				if ch >= '1' && ch <= '9' {
					allZero = false
					break
				}
			}
			if allZero {
				return "0", nil
			}
			return "", fmt.Errorf("%s must be an exact in-range integer", field)
		}
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok {
		return "", fmt.Errorf("%s must be a valid JSON integer", field)
	}
	if !r.IsInt() {
		return "", fmt.Errorf("%s must be an exact integer (got %s)", field, raw)
	}
	num := r.Num()
	if !num.IsInt64() {
		return "", fmt.Errorf("%s integer out of range", field)
	}
	return strconv.FormatInt(num.Int64(), 10), nil
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sliceIsStrictPrefix(prefix, full []string) bool {
	if len(prefix) >= len(full) {
		return false
	}
	for i := range prefix {
		if prefix[i] != full[i] {
			return false
		}
	}
	return true
}
