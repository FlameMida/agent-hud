package app

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

// InspectService implements port.InspectUseCase by loading recent render snapshots,
// enforcing pre-collection versioned privacy gates, supplementing narrow-skipped local probes
// strictly read-only, evaluating/reprojecting shared context & telemetry, and redacting external DTOs.
type InspectService struct {
	sessionSnap         port.SessionSnapshotStore
	collectors          []port.Collector
	ledger              port.LedgerStore
	quotaSnap           port.QuotaSnapshotStore
	hookStore           port.HookEventStore
	cfgStore            port.ConfigStore
	costResolver        *CostResolver
	roCache             port.ReadOnlyCacheStore
	agyConvRootResolver port.AgyConvRootResolver
	tr                  port.Translator
	nowFn               func() time.Time
}

// NewInspectService constructs an InspectService.
func NewInspectService(
	sessionSnap port.SessionSnapshotStore,
	collectors []port.Collector,
	ledger port.LedgerStore,
	quotaSnap port.QuotaSnapshotStore,
) *InspectService {
	return &InspectService{
		sessionSnap: sessionSnap,
		collectors:  collectors,
		ledger:      ledger,
		quotaSnap:   quotaSnap,
		nowFn:       time.Now,
	}
}

// SetHookEventStore configures optional lightweight per-session CC/Agy hook sidecar reads.
func (s *InspectService) SetHookEventStore(store port.HookEventStore) {
	s.hookStore = store
}

// SetConfigStore configures read-only effective config loading for telemetry/pricing evaluation.
func (s *InspectService) SetConfigStore(store port.ConfigStore) {
	s.cfgStore = store
}

// SetCostResolver configures the shared tiered pricing and context-window resolver.
func (s *InspectService) SetCostResolver(r *CostResolver) {
	s.costResolver = r
}

// SetReadOnlyCacheStore enforces strictly zero-disk-write collector supplementation.
func (s *InspectService) SetReadOnlyCacheStore(ro port.ReadOnlyCacheStore) {
	s.roCache = ro
}

// SetAgyConvRootResolver injects the canonical Antigravity CLI conversations root resolver
// for pre-collection read-only AgyConvRootDigest verification.
func (s *InspectService) SetAgyConvRootResolver(fn port.AgyConvRootResolver) {
	s.agyConvRootResolver = fn
}

// SetTranslator configures locale resolution for InspectReport.EffectiveLocale.
func (s *InspectService) SetTranslator(tr port.Translator) {
	s.tr = tr
}

// SetNowFn overrides the clock source (primarily for deterministic testing).
func (s *InspectService) SetNowFn(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// ListSessions returns cached recent sessions sorted newest first, defensively redacted.
func (s *InspectService) ListSessions(_ context.Context) ([]port.SessionSummary, error) {
	if s.sessionSnap == nil {
		return nil, nil
	}
	now := s.nowFn().UTC()
	snaps := s.sessionSnap.List(now)
	out := make([]port.SessionSummary, 0, len(snaps))
	for _, snap := range snaps {
		model := strings.TrimSpace(snap.State.Model.DisplayName)
		if model == "" {
			model = strings.TrimSpace(snap.State.Model.ID)
		}
		age := now.Unix() - snap.CapturedAtUnix
		if age < 0 {
			age = 0
		}
		out = append(out, port.SessionSummary{
			HostID:         snap.HostID,
			SessionID:      snap.SessionID,
			CWD:            snap.CWD,
			Model:          model,
			CapturedAtUnix: snap.CapturedAtUnix,
			AgeSec:         age,
		})
	}
	return RedactSessionSummaries(out), nil
}

type inspectLoadedConfig struct {
	prof         config.Profile
	effProfile   config.Profile
	cfgDomainKey string
	cfgFileHash  string
	cfgLoadErr   error
	hasCfgStore  bool
}

func (s *InspectService) loadConfigReadOnly(configCWD, hostID string) inspectLoadedConfig {
	res := inspectLoadedConfig{}
	res.prof, _ = config.PresetProfile("full")
	if s.cfgStore != nil {
		res.hasCfgStore = true
		if snapLoader, ok := s.cfgStore.(port.ConfigSnapshotLoader); ok {
			loaded, _, dk, fh, valid, err := snapLoader.LoadEffectiveWithDigest(configCWD, "")
			res.cfgLoadErr = err
			if err == nil || loaded.Preset != "" {
				res.prof = loaded
			}
			if valid {
				res.cfgDomainKey, res.cfgFileHash = dk, fh
			}
		} else {
			loaded, _, err := s.cfgStore.LoadEffective(configCWD, "")
			res.cfgLoadErr = err
			if err == nil || loaded.Preset != "" {
				res.prof = loaded
			}
			if digester, ok := s.cfgStore.(configDomainDigester); ok {
				if dk, fh, valid := digester.ConfigDomainDigest(configCWD, ""); valid {
					res.cfgDomainKey, res.cfgFileHash = dk, fh
				}
			}
		}
	}
	res.effProfile = config.ResolveForHost(res.prof, hostID)
	return res
}

// Inspect returns full unclipped session details or an empty-fallback live workspace probe,
// performing strictly zero disk writes, enforcing versioned privacy gates before any agydb probe,
// reprojecting context diagnostics bidirectionally, verifying single-FD rollout continuity,
// and redacting all external DTOs.
func (s *InspectService) Inspect(ctx context.Context, req port.InspectRequest) (port.InspectReport, error) {
	now := s.nowFn().UTC()
	sessions, _ := s.ListSessions(ctx)

	rawCallerCWD := ""
	if strings.TrimSpace(req.CWD) != "" {
		rawCallerCWD = req.CWD
	} else if req.Env != nil && strings.TrimSpace(req.Env["PWD"]) != "" {
		rawCallerCWD = req.Env["PWD"]
	}
	callerAbsCWD, callerHasAbs := resolveAbsCWD(rawCallerCWD)

	report := port.InspectReport{
		Sessions: sessions,
	}

	var snap port.SessionSnapshot
	var found bool
	if s.sessionSnap != nil {
		snap, found = s.sessionSnap.LoadLatest(req.HostID, req.SessionID)
	}

	if found {
		state := cloneCanonicalState(snap.State)
		state.NowUnixMs = now.UnixMilli()
		if state.HostID == "" {
			state.HostID = snap.HostID
		}
		if state.Workspace.SessionID == "" && snap.SessionID != "" {
			state.Workspace.SessionID = snap.SessionID
		}

		// Preserve immutable snapshot diagnostics/evidence before live supplementation mutates state.
		snapDiag := hud.CloneContextDiagnostics(snap.State.ContextDiagnostics)
		snapCtx := snap.State.Context

		// Determine verified directory identity (fail-closed for NoWorkspace, redacted-unverified,
		// or legacy relative-path snapshots — NEVER borrow caller directory or trust "***").
		allowDirOps := false
		dirCWD := ""
		switch {
		case snap.NoWorkspace:
			allowDirOps = false
		case snap.CWDWasRedacted:
			if snap.CWDDigest != "" && callerHasAbs {
				if verifier, ok := s.sessionSnap.(port.SnapshotCWDVerifier); ok && verifier.VerifyCWDDigest(callerAbsCWD, snap.CWDDigest) {
					allowDirOps = true
					dirCWD = callerAbsCWD
				}
			}
		default:
			snapCWD := snap.CWD
			if strings.TrimSpace(snapCWD) == "" {
				snapCWD = snap.State.Workspace.CWD
			}
			if strings.TrimSpace(snapCWD) != "" && filepath.IsAbs(snapCWD) {
				allowDirOps = true
				dirCWD = snapCWD
			}
		}
		cwdVerified := allowDirOps

		configCWD := ""
		if allowDirOps {
			configCWD = dirCWD
		}

		// Load effective config BEFORE supplementState so pre-collection privacy gates run first!
		cfg := s.loadConfigReadOnly(configCWD, state.HostID)
		configAllowsAgyDB := config.ResolveEffectiveAgyLocalDb(cfg.prof, config.Profile{}, state.HostID, cfg.cfgLoadErr)

		// Mandatory pre-collection versioned privacy gate for live agydb discovery:
		// Denies legacy v0, incomplete/null/wrong-type v1, unknown versions, explicit --config,
		// unverified redacted workspace, agyLocalDbDenied=true, and mismatched/unverified CLI root.
		allowLiveAgyDB := false
		if strings.EqualFold(strings.TrimSpace(state.HostID), "agy") && configAllowsAgyDB {
			if snap.PrivacyPolicy != nil && snap.PrivacyPolicy.IsCompleteV1() &&
				!*snap.PrivacyPolicy.AgyLocalDbDenied &&
				!*snap.PrivacyPolicy.ExplicitConfigUsed &&
				(!*snap.PrivacyPolicy.WorkspaceConfigMayApply || cwdVerified) {
				if s.agyConvRootResolver != nil && strings.TrimSpace(snap.PrivacyPolicy.AgyConvRootDigest) != "" {
					if verifier, ok := s.sessionSnap.(port.SnapshotAgyConvRootVerifier); ok {
						if convRoot, okRoot := s.agyConvRootResolver(req.Env); okRoot && strings.TrimSpace(convRoot) != "" {
							if verifier.VerifyAgyConvRootDigest(convRoot, snap.PrivacyPolicy.AgyConvRootDigest) {
								allowLiveAgyDB = true
							}
						}
					}
				}
			}
		}

		origDisplayCWD := snap.CWD
		if origDisplayCWD == "" {
			origDisplayCWD = state.Workspace.CWD
		}
		origDisplayWsCWD := state.Workspace.CWD
		origDisplayTranscript := state.Workspace.TranscriptPath

		// Prepare in-memory probe state with strict isolation boundaries.
		if allowDirOps {
			state.Workspace.CWD = dirCWD
		} else {
			state.Workspace.CWD = ""
		}
		if snap.TranscriptPathRedacted {
			state.Workspace.TranscriptPath = ""
		}

		// Configure single-FD full-prefix continuity check when snapshot carries a Codex rollout anchor.
		var continuityCheck *port.RolloutContinuityCheck
		if strings.EqualFold(strings.TrimSpace(state.HostID), "codex") &&
			snapDiag != nil && snapDiag.Evidence != nil &&
			snapDiag.Evidence.RolloutOffset > 0 &&
			strings.TrimSpace(snapDiag.Evidence.RolloutPrefixFullSHA256) != "" {
			continuityCheck = &port.RolloutContinuityCheck{
				ExpectedOffset:        snapDiag.Evidence.RolloutOffset,
				ExpectedFullPrefixSHA: snapDiag.Evidence.RolloutPrefixFullSHA256,
			}
		}

		roCols := s.readOnlyCollectorsFiltered(allowDirOps, snap.TranscriptPathRedacted, allowLiveAgyDB)
		supRes := s.supplementState(ctx, &state, roCols, continuityCheck, snapDiag, snapCtx)
		if s.hookStore != nil && state.HostID != "" && strings.TrimSpace(state.Workspace.SessionID) != "" {
			if hs, ok := s.hookStore.LoadFresh(state.HostID, state.Workspace.SessionID, now); ok {
				mergeHookActivity(&state, &hs)
			}
		}

		effLocale, costEnabled := s.evaluateInspectTelemetry(
			&state,
			roCols,
			cfg,
			snap.TranscriptPathRedacted,
			req.Env,
			now,
			snapDiag,
			snapCtx,
			allowLiveAgyDB,
			configAllowsAgyDB,
			supRes.codexRolloutUpgraded,
			supRes.codexLiveState,
		)
		report.EffectiveLocale = effLocale
		report.CostEnabled = costEnabled

		// Restore display paths (never leak unredacted caller path if snapshot was redacted).
		if snap.CWDWasRedacted || !allowDirOps {
			state.Workspace.CWD = origDisplayWsCWD
		}
		if snap.TranscriptPathRedacted {
			state.Workspace.TranscriptPath = origDisplayTranscript
		}

		age := now.Unix() - snap.CapturedAtUnix
		if age < 0 {
			age = 0
		}
		report.FallbackEmpty = false
		report.CapturedAtUnix = snap.CapturedAtUnix
		report.AgeSec = age
		report.HostID = snap.HostID
		report.SessionID = snap.SessionID
		report.CWD = origDisplayCWD
		report.State = state
	} else {
		effCWD := rawCallerCWD
		if callerHasAbs {
			effCWD = callerAbsCWD
		}
		state := hud.CanonicalState{
			HostID:    strings.ToLower(strings.TrimSpace(req.HostID)),
			NowUnixMs: now.UnixMilli(),
			Workspace: hud.WorkspaceInfo{
				CWD: effCWD,
			},
		}
		if strings.TrimSpace(effCWD) != "" {
			state.Workspace.ProjectName = filepath.Base(effCWD)
		}
		cfg := s.loadConfigReadOnly(effCWD, state.HostID)
		// Empty fallback never has an authorized snapshot, so agydb is strictly denied.
		roCols := s.readOnlyCollectorsFiltered(strings.TrimSpace(effCWD) != "", false, false)
		s.supplementState(ctx, &state, roCols, nil, nil, hud.MetricRatio{})
		effLocale, costEnabled := s.evaluateInspectTelemetry(&state, roCols, cfg, false, req.Env, now, nil, hud.MetricRatio{}, false, false, false, hud.CanonicalState{})
		report.EffectiveLocale = effLocale
		report.CostEnabled = costEnabled
		report.FallbackEmpty = true
		report.HostID = state.HostID
		report.CWD = effCWD
		report.State = state
	}

	if report.CostEnabled && s.ledger != nil {
		today, week, count := s.ledger.Summarize(now)
		report.Ledger = port.CostLedgerSummary{
			TodayUSD:     today,
			WeekUSD:      week,
			SessionCount: count,
		}
	}
	if s.quotaSnap != nil {
		report.Quotas = s.quotaSnap.ListAll(now)
	}

	// Redact ALL external DTO fields strictly AFTER internal telemetry/pricing evaluation.
	RedactExternalDTO(&report)
	return report, nil
}

func (s *InspectService) readOnlyCollectorsFiltered(allowDirOps, transcriptRedacted, allowLiveAgyDB bool) []port.Collector {
	if len(s.collectors) == 0 {
		return nil
	}
	out := make([]port.Collector, 0, len(s.collectors))
	for _, c := range s.collectors {
		if c == nil {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(c.Name()))
		if name == "agydb" && !allowLiveAgyDB {
			continue
		}
		if !allowDirOps && (name == "git" || name == "workspace" || name == "custom") {
			continue
		}
		if transcriptRedacted && name == "transcript" {
			continue
		}
		if s.roCache != nil {
			if sc, ok := c.(port.CacheScopedCollector); ok {
				out = append(out, sc.WithCacheStore(s.roCache))
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

type localeCatalogChecker interface {
	HasLocaleCatalog(tag string) bool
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

func canonicalBuiltinLocale(raw string) (string, bool) {
	if isUnsetOrPOSIXLocale(raw) {
		return "", false
	}
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	low := strings.ToLower(strings.ReplaceAll(s, "_", "-"))
	switch {
	case strings.HasPrefix(low, "zh-hant") || low == "zh-tw" || low == "zh-hk" || low == "zh-mo":
		return "zh-TW", true
	case strings.HasPrefix(low, "zh-hans") || low == "zh" || low == "zh-cn" || low == "zh-sg":
		return "zh-CN", true
	case low == "ja" || strings.HasPrefix(low, "ja-"):
		return "ja", true
	case low == "ko" || strings.HasPrefix(low, "ko-"):
		return "ko", true
	case low == "en" || strings.HasPrefix(low, "en-"):
		return "en", true
	default:
		return "", false
	}
}

// explicitEnvLocale returns an explicit AGENT_HUD_LOCALE override only when it is non-empty,
// not "auto", not a C/POSIX placeholder, and maps to an available locale catalog.
func explicitEnvLocale(env map[string]string, tr port.Translator) string {
	if env == nil {
		return ""
	}
	raw := strings.TrimSpace(env["AGENT_HUD_LOCALE"])
	if isUnsetOrPOSIXLocale(raw) {
		return ""
	}
	if tr != nil {
		if checker, ok := tr.(localeCatalogChecker); ok {
			if !checker.HasLocaleCatalog(raw) {
				return ""
			}
			return raw
		}
	}
	if _, ok := canonicalBuiltinLocale(raw); !ok {
		return ""
	}
	return raw
}

func (s *InspectService) resolveLocaleTag(configured string, env map[string]string) string {
	if s.tr != nil {
		if exp := explicitEnvLocale(env, s.tr); exp != "" {
			return s.tr.ResolveLocale(exp, env)
		}
		return s.tr.ResolveLocale(configured, env)
	}
	// Pure fallback when InspectService was constructed without a Translator.
	if exp := explicitEnvLocale(env, nil); exp != "" {
		if norm, ok := canonicalBuiltinLocale(exp); ok {
			return norm
		}
	}
	cfg := strings.TrimSpace(configured)
	if cfg != "" && !strings.EqualFold(cfg, "auto") {
		if norm, ok := canonicalBuiltinLocale(cfg); ok {
			return norm
		}
		if idx := strings.IndexAny(cfg, ".@"); idx >= 0 {
			cfg = cfg[:idx]
		}
		cfg = strings.ReplaceAll(cfg, "_", "-")
		low := strings.ToLower(cfg)
		if low == "c" || low == "posix" {
			return "en"
		}
		return cfg
	}
	if env != nil {
		for _, k := range []string{"AGENT_HUD_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
			if norm, ok := canonicalBuiltinLocale(env[k]); ok {
				return norm
			}
		}
		if langList := strings.TrimSpace(env["LANGUAGE"]); langList != "" {
			for _, part := range strings.Split(langList, ":") {
				if norm, ok := canonicalBuiltinLocale(part); ok {
					return norm
				}
			}
		}
		if norm, ok := canonicalBuiltinLocale(env["AGENT_HUD_SYSTEM_LOCALE"]); ok {
			return norm
		}
	}
	return "en"
}

func (s *InspectService) evaluateInspectTelemetry(
	state *hud.CanonicalState,
	cols []port.Collector,
	cfg inspectLoadedConfig,
	transcriptRedacted bool,
	env map[string]string,
	now time.Time,
	snapDiag *hud.ContextDiagnostics,
	snapCtx hud.MetricRatio,
	allowLiveAgyDB bool,
	configAllowsAgyDB bool,
	codexRolloutUpgraded bool,
	codexLiveState hud.CanonicalState,
) (string, bool) {
	if state == nil {
		return s.resolveLocaleTag("en", env), false
	}
	effProfile := cfg.effProfile
	costEnabled := effProfile.CostEnabled()
	effLocale := ""
	if cfg.hasCfgStore {
		effLocale = s.resolveLocaleTag(effProfile.Locale, env)
	}

	// Restore non-persisted GatewayHost read-only ONLY when cost.enabled == true so cost.enabled=false
	// never touches CostStateStore.Load(BoundChannelHost).
	if costEnabled && strings.TrimSpace(state.GatewayHost) == "" {
		if s.costResolver != nil {
			if bh := s.costResolver.BoundChannelHost(state.HostID, state.Workspace.SessionID); bh != "" {
				state.GatewayHost = bh
			}
		}
		if strings.TrimSpace(state.GatewayHost) == "" && len(env) > 0 {
			state.GatewayHost = extractInspectGatewayHost(env)
		}
	}

	var agySteps []hud.AgyStepObservation
	if !transcriptRedacted && strings.EqualFold(strings.TrimSpace(state.HostID), "agy") && strings.TrimSpace(state.Workspace.TranscriptPath) != "" {
		for _, c := range cols {
			if sp, ok := c.(agyStepProvider); ok {
				if steps := sp.LoadAgySteps(state.Workspace.TranscriptPath); len(steps) > 0 {
					agySteps = steps
					break
				}
			}
		}
	}

	// Determine whether we have versioned ContextSourceEvidence enabling lossless offline
	// bidirectional autoCompact <-> physical reprojection without original host env or live catalog.
	hasEvidence := snapDiag != nil && snapDiag.Evidence != nil && snapDiag.Evidence.SchemaVersion == 1
	liveAgyReady := allowLiveAgyDB && state.AgyDB != nil && state.AgyDB.Available

	var reproCatalogRawLimit int64
	reproAgyEnabled := allowLiveAgyDB
	if hasEvidence {
		ev := snapDiag.Evidence
		reproCatalogRawLimit = ev.CatalogRawLimit
		reconstructStateFromEvidence(state, snapDiag, snapCtx, liveAgyReady, configAllowsAgyDB, codexRolloutUpgraded, codexLiveState)
		if !liveAgyReady && configAllowsAgyDB && ev.Hints != nil && ev.Hints.AgyDBAvailable {
			reproAgyEnabled = true
		}
	}

	evalRes := EvaluateTelemetryReadOnly(state, effProfile, TelemetryReadOnlyDeps{
		CostResolver:      s.costResolver,
		QuotaSnap:         s.quotaSnap,
		HookStore:         s.hookStore,
		AgySteps:          agySteps,
		ConfigDomainKey:   cfg.cfgDomainKey,
		ConfigFileHash:    cfg.cfgFileHash,
		AgyLocalDbEnabled: reproAgyEnabled,
	}, now)

	// If snapshot carried ContextSourceEvidence and CostResolver had a different catalog
	// (including when snapshot was captured with CatalogRawLimit==0 before a catalog entry was added),
	// re-reconcile with snapshot's immutable CatalogRawLimit to stay immune to offline catalog drift!
	if hasEvidence && evalRes.CostCandidate.CatalogRawLimit != reproCatalogRawLimit {
		rawCtx := buildRawContextFromEvidence(state.HostID, snapDiag.Evidence, snapCtx, codexRolloutUpgraded, codexLiveState)
		reconcileStateContextPure(state, rawCtx, effProfile, reproCatalogRawLimit, reproAgyEnabled)
	}

	// Preserve snapshot's rollout continuity evidence onto reprojected diagnostics when not upgraded.
	if hasEvidence && !codexRolloutUpgraded && state.ContextDiagnostics != nil && state.ContextDiagnostics.Evidence != nil {
		ev := snapDiag.Evidence
		if ev.RolloutOffset > 0 && state.ContextDiagnostics.Evidence.RolloutOffset == 0 {
			state.ContextDiagnostics.Evidence.RolloutUsed = ev.RolloutUsed
			state.ContextDiagnostics.Evidence.RolloutLimit = ev.RolloutLimit
			state.ContextDiagnostics.Evidence.RolloutEstimated = ev.RolloutEstimated
			state.ContextDiagnostics.Evidence.RolloutModel = ev.RolloutModel
			state.ContextDiagnostics.Evidence.RolloutCompactions = ev.RolloutCompactions
			state.ContextDiagnostics.Evidence.RolloutOffset = ev.RolloutOffset
			state.ContextDiagnostics.Evidence.RolloutSourceGen = ev.RolloutSourceGen
			state.ContextDiagnostics.Evidence.RolloutPrefixFullSHA256 = ev.RolloutPrefixFullSHA256
		}
	}

	if !costEnabled {
		state.Cost = nil
	}
	return effLocale, costEnabled
}

func buildRawContextFromEvidence(
	hostID string,
	ev *hud.ContextSourceEvidence,
	snapCtx hud.MetricRatio,
	codexRolloutUpgraded bool,
	codexLiveState hud.CanonicalState,
) hud.MetricRatio {
	if codexRolloutUpgraded && codexLiveState.HasRolloutContext && codexLiveState.RolloutContextUsed > 0 {
		lim := ev.HostLimit
		limSrc := ev.HostLimitSource
		if lim <= 0 && codexLiveState.RolloutContextLimit > 0 {
			lim = codexLiveState.RolloutContextLimit
			limSrc = "host"
		}
		return hud.MetricRatio{
			Used:           codexLiveState.RolloutContextUsed,
			HasHostUsed:    true,
			UsedUnknown:    false,
			Estimated:      codexLiveState.RolloutContextEstimated,
			Limit:          lim,
			HasLimit:       lim > 0,
			LimitSource:    limSrc,
			HostUsedPct:    ev.HostUsedPct,
			HasHostUsedPct: ev.HasHostUsedPct,
			Unit:           "tokens",
		}
	}
	if strings.EqualFold(strings.TrimSpace(hostID), "agy") {
		var used int64
		var hasHostUsed bool
		var usedUnknown bool
		var usedSource string
		var txModelFamily string
		switch {
		case ev.HasHostUsed && ev.ProvenanceVersion >= 2:
			used = ev.HostUsed
			hasHostUsed = true
			usedUnknown = false
			usedSource = "host"
		case !ev.HasHostUsed && ev.TranscriptUsed > 0:
			used = ev.TranscriptUsed
			hasHostUsed = false
			usedUnknown = false
			usedSource = "transcript"
			txModelFamily = ev.TranscriptModelFamily
		case ev.HasHostUsed && ev.ProvenanceVersion < 2 && ev.HostUsed > 0:
			used = ev.HostUsed
			hasHostUsed = false
			usedUnknown = false
			usedSource = "legacy_unverified"
		default:
			used = 0
			hasHostUsed = false
			usedUnknown = ev.HasHostUsedPct || ev.HostLimit > 0 || snapCtx.UsedUnknown
		}
		return hud.MetricRatio{
			Used:                  used,
			HasHostUsed:           hasHostUsed,
			UsedUnknown:           usedUnknown,
			Estimated:             false,
			UsedSource:            usedSource,
			TranscriptModelFamily: txModelFamily,
			Limit:                 ev.HostLimit,
			HasLimit:              ev.HostLimit > 0,
			LimitSource:           ev.HostLimitSource,
			HostUsedPct:           ev.HostUsedPct,
			HasHostUsedPct:        ev.HasHostUsedPct,
			UsedPct:               ev.HostUsedPct,
			HasPct:                ev.HasHostUsedPct,
			PctSource: func() string {
				if ev.HasHostUsedPct {
					return "host"
				}
				return ""
			}(),
			Unit: "tokens",
		}
	}
	used := ev.HostUsed
	hasHostUsed := ev.HasHostUsed
	estimated := ev.ObservedEstimated
	if ev.ObservedUsed > 0 && (!hasHostUsed || estimated) {
		used = ev.ObservedUsed
		hasHostUsed = true
	}
	usedUnknown := !hasHostUsed && (ev.HasHostUsedPct || ev.HostLimit > 0 || snapCtx.UsedUnknown)
	return hud.MetricRatio{
		Used:           used,
		HasHostUsed:    hasHostUsed,
		UsedUnknown:    usedUnknown,
		Estimated:      estimated,
		Limit:          ev.HostLimit,
		HasLimit:       ev.HostLimit > 0,
		LimitSource:    ev.HostLimitSource,
		HostUsedPct:    ev.HostUsedPct,
		HasHostUsedPct: ev.HasHostUsedPct,
		UsedPct:        ev.HostUsedPct,
		HasPct:         ev.HasHostUsedPct,
		PctSource: func() string {
			if ev.HasHostUsedPct {
				return "host"
			}
			return ""
		}(),
		Unit: "tokens",
	}
}

func reconstructStateFromEvidence(
	state *hud.CanonicalState,
	snapDiag *hud.ContextDiagnostics,
	snapCtx hud.MetricRatio,
	liveAgyReady bool,
	configAllowsAgyDB bool,
	codexRolloutUpgraded bool,
	codexLiveState hud.CanonicalState,
) {
	if state == nil || snapDiag == nil || snapDiag.Evidence == nil {
		return
	}
	ev := snapDiag.Evidence
	if !strings.EqualFold(strings.TrimSpace(state.HostID), "agy") &&
		strings.TrimSpace(state.Model.ID) == "" &&
		strings.TrimSpace(ev.ModelID) != "" {
		state.Model.ID = ev.ModelID
	}

	// Reconstruct HostContextHints from SanitizedHostBudgetHints (zero original env needed!).
	if ev.Hints != nil {
		sh := ev.Hints
		hints := &hud.HostContextHints{
			AutoCompactDisabled:        sh.AutoCompactDisabled,
			ClaudePctOverride:          sh.ClaudePctOverride,
			ClaudeIsOfficialAPI:        sh.ClaudeIsOfficialAPI,
			ClaudeVersion:              sh.ClaudeVersion,
			PiHasExplicitReserve:       sh.PiHasExplicitReserve,
			PiInvalidCompactionSetting: sh.PiInvalidCompactionSetting,
			CodexConfigWindow:          sh.CodexConfigWindow,
			CodexAutoCompactLimit:      sh.CodexAutoCompactLimit,
			CodexWindowIsUsable:        sh.CodexWindowIsUsable,
			AgyOverrideRaw:             sh.AgyOverrideRaw,
		}
		switch sh.ClaudeExplicitSource {
		case "claude_env":
			hints.ClaudeEnvWindow = sh.ClaudeExplicitWindow
		case "claude_settings":
			hints.ClaudeSettingsWindow = sh.ClaudeExplicitWindow
		}
		if sh.PiReserveTokens != nil {
			v := *sh.PiReserveTokens
			hints.PiReserveTokens = &v
		}
		state.HostContextHints = hints

		// Reconstruct read-only snapshot AgyDBTelemetry when live DB was not re-fetched
		// and current config allows agyLocalDb, preserving BOTH switched=false and switched=true
		// via tri-state PreEvaluatedSwitched so autoCompact <-> physical reprojection is lossless.
		if !liveAgyReady && configAllowsAgyDB && sh.AgyDBAvailable {
			sw := sh.AgyDBModelSwitched
			var fixedOverhead int64
			if snapDiag.TokenBreakdown != nil {
				fixedOverhead = snapDiag.TokenBreakdown.FixedOverhead
			}
			summaryEst := sh.AgyDBCompactionEst - fixedOverhead
			if summaryEst < 0 {
				summaryEst = 0
			}
			db := &hud.AgyDBTelemetry{
				Available:            true,
				UsableGenCount:       max(int64(1), sh.AgyDBUsableGenCount),
				CtxUsed:              sh.AgyDBCtxUsed,
				CtxMax:               sh.AgyDBCtxMax,
				ProviderInputTokens:  sh.AgyDBProviderInput,
				IsOrchestrator:       sh.AgyDBIsOrchestrator,
				CompactionActive:     sh.AgyDBCompactedActive,
				CompactionSummaryEst: summaryEst,
				TokenBreakdown:       hud.CloneContextTokenBreakdown(snapDiag.TokenBreakdown),
				PreEvaluatedSwitched: &sw,
			}
			if snapDiag.Orchestrator != nil {
				db.PlannerLimit = snapDiag.Orchestrator.PlannerLimit
				db.ExecutorLimit = snapDiag.Orchestrator.ExecutorLimit
				db.ActiveRole = snapDiag.Orchestrator.ActiveRole
			}
			state.AgyDB = db
		}
	}

	// Restore pre-reconcile raw context so EvaluateTelemetryReadOnly reprojects cleanly.
	state.Context = buildRawContextFromEvidence(state.HostID, ev, snapCtx, codexRolloutUpgraded, codexLiveState)
	if codexRolloutUpgraded && codexLiveState.HasRolloutContext {
		state.HasRolloutContext = true
		state.RolloutContextUsed = codexLiveState.RolloutContextUsed
		state.RolloutContextLimit = codexLiveState.RolloutContextLimit
		state.RolloutContextEstimated = codexLiveState.RolloutContextEstimated
		state.RolloutContextModel = codexLiveState.RolloutContextModel
		state.RolloutContextCompactions = codexLiveState.RolloutContextCompactions
		state.RolloutContextOffset = codexLiveState.RolloutContextOffset
		state.RolloutPrefixFullSHA256 = codexLiveState.RolloutPrefixFullSHA256
	}
}

func extractInspectGatewayHost(env map[string]string) string {
	for _, key := range []string{"ANTHROPIC_BASE_URL", "OPENAI_BASE_URL", "AGY_BASE_URL", "GEMINI_BASE_URL", "GOOGLE_GEMINI_BASE_URL"} {
		raw := strings.TrimSpace(env[key])
		if raw == "" {
			continue
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			return strings.ToLower(strings.TrimSpace(u.Hostname()))
		}
	}
	return ""
}

type supplementOutcome struct {
	codexRolloutUpgraded bool
	codexLiveState       hud.CanonicalState
}

func shouldAcceptLiveCodexRolloutReplacement(
	snapDiag *hud.ContextDiagnostics,
	live hud.CanonicalState,
	continuityVerified bool,
) bool {
	if !continuityVerified || snapDiag == nil || snapDiag.Evidence == nil {
		return false
	}
	ev := snapDiag.Evidence
	if !live.HasRolloutContext || live.RolloutContextUsed <= 0 || live.RolloutContextEstimated {
		return false
	}
	if live.RolloutContextOffset <= ev.RolloutOffset {
		return false
	}
	if ev.RolloutSourceGen > 0 && live.SourceGen > 0 && live.SourceGen != ev.RolloutSourceGen {
		return false
	}
	if live.RolloutContextCompactions < ev.RolloutCompactions {
		return false
	}
	snapModel := strings.TrimSpace(ev.RolloutModel)
	if snapModel == "" {
		snapModel = strings.TrimSpace(ev.ModelID)
	}
	liveModel := strings.TrimSpace(live.RolloutContextModel)
	if snapModel != "" && liveModel != "" && hud.CanonicalModelFamily(snapModel) != hud.CanonicalModelFamily(liveModel) {
		return false
	}
	return true
}

func (s *InspectService) supplementState(
	ctx context.Context,
	state *hud.CanonicalState,
	active []port.Collector,
	continuityCheck *port.RolloutContinuityCheck,
	snapDiag *hud.ContextDiagnostics,
	snapCtx hud.MetricRatio,
) supplementOutcome {
	var outcome supplementOutcome
	if len(active) == 0 || state == nil {
		return outcome
	}

	colCtx, cancel := context.WithTimeout(ctx, collectorBudget)
	defer cancel()

	type colDone struct {
		idx                int
		name               string
		state              hud.CanonicalState
		ok                 bool
		continuityVerified bool
		usedContinuityAPI  bool
	}
	ch := make(chan colDone, len(active))
	for i, col := range active {
		local := cloneStateForCollector(*state)
		colName := strings.ToLower(strings.TrimSpace(col.Name()))
		go func(idx int, name string, c port.Collector, st hud.CanonicalState) {
			ok := true
			contOK := false
			usedCont := false
			defer func() {
				if recover() != nil {
					ok = false
				}
				ch <- colDone{
					idx:                idx,
					name:               name,
					state:              st,
					ok:                 ok,
					continuityVerified: contOK,
					usedContinuityAPI:  usedCont,
				}
			}()
			runCtx := colCtx
			if sbc, okSBC := c.(port.ScopedBudgetCollector); okSBC {
				runCtx = sbc.WithOperationBudget(runCtx)
			}
			if name == "transcript" && continuityCheck != nil {
				if rcv, okRCV := c.(port.RolloutContinuityVerifier); okRCV {
					usedCont = true
					_, verified, err := rcv.CollectWithContinuityCheck(runCtx, &st, *continuityCheck)
					if err != nil {
						ok = false
						return
					}
					contOK = verified
					return
				}
			}
			_ = c.Collect(runCtx, &st)
		}(i, colName, col, local)
	}

	results := make([]colDone, len(active))
	collected := make([]bool, len(active))
	remaining := len(active)

waitLoop:
	for remaining > 0 {
		select {
		case done := <-ch:
			if done.ok {
				results[done.idx] = done
				collected[done.idx] = true
			}
			remaining--
		case <-colCtx.Done():
			for {
				select {
				case done := <-ch:
					if done.ok {
						results[done.idx] = done
						collected[done.idx] = true
					}
				default:
					break waitLoop
				}
			}
		}
	}

	hasSnapEstimate := strings.EqualFold(strings.TrimSpace(state.HostID), "codex") &&
		((snapCtx.Estimated && snapCtx.Used > 0) ||
			(snapDiag != nil && snapDiag.Evidence != nil && snapDiag.Evidence.RolloutEstimated && snapDiag.Evidence.RolloutUsed > 0))

	for i := range active {
		if !collected[i] {
			continue
		}
		done := results[i]
		if done.name == "transcript" && hasSnapEstimate && continuityCheck != nil {
			if done.usedContinuityAPI && shouldAcceptLiveCodexRolloutReplacement(snapDiag, done.state, done.continuityVerified) {
				outcome.codexRolloutUpgraded = true
				outcome.codexLiveState = cloneCanonicalState(done.state)
				mergeCollectorResult(state, &done.state)
			} else {
				// Continuity/freshness check failed: NEVER overwrite the snapshot's estimated context
				// or rollout evidence with an unverified/shorter/tampered/model-switched rollout!
				sanitized := cloneCanonicalState(done.state)
				sanitized.Context = hud.MetricRatio{}
				sanitized.HasRolloutContext = false
				sanitized.RolloutContextUsed = 0
				sanitized.RolloutContextLimit = 0
				sanitized.RolloutContextEstimated = false
				sanitized.RolloutContextModel = ""
				sanitized.RolloutContextCompactions = 0
				sanitized.RolloutContextOffset = 0
				sanitized.RolloutPrefixFullSHA256 = ""
				mergeCollectorResult(state, &sanitized)
			}
			continue
		}
		mergeCollectorResult(state, &done.state)
	}
	return outcome
}
