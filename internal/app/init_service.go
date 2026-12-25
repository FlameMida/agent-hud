package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

const initDefaultSchemaURL = "https://github.com/FlameMida/agent-hud/schemas/config.schema.json"

var canonicalInitHosts = []string{"claude", "agy", "pi", "codex"}

// InitService implements read-only headless initialization detection and transaction-leased apply.
type InitService struct {
	version       string
	binInstaller  port.BinaryInstaller
	pathMgr       port.PathConfigurator
	cfgStore      port.ConfigStore
	cfgLifecycle  port.ConfigLifecycleUseCase
	settingsStore port.HostSettingsStore
	doctorSvc     port.DoctorUseCase
}

// SetPathConfigurator injects the shared PathConfigurator for automatic managed PATH integration.
func (s *InitService) SetPathConfigurator(pm port.PathConfigurator) {
	if s != nil {
		s.pathMgr = pm
	}
}

var _ port.InitUseCase = (*InitService)(nil)

// NewInitService constructs an InitService implementing port.InitUseCase.
func NewInitService(
	version string,
	binInstaller port.BinaryInstaller,
	cfgStore port.ConfigStore,
	cfgLifecycle port.ConfigLifecycleUseCase,
	settingsStore port.HostSettingsStore,
	doctorSvc port.DoctorUseCase,
) *InitService {
	return &InitService{
		version:       version,
		binInstaller:  binInstaller,
		cfgStore:      cfgStore,
		cfgLifecycle:  cfgLifecycle,
		settingsStore: settingsStore,
		doctorSvc:     doctorSvc,
	}
}

func isValidInitHost(h string) bool {
	switch h {
	case "claude", "agy", "pi", "codex":
		return true
	default:
		return false
	}
}

// Detect inspects binary, global config, and host wiring state strictly read-only with zero locks.
func (s *InitService) Detect(_ context.Context, req port.InitDetectRequest) (port.InitDetectReport, error) {
	filter := strings.ToLower(strings.TrimSpace(req.HostFilter))
	if filter == "" {
		filter = "all"
	}
	var hostsToCheck []string
	if filter == "all" {
		hostsToCheck = canonicalInitHosts
	} else if isValidInitHost(filter) {
		hostsToCheck = []string{filter}
	} else {
		return port.InitDetectReport{}, fmt.Errorf("invalid host filter %q (expected all, claude, agy, pi, or codex)", req.HostFilter)
	}

	var binStatus port.BinaryStatus
	if s.binInstaller != nil {
		binStatus = s.binInstaller.InspectBinary(s.version, req.Env)
	}

	cfgStatus := port.InitConfigStatus{
		GlobalValid: true,
	}
	if s.cfgStore != nil {
		ed, err := s.cfgStore.LoadEditable(false, req.CWD)
		cfgStatus.GlobalPath = ed.Path
		cfgStatus.GlobalExists = ed.Exists
		cfgStatus.RawSHA256 = ed.RawSHA256
		if err != nil {
			cfgStatus.GlobalValid = false
			cfgStatus.GlobalError = err.Error()
		} else if ed.Exists {
			if vErr := config.ValidateProfile(ed.Profile, false); vErr != nil {
				cfgStatus.GlobalValid = false
				cfgStatus.GlobalError = vErr.Error()
			}
		}
		if cfgStatus.GlobalValid {
			if eff, _, effErr := s.cfgStore.LoadEffective("", ""); effErr == nil || errors.Is(effErr, port.ErrWorkspaceConfigInvalid) {
				cfgStatus.EffectiveLocale = eff.Locale
				cfgStatus.EffectivePreset = eff.Preset
				cfgStatus.EffectiveTheme = eff.Theme.Name
			}
		}
	}

	hostChecks := make([]port.InitHostCheck, 0, len(hostsToCheck))
	for _, h := range hostsToCheck {
		if s.settingsStore == nil {
			hostChecks = append(hostChecks, port.InitHostCheck{
				HostCheck: port.HostCheck{Host: h, StatusMessage: "host settings store not configured"},
			})
			continue
		}
		st, err := s.settingsStore.Inspect(h)
		if err != nil {
			hostChecks = append(hostChecks, port.InitHostCheck{
				HostCheck: port.HostCheck{Host: h, StatusMessage: err.Error()},
			})
			continue
		}
		msg := strings.TrimSpace(st.StatusMessage)
		if msg == "" {
			if st.Wired {
				msg = "wired"
			} else if st.ForeignOwner {
				msg = "foreign statusLine configured"
			} else {
				msg = "not wired"
			}
		}
		hostChecks = append(hostChecks, port.InitHostCheck{
			HostCheck: port.HostCheck{
				Host:             st.Host,
				Detected:         st.Detected,
				Wired:            st.Wired,
				SettingsPath:     st.SettingsPath,
				Command:          st.Command,
				ForeignOwner:     st.ForeignOwner,
				Ownership:        st.Ownership,
				HooksWired:       st.HooksWired,
				HooksPath:        st.HooksPath,
				SkillPath:        st.SkillPath,
				SkillStatus:      st.SkillStatus,
				SkillError:       st.SkillError,
				WireStatePresent: st.WireStatePresent,
				WireStateDrift:   st.WireStateDrift,
				StatusMessage:    msg,
			},
			RecommendedSelect: st.Detected && !st.Wired && !st.ForeignOwner,
			BackupExists:      st.BackupExists,
		})
	}

	var themeNames []string
	var presets, locales, pathStyles []string
	if s.cfgLifecycle != nil {
		cat := s.cfgLifecycle.Themes()
		themeNames = make([]string, 0, len(cat.Themes))
		for _, t := range cat.Themes {
			themeNames = append(themeNames, t.Name)
		}
		presets = cat.Presets
		locales = cat.Locales
		pathStyles = cat.PathStyles
	} else {
		themeNames = config.ThemeNames()
		presets = []string{"full", "compact", "minimal", "zen"}
		locales = []string{"auto", "en", "zh-CN", "zh-TW", "ja", "ko"}
		pathStyles = []string{"basename", "tail", "fish", "full"}
	}

	return RedactInitDetectReport(port.InitDetectReport{
		OK:         true,
		Binary:     binStatus,
		Config:     cfgStatus,
		Hosts:      hostChecks,
		Themes:     themeNames,
		Presets:    presets,
		Locales:    locales,
		PathStyles: pathStyles,
	}), nil
}

// Apply performs unlocked pre-checks then executes idempotent initialization under a data-domain shared lease.
func (s *InitService) Apply(ctx context.Context, req port.InitApplyRequest) (port.InitApplyReport, int, error) {
	fail := func(code string, exitCode int, err error, rep port.InitApplyReport) (port.InitApplyReport, int, error) {
		rep.OK = false
		rep.ErrorCode = code
		if err != nil {
			rep.Error = err.Error()
		}
		return RedactInitApplyReport(rep), exitCode, err
	}

	rep := port.InitApplyReport{
		ConflictHosts: []string{},
		ConfigAction:  "skipped",
		Hosts:         []port.InitHostResult{},
	}

	if s.binInstaller == nil || s.cfgStore == nil || s.cfgLifecycle == nil || s.settingsStore == nil {
		return fail("unavailable", 1, errors.New("init service dependencies unavailable"), rep)
	}

	// 1. Validate --hosts and --replace-hosts selectors (zero locks, zero writes).
	selector := strings.ToLower(strings.TrimSpace(req.HostSelector))
	if selector == "" {
		if len(req.Hosts) > 0 {
			selector = "explicit"
		} else {
			selector = "detected"
		}
	}

	replaceSet := make(map[string]bool, len(req.ReplaceHosts))
	for _, rh := range req.ReplaceHosts {
		h := strings.ToLower(strings.TrimSpace(rh))
		if h == "" {
			continue
		}
		if !isValidInitHost(h) {
			return fail("invalid_args", 2, fmt.Errorf("invalid host %q in --replace-hosts", rh), rep)
		}
		replaceSet[h] = true
	}

	var explicitTargets []string
	switch selector {
	case "detected":
		// Resolved from live unredacted host inspection below.
	case "all":
		explicitTargets = append([]string(nil), canonicalInitHosts...)
	case "none":
		explicitTargets = nil
	case "explicit":
		seen := make(map[string]bool, len(req.Hosts))
		for _, rh := range req.Hosts {
			h := strings.ToLower(strings.TrimSpace(rh))
			if h == "" {
				continue
			}
			if !isValidInitHost(h) {
				return fail("invalid_args", 2, fmt.Errorf("invalid host %q in --hosts", rh), rep)
			}
			if !seen[h] {
				seen[h] = true
				explicitTargets = append(explicitTargets, h)
			}
		}
		if len(explicitTargets) == 0 {
			return fail("invalid_args", 2, errors.New("--hosts cannot be empty"), rep)
		}
	default:
		return fail("invalid_args", 2, fmt.Errorf("invalid --hosts selector %q", req.HostSelector), rep)
	}

	if selector != "detected" {
		targetSet := make(map[string]bool, len(explicitTargets))
		for _, h := range explicitTargets {
			targetSet[h] = true
		}
		for h := range replaceSet {
			if !targetSet[h] {
				return fail("invalid_args", 2, fmt.Errorf("--replace-hosts includes %q which is not in target hosts", h), rep)
			}
		}
	}

	// 2. Validate config patch values & inspect current global config (zero locks).
	setMap := buildInitConfigSetMap(req)
	for k, v := range setMap {
		if _, _, vErr := config.ValidateAndCoerceSet(k, v, false); vErr != nil {
			return fail("validation_error", 2, vErr, rep)
		}
	}

	ed, edErr := s.cfgStore.LoadEditable(false, req.CWD)
	rep.ConfigPath = ed.Path
	if edErr != nil {
		return fail("corrupt_config", 2, edErr, rep)
	}
	if ed.Exists {
		if vErr := config.ValidateProfile(ed.Profile, false); vErr != nil {
			return fail("corrupt_config", 2, vErr, rep)
		}
	}
	preCheckConfigSHA := ed.RawSHA256
	if req.CheckSHA256 && req.ExpectedSHA256 != preCheckConfigSHA {
		return fail("config_conflict", 1, fmt.Errorf("%w: global config digest changed (expected %q, got %q)", port.ErrConfigConflict, req.ExpectedSHA256, preCheckConfigSHA), rep)
	}

	needConfigWrite := !ed.Exists || req.ExplicitConfigFlags
	if needConfigWrite && (!ed.Exists || strings.TrimSpace(ed.Profile.Schema) == "") {
		setMap["$schema"] = initDefaultSchemaURL
	}
	if needConfigWrite && len(setMap) > 0 {
		if _, dryErr := s.cfgLifecycle.Apply(port.ConfigPatchRequest{
			Project:        false,
			CWD:            req.CWD,
			Set:            setMap,
			CheckSHA256:    true,
			ExpectedSHA256: preCheckConfigSHA,
			DryRun:         true,
		}); dryErr != nil {
			if errors.Is(dryErr, port.ErrConfigConflict) {
				return fail("config_conflict", 1, dryErr, rep)
			}
			return fail("validation_error", 2, dryErr, rep)
		}
	}

	// 3. Validate binary status and --no-install-binary fallback filename (zero locks).
	binStatus := s.binInstaller.InspectBinary(s.version, req.Env)
	wiredBinPath := ""
	var skippedBinRes port.BinaryInstallResult
	if req.NoInstallBinary {
		if binStatus.StableExists {
			wiredBinPath = binStatus.StablePath
		} else if isRecognizableAgentHUDBinary(binStatus.CurrentPath) {
			wiredBinPath = binStatus.CurrentPath
		} else {
			return fail("validation_error", 2, fmt.Errorf("--no-install-binary requires an existing stable binary or recognizable agent-hud executable name (got %q)", binStatus.CurrentPath), rep)
		}
		skippedBinRes = port.BinaryInstallResult{
			Action:          "skipped",
			Reason:          "no_install_binary",
			SourcePath:      binStatus.CurrentPath,
			TargetPath:      binStatus.StablePath,
			WiredBinaryPath: wiredBinPath,
			BinaryStatus:    binStatus,
		}
	}

	// 4. Read-only raw host inspection (NEVER consumes redacted DoctorService fields) to compute
	//    target set, conflictHosts, and per-host ConflictDigest before acquiring any lock.
	inspected := make(map[string]port.HostWireStatus, len(canonicalInitHosts))
	preCheckDigests := make(map[string]string, len(canonicalInitHosts))
	var targetHosts []string
	var preResults []port.InitHostResult
	var conflictHosts []string

	if selector == "detected" {
		for _, h := range canonicalInitHosts {
			st, err := s.settingsStore.Inspect(h)
			if err != nil {
				return fail("inspect_failed", 1, fmt.Errorf("inspect %s: %w", h, err), rep)
			}
			inspected[h] = st
			preCheckDigests[h] = st.ConflictDigest
			if !st.Detected {
				if replaceSet[h] {
					return fail("invalid_args", 2, fmt.Errorf("--replace-hosts includes undetected host %q", h), rep)
				}
				preResults = append(preResults, port.InitHostResult{
					Host:         h,
					Status:       "skipped_not_detected",
					SettingsPath: st.SettingsPath,
				})
				continue
			}
			if st.ForeignOwner && !replaceSet[h] {
				preResults = append(preResults, port.InitHostResult{
					Host:         h,
					Status:       "skipped_foreign",
					SettingsPath: st.SettingsPath,
					Message:      st.StatusMessage,
				})
				continue
			}
			if st.Wired && !replaceSet[h] {
				preResults = append(preResults, port.InitHostResult{
					Host:         h,
					Status:       "wired",
					SettingsPath: st.SettingsPath,
					Command:      st.Command,
					SkillPath:    st.SkillPath,
					SkillStatus:  st.SkillStatus,
					Message:      "already wired",
				})
				continue
			}
			targetHosts = append(targetHosts, h)
		}
	} else {
		for _, h := range explicitTargets {
			st, err := s.settingsStore.Inspect(h)
			if err != nil {
				return fail("inspect_failed", 1, fmt.Errorf("inspect %s: %w", h, err), rep)
			}
			inspected[h] = st
			preCheckDigests[h] = st.ConflictDigest
			if st.ForeignOwner && !replaceSet[h] {
				conflictHosts = append(conflictHosts, h)
			}
		}
		if len(conflictHosts) > 0 {
			rep.ConflictHosts = conflictHosts
			for _, h := range explicitTargets {
				st := inspected[h]
				status := "not_executed"
				if st.ForeignOwner && !replaceSet[h] {
					status = "conflict"
				}
				rep.Hosts = append(rep.Hosts, port.InitHostResult{
					Host:         h,
					Status:       status,
					SettingsPath: st.SettingsPath,
					Message:      st.StatusMessage,
				})
			}
			return fail("foreign_conflict", 3, fmt.Errorf("foreign statusLine detected on host(s): %s; re-run with --replace-hosts", strings.Join(conflictHosts, ",")), rep)
		}
		targetHosts = append([]string(nil), explicitTargets...)
	}

	markRemainingNotExecuted := func(doneResults []port.InitHostResult, fromIdx int) []port.InitHostResult {
		out := append([]port.InitHostResult(nil), doneResults...)
		for j := fromIdx; j < len(targetHosts); j++ {
			th := targetHosts[j]
			out = append(out, port.InitHostResult{
				Host:         th,
				Status:       "not_executed",
				SettingsPath: inspected[th].SettingsPath,
			})
		}
		return out
	}

	// 5. Acquire a SINGLE transaction-wide shared data lease covering binary install (including
	//    --no-install-binary) through the final host wiring step so concurrent uninstall cannot
	//    remove the stable binary mid-transaction.
	unlockData, lockErr := s.binInstaller.AcquireDataSharedLock(req.Env)
	if lockErr != nil {
		rep.Hosts = markRemainingNotExecuted(preResults, 0)
		if errors.Is(lockErr, port.ErrUninstallInProgress) {
			return fail("uninstall_in_progress", 1, lockErr, rep)
		}
		if strings.Contains(lockErr.Error(), "repository checkout") {
			return fail("repo_overlap", 1, lockErr, rep)
		}
		return fail("lock_error", 1, lockErr, rep)
	}
	released := false
	releaseData := func() {
		if !released {
			released = true
			if unlockData != nil {
				unlockData()
			}
		}
	}
	defer releaseData()

	// 6. Install/update stable binary (or finalize skipped metadata).
	if req.NoInstallBinary {
		rep.Binary = skippedBinRes
	} else {
		binRes, bErr := s.binInstaller.InstallToStable(ctx, s.version, req.Env)
		rep.Binary = binRes
		if bErr != nil {
			rep.Hosts = markRemainingNotExecuted(preResults, 0)
			if errors.Is(bErr, port.ErrUninstallInProgress) {
				return fail("uninstall_in_progress", 1, bErr, rep)
			}
			return fail("binary_install_failed", 1, bErr, rep)
		}
		wiredBinPath = binRes.WiredBinaryPath
		if strings.TrimSpace(wiredBinPath) == "" {
			wiredBinPath = binRes.StablePath
			rep.Binary.WiredBinaryPath = wiredBinPath
		}

		// 6b. Integrate managed PATH when binary was installed/updated/up_to_date (skip for .test binary).
		// Hard I/O errors during PATH integration are non-fatal warnings recorded in rep.Binary.PathResult.
		if binRes.Action != "skipped" && s.pathMgr != nil {
			pRep, _ := s.pathMgr.InstallPath(ctx, req.Env, port.PathInstallOptions{
				NoModifyPath: req.NoModifyPath,
			})
			rep.Binary.PathResult = &pRep
			rep.Binary.BinaryStatus = s.binInstaller.InspectBinary(s.version, req.Env)
			if pRep.Reason == "opt_out" {
				rep.Binary.PathConfigStatus = "opt_out"
			} else if pRep.OK && pRep.PathGuidance != "" && rep.Binary.PathGuidance == "" {
				rep.Binary.PathGuidance = pRep.PathGuidance
			}
		}
	}

	// 7. Create/merge global config.jsonc when required, always checking preCheckConfigSHA.
	if needConfigWrite {
		pRes, pErr := s.cfgLifecycle.Apply(port.ConfigPatchRequest{
			Project:        false,
			CWD:            req.CWD,
			Set:            setMap,
			CheckSHA256:    true,
			ExpectedSHA256: preCheckConfigSHA,
		})
		if pErr != nil {
			rep.ConfigAction = "failed"
			rep.Hosts = markRemainingNotExecuted(preResults, 0)
			if errors.Is(pErr, port.ErrConfigConflict) {
				return fail("config_conflict", 1, pErr, rep)
			}
			if errors.Is(pErr, port.ErrUninstallInProgress) {
				return fail("uninstall_in_progress", 1, pErr, rep)
			}
			return fail("config_apply_failed", 1, pErr, rep)
		}
		rep.NewSHA256 = pRes.NewSHA256
		switch {
		case !ed.Exists && pRes.Changed:
			rep.ConfigAction = "created"
		case pRes.Changed:
			rep.ConfigAction = "updated"
		default:
			rep.ConfigAction = "unchanged"
		}
	} else {
		rep.ConfigAction = "unchanged"
		rep.NewSHA256 = preCheckConfigSHA
	}

	// 8. Wire target hosts sequentially, verifying ConflictDigest inside the host lock.
	results := append([]port.InitHostResult(nil), preResults...)
	for i, h := range targetHosts {
		replace := replaceSet[h]
		wRes, wErr := s.settingsStore.WireWithOptions(h, wiredBinPath, port.WireOptions{
			Replace:                    replace,
			PackageDir:                 req.PackageDir,
			CWD:                        req.CWD,
			SkipSkill:                  req.NoSkill,
			ExpectedConflictDigest:     preCheckDigests[h],
			RequireConflictDigestMatch: true,
		})
		if wErr != nil {
			if errors.Is(wErr, port.ErrForeignStatusLine) {
				results = append(results, port.InitHostResult{
					Host:         h,
					Status:       "conflict",
					SettingsPath: inspected[h].SettingsPath,
					Message:      wErr.Error(),
				})
				rep.ConflictHosts = []string{h}
				rep.Hosts = markRemainingNotExecuted(results, i+1)
				return fail("foreign_conflict", 3, wErr, rep)
			}
			results = append(results, port.InitHostResult{
				Host:         h,
				Status:       "failed",
				SettingsPath: inspected[h].SettingsPath,
				Message:      wErr.Error(),
			})
			rep.Hosts = markRemainingNotExecuted(results, i+1)
			if errors.Is(wErr, port.ErrUninstallInProgress) {
				return fail("uninstall_in_progress", 1, wErr, rep)
			}
			return fail("wire_failed", 1, wErr, rep)
		}
		results = append(results, port.InitHostResult{
			Host:         h,
			Status:       "wired",
			SettingsPath: wRes.SettingsPath,
			Command:      wRes.Command,
			BackupPath:   wRes.BackupPath,
			SkillPath:    wRes.SkillPath,
			SkillStatus:  wRes.SkillStatus,
			SkillError:   wRes.SkillError,
			Replaced:     wRes.Replaced,
		})
	}
	rep.Hosts = results

	// 9. Release data lease before read-only post-check verification.
	releaseData()
	if s.doctorSvc != nil {
		if dr, dErr := s.doctorSvc.Diagnose(ctx, "all", req.CWD); dErr == nil {
			rep.PostCheck = &port.InitPostCheck{
				OK:            dr.OK,
				ConfigValid:   dr.ConfigValid,
				SmokeRenderOK: dr.SmokeRenderOK,
			}
		} else {
			rep.PostCheck = &port.InitPostCheck{OK: false}
		}
	}

	rep.OK = true
	return RedactInitApplyReport(rep), 0, nil
}

func buildInitConfigSetMap(req port.InitApplyRequest) map[string]string {
	m := make(map[string]string)
	if strings.TrimSpace(req.Preset) != "" {
		m["preset"] = strings.TrimSpace(req.Preset)
	}
	if strings.TrimSpace(req.Theme) != "" {
		m["theme.name"] = strings.TrimSpace(req.Theme)
	}
	if strings.TrimSpace(req.PathStyle) != "" {
		m["layout.path.style"] = strings.TrimSpace(req.PathStyle)
	}
	if strings.TrimSpace(req.Locale) != "" {
		m["locale"] = strings.TrimSpace(req.Locale)
	}
	if strings.TrimSpace(req.HUDLocale) != "" {
		m["hudLocale"] = strings.TrimSpace(req.HUDLocale)
	}
	if strings.TrimSpace(req.Icons) != "" {
		m["theme.icons"] = strings.TrimSpace(req.Icons)
	}
	if strings.TrimSpace(req.ValueFormat) != "" {
		m["metrics.default.valueFormat"] = strings.TrimSpace(req.ValueFormat)
	}
	if strings.TrimSpace(req.BarStyle) != "" {
		m["metrics.default.barStyle"] = strings.TrimSpace(req.BarStyle)
	}
	if strings.TrimSpace(req.Currency) != "" {
		m["cost.currency"] = strings.TrimSpace(req.Currency)
	}
	return m
}

func isRecognizableAgentHUDBinary(p string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(p), `/\`)
	if trimmed == "" {
		return false
	}
	base := trimmed
	if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 {
		base = trimmed[idx+1:]
	}
	low := strings.ToLower(base)
	return low == "agent-hud" || low == "agent-hud.exe"
}
