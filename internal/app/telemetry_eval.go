package app

import (
	"math"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

// TelemetryReadOnlyDeps supplies strictly read-only port dependencies shared by RenderService and InspectService.
type TelemetryReadOnlyDeps struct {
	CostResolver      *CostResolver
	QuotaSnap         port.QuotaSnapshotStore
	HookStore         port.HookEventStore
	AgySteps          []hud.AgyStepObservation
	ConfigDomainKey   string
	ConfigFileHash    string
	AgyLocalDbEnabled bool
}

// TelemetryEvalResult captures all read-only evaluated telemetry and optional deferred commit candidates.
type TelemetryEvalResult struct {
	CostCandidate     CostEvalCandidate
	AgyMatchedSpeed   []port.InvocationMatchCandidate
	AgyLatestInvNum   int
	HasAgySpeedCommit bool
}

// EvaluateTelemetryReadOnly evaluates speed (including Agy DB + Hook step-range merging),
// decoupled physical & effective context window reconciliation (even when CostResolver is nil),
// coherent Layer 1 token stats, and tiered pricing / ledger previews without ANY disk writes.
// Shared between RenderService (which may subsequently commit returned candidates) and InspectService
// (which discards candidates to guarantee zero disk writes).
func EvaluateTelemetryReadOnly(
	state *hud.CanonicalState,
	prof config.Profile,
	deps TelemetryReadOnlyDeps,
	now time.Time,
) TelemetryEvalResult {
	var res TelemetryEvalResult
	if state == nil {
		return res
	}
	if now.IsZero() {
		now = time.Now()
	}

	hostID := strings.ToLower(strings.TrimSpace(state.HostID))
	sessionID := strings.TrimSpace(state.Workspace.SessionID)

	// 1. Order-independent Agy telemetry merge: Hook speed first, then AgyDB speed/TTFT,
	//    coherent Layer 1 TokenStats, and max Compactions.
	if hostID == "agy" && deps.HookStore != nil && sessionID != "" {
		if hst, ok := deps.HookStore.LoadFresh("agy", sessionID, now); ok {
			evaluateAgyHookSpeedReadOnly(state, hst, deps.AgySteps, now.UnixMilli(), &res)
		}
	}
	if hostID == "agy" && deps.AgyLocalDbEnabled && state.AgyDB != nil && state.AgyDB.Available {
		mergeAgyDBMetricsOrderIndependent(state, state.AgyDB)
	}

	// Capture pre-reconciliation raw context and filter rejected Agy transcript/legacy numerators
	// BEFORE CostResolver or ReconcileContextBudget consumes state.Context.
	rawCtx := filterRejectedAgyContext(state, state.Context, deps.AgyLocalDbEnabled)
	state.Context = rawCtx

	// 2. Cost & catalog lookup (when CostResolver is wired).
	var catalogRawLimit int64
	if deps.CostResolver != nil {
		costCand := deps.CostResolver.EvaluateReadOnlyWithPolicy(state, prof, deps.ConfigDomainKey, deps.ConfigFileHash, now)
		res.CostCandidate = costCand
		catalogRawLimit = costCand.CatalogRawLimit

		// Apply resolved session cost and Today/Week preview ONLY when cost.enabled is true.
		if !prof.CostEnabled() {
			state.Cost = nil
		} else if costCand.HasSession {
			if state.Cost == nil {
				state.Cost = &hud.CostInfo{}
			}
			state.Cost.SessionUSD = costCand.SessionUSD
			state.Cost.HasSession = true
			state.Cost.Estimated = costCand.Estimated
			state.Cost.Source = costCand.Source
			state.Cost.TrustTier = costCand.TrustTier
			if costCand.HasToday {
				state.Cost.TodayUSD = costCand.TodayUSD
				state.Cost.HasToday = true
			}
			if costCand.HasWeek {
				state.Cost.WeekUSD = costCand.WeekUSD
				state.Cost.HasWeek = true
			}
		}
	}

	// 3. Decoupled two-stage physical window resolution + unified four-host effective budget reconciliation.
	//    ALWAYS runs regardless of CostResolver presence or cost.enabled!
	reconcileStateContextPure(state, rawCtx, prof, catalogRawLimit, deps.AgyLocalDbEnabled)

	return res
}

// filterRejectedAgyContext strips rejected non-host Agy transcript or legacy_unverified numerators
// before CostResolver or ResolvePhysicalContextWindow evaluates context windows or percentages.
func filterRejectedAgyContext(state *hud.CanonicalState, rawCtx hud.MetricRatio, agyLocalDbEnabled bool) hud.MetricRatio {
	if state == nil || !agyLocalDbEnabled || state.AgyDB == nil || !state.AgyDB.Available {
		return rawCtx
	}
	if !strings.EqualFold(strings.TrimSpace(state.HostID), "agy") {
		return rawCtx
	}
	if rawCtx.HasHostUsed || (rawCtx.UsedSource != "transcript" && rawCtx.UsedSource != "legacy_unverified") {
		return rawCtx
	}
	rawMachineID := layout.EnsureInternalModelSanitized(strings.TrimSpace(state.Model.ID), "model")
	switched := state.AgyDB.UsableGenCount > 0 && hud.EvaluateAgyDBModelSwitched(rawMachineID, state.Model.DisplayName, state.AgyDB)
	txConflict := rawCtx.UsedSource == "transcript" && hud.TranscriptConflictsWithAgyDB(
		rawMachineID,
		rawCtx.TranscriptModelFamily,
		state.AgyDB.LastResponseModelFamily,
		state.AgyDB.LastModelRedacted,
	)
	if !switched && !txConflict {
		return rawCtx
	}
	rawCtx.Used = 0
	rawCtx.UsedUnknown = true
	rawCtx.Estimated = false
	rawCtx.UsedSource = ""
	rawCtx.TranscriptModelFamily = ""
	if rawCtx.HasHostUsedPct {
		rawCtx.UsedPct = rawCtx.HostUsedPct
		rawCtx.HasPct = true
		rawCtx.PctSource = "host"
	} else if rawCtx.PctSource != "host" {
		rawCtx.UsedPct = 0
		rawCtx.HasPct = false
		rawCtx.PctSource = ""
	}
	return rawCtx
}

// reconcileStateContextPure resolves PhysicalLimit via shared hud.ResolvePhysicalContextWindow
// and reconciles Context + ContextDiagnostics via shared hud.ReconcileContextBudget with zero IO.
// Shared across RenderService, InspectService, RenderFallback, and PreviewService.
func reconcileStateContextPure(
	state *hud.CanonicalState,
	rawCtx hud.MetricRatio,
	prof config.Profile,
	catalogRawLimit int64,
	agyLocalDbEnabled bool,
) {
	if state == nil {
		return
	}
	rawCtx = filterRejectedAgyContext(state, rawCtx, agyLocalDbEnabled)

	rawMachineID := layout.EnsureInternalModelSanitized(strings.TrimSpace(state.Model.ID), "model")
	lookupModelID := rawMachineID
	if lookupModelID == "" {
		lookupModelID = layout.EnsureInternalModelSanitized(strings.TrimSpace(state.Model.DisplayName), "model")
	}

	domainOverrides := configOverridesToDomain(prof.Pricing.Overrides)
	var overrideWin int64
	if ov, ok := pricing.FindOverride(domainOverrides, lookupModelID); ok && ov.ContextWindow != nil && *ov.ContextWindow > 0 {
		overrideWin = *ov.ContextWindow
	}

	var configuredPhysicalLimit int64
	var hostLimitIsUsable bool
	if state.HostContextHints != nil {
		configuredPhysicalLimit = state.HostContextHints.CodexConfigWindow
		hostLimitIsUsable = state.HostContextHints.CodexWindowIsUsable
	}

	var hostLimit int64
	hostLimitSource := rawCtx.LimitSource
	if rawCtx.Limit > 0 && (hostLimitSource == "" || hostLimitSource == "host" || hostLimitSource == "provisional" || hostLimitSource == "host_usable") {
		hostLimit = rawCtx.Limit
	} else {
		hostLimitSource = ""
	}

	physLimit, physSrc := hud.ResolvePhysicalContextWindow(
		overrideWin,
		configuredPhysicalLimit,
		hostLimit,
		hostLimitSource,
		hostLimitIsUsable,
		lookupModelID,
		catalogRawLimit,
		rawCtx.Used,
		rawCtx.UsedUnknown,
	)

	var agyDB *hud.AgyDBTelemetry
	if agyLocalDbEnabled {
		agyDB = state.AgyDB
	}

	reconciled, diag := hud.ReconcileContextBudget(hud.ContextReconcileInput{
		HostID:              state.HostID,
		BudgetMode:          prof.ContextBudgetMode(),
		ActiveModelID:       rawMachineID,
		ActiveModelDisplay:  state.Model.DisplayName,
		Current:             rawCtx,
		PhysicalLimit:       physLimit,
		PhysicalLimitSource: physSrc,
		CatalogRawLimit:     catalogRawLimit,
		AgyLocalDbEnabled:   agyLocalDbEnabled,
		Hints:               state.HostContextHints,
		AgyDB:               agyDB,
	})
	if reconciled.Unit == "" {
		reconciled.Unit = rawCtx.Unit
		if reconciled.Unit == "" && (reconciled.HasLimit || reconciled.HasPct || reconciled.Used > 0) {
			reconciled.Unit = "tokens"
		}
	}

	// Attach Codex rollout continuity evidence for offline Inspect freshness verification.
	if diag.Evidence != nil && state.HasRolloutContext {
		diag.Evidence.RolloutUsed = state.RolloutContextUsed
		diag.Evidence.RolloutLimit = state.RolloutContextLimit
		diag.Evidence.RolloutEstimated = state.RolloutContextEstimated
		diag.Evidence.RolloutModel = state.RolloutContextModel
		diag.Evidence.RolloutCompactions = state.RolloutContextCompactions
		diag.Evidence.RolloutOffset = state.RolloutContextOffset
		diag.Evidence.RolloutSourceGen = state.SourceGen
		diag.Evidence.RolloutPrefixFullSHA256 = state.RolloutPrefixFullSHA256
	}

	state.Context = reconciled
	state.ContextDiagnostics = &diag
}

func mergeAgyDBMetricsOrderIndependent(state *hud.CanonicalState, db *hud.AgyDBTelemetry) {
	if state == nil || db == nil || !db.Available {
		return
	}

	// 1. Speed & TTFT: DB measured throughput overrides Hook; DB TTFT-only (out==0) merges cleanly
	//    with Hook throughput; all-canceled DB (!HasMeasuredThroughput && !HasMeasuredTTFT) preserves Hook.
	if db.HasMeasuredThroughput && db.Speed != nil {
		sp := *db.Speed
		if db.HasMeasuredTTFT && db.MeasuredTTFTMs > 0 {
			sp.TTFTMs = db.MeasuredTTFTMs
			sp.TTFTProvenance = hud.SpeedProvenanceMeasured
		} else {
			sp.TTFTMs = 0
			sp.TTFTProvenance = hud.SpeedProvenanceUnavailable
		}
		state.Speed = &sp
	} else if db.HasMeasuredTTFT && db.MeasuredTTFTMs > 0 {
		if state.Speed == nil {
			state.Speed = &hud.SpeedInfo{}
		}
		state.Speed.TTFTMs = db.MeasuredTTFTMs
		state.Speed.TTFTProvenance = hud.SpeedProvenanceMeasured
	}

	// 2. Coherent Layer 1 TokenStats tuple from Agy DB cumulative counters.
	dbUncached := db.CumulativeUncached
	dbCR := db.CumulativeCacheRead
	dbCW := db.CumulativeCacheWrite
	dbOut := db.CumulativeOutput
	dbReas := db.CumulativeReasoning
	dbIn := dbUncached + dbCR + dbCW
	dbTotal := dbIn + dbOut
	if dbTotal > 0 || dbCR > 0 || dbCW > 0 || dbReas > 0 {
		dbTokens := &hud.TokenStats{
			UncachedInput:    dbUncached,
			HasUncachedInput: true,
			Input:            dbIn,
			Output:           dbOut,
			CacheRead:        dbCR,
			CacheWrite:       dbCW,
			Reasoning:        dbReas,
			Total:            dbTotal,
		}
		if dbCR > 0 && dbIn > 0 {
			pct := float64(dbCR) * 100.0 / float64(dbIn)
			if pct > 100 {
				pct = 100
			}
			dbTokens.CacheHot = true
			dbTokens.CacheRatio = &hud.MetricRatio{
				Used:     dbCR,
				Limit:    dbIn,
				HasLimit: false,
				UsedPct:  math.Round(pct*10) / 10,
				HasPct:   true,
			}
		}
		if state.Tokens == nil {
			state.Tokens = dbTokens
		} else {
			srcCache := dbTokens.CacheRead + dbTokens.CacheWrite
			dstCache := state.Tokens.CacheRead + state.Tokens.CacheWrite
			dbWins := dbTokens.Total > state.Tokens.Total ||
				(dbTokens.Total == state.Tokens.Total && srcCache > dstCache) ||
				(dbTokens.Total == state.Tokens.Total && srcCache == dstCache && dbTokens.HasUncachedInput && !state.Tokens.HasUncachedInput)
			if dbWins {
				prevSpeed := state.Tokens.SpeedTokSec
				prevDelta := state.Tokens.TurnDelta
				*state.Tokens = *dbTokens
				if state.Tokens.SpeedTokSec == 0 {
					state.Tokens.SpeedTokSec = prevSpeed
				}
				if state.Tokens.TurnDelta == 0 {
					state.Tokens.TurnDelta = prevDelta
				}
			} else if dbReas > state.Tokens.Reasoning {
				state.Tokens.Reasoning = dbReas
			}
		}
	}

	if state.Speed != nil && state.Speed.CurrentTokSec > 0 {
		if state.Tokens == nil {
			state.Tokens = &hud.TokenStats{}
		}
		state.Tokens.SpeedTokSec = state.Speed.CurrentTokSec
	}

	// 3. Compactions: max(existing, db.CompactionCount).
	if db.CompactionCount > 0 {
		if state.Session == nil {
			state.Session = &hud.SessionMeta{}
		}
		if db.CompactionCount > state.Session.Compactions {
			state.Session.Compactions = db.CompactionCount
		}
	}
}

func evaluateAgyHookSpeedReadOnly(
	state *hud.CanonicalState,
	hst port.HookSessionState,
	steps []hud.AgyStepObservation,
	nowMs int64,
	res *TelemetryEvalResult,
) {
	windows := make([]hud.AgyInvocationWindow, 0, len(hst.Invocations))
	latestInv := -1
	var inFlightStartMs int64
	for _, w := range hst.Invocations {
		if w.InvocationNum > latestInv {
			latestInv = w.InvocationNum
		}
		if w.StartedAtMs > 0 && w.EndedAtMs == 0 && !w.HasError {
			if w.StartedAtMs > inFlightStartMs {
				inFlightStartMs = w.StartedAtMs
			}
		}
		windows = append(windows, hud.AgyInvocationWindow{
			InvocationNum:   w.InvocationNum,
			InitialNumSteps: w.InitialNumSteps,
			StartedAtMs:     w.StartedAtMs,
			EndedAtMs:       w.EndedAtMs,
			HasError:        w.HasError,
		})
	}

	matched := hud.MatchAgyInvocationSteps(windows, steps)
	wm := hst.MatchedHighWatermark
	if !hst.HasMatchedWatermark {
		wm = -1
	}
	seenOOO := make(map[int]struct{}, len(hst.MatchedOutOfOrder))
	for _, n := range hst.MatchedOutOfOrder {
		seenOOO[n] = struct{}{}
	}

	totalOut := hst.MatchedOutTokens
	totalDenomMs := hst.MatchedGenMs
	totalCount := hst.MatchedCount

	var newSamples []hud.SpeedSample
	var commitCands []port.InvocationMatchCandidate

	for _, m := range matched {
		if m.InvocationNum > latestInv {
			latestInv = m.InvocationNum
		}
		denom := m.EffectiveGenMs
		if denom < hud.SpeedMinEffectiveDenomMs {
			denom = hud.SpeedMinEffectiveDenomMs
		}
		newSamples = append(newSamples, hud.SpeedSample{
			OutputTokens:   m.OutputTokens,
			EffectiveGenMs: m.EffectiveGenMs,
			SpanMs:         m.SpanMs,
			TTFTMs:         0,
			TTFTProvenance: hud.SpeedProvenanceUnavailable,
			Provenance:     hud.SpeedProvenanceMeasured,
			CompletedAtMs:  m.CompletedAtMs,
		})

		if m.InvocationNum > wm {
			if _, dup := seenOOO[m.InvocationNum]; !dup {
				totalOut += m.OutputTokens
				totalDenomMs += denom
				totalCount++
				commitCands = append(commitCands, port.InvocationMatchCandidate{
					InvocationNum:  m.InvocationNum,
					OutputTokens:   m.OutputTokens,
					EffectiveGenMs: m.EffectiveGenMs,
					SpanMs:         m.SpanMs,
					CompletedAtMs:  m.CompletedAtMs,
				})
			}
		}
	}

	if len(commitCands) > 0 {
		res.AgyMatchedSpeed = commitCands
		res.AgyLatestInvNum = latestInv
		res.HasAgySpeedCommit = true
	}

	var speedInfo *hud.SpeedInfo
	if len(newSamples) > 0 || inFlightStartMs > 0 {
		speedInfo = hud.ComputeSpeedSummary(newSamples, nil, inFlightStartMs, nowMs)
	}
	if totalCount > 0 && totalOut > 0 && totalDenomMs > 0 {
		avg := float64(totalOut) * 1000.0 / float64(totalDenomMs)
		if speedInfo == nil {
			speedInfo = &hud.SpeedInfo{
				CurrentTokSec:     avg,
				CurrentProvenance: hud.SpeedProvenanceMeasured,
				SessionAvgTokSec:  avg,
				SampleCount:       totalCount,
				TTFTMs:            0,
				TTFTProvenance:    hud.SpeedProvenanceUnavailable,
			}
		} else {
			speedInfo.SessionAvgTokSec = avg
			if totalCount > speedInfo.SampleCount {
				speedInfo.SampleCount = totalCount
			}
		}
	}

	if speedInfo != nil {
		// Agy Hook path honestly omits TTFT; AgyDB TTFT (when enabled) merges afterward.
		speedInfo.TTFTMs = 0
		speedInfo.TTFTProvenance = hud.SpeedProvenanceUnavailable
		state.Speed = speedInfo
		if speedInfo.CurrentTokSec > 0 {
			if state.Tokens == nil {
				state.Tokens = &hud.TokenStats{}
			}
			state.Tokens.SpeedTokSec = speedInfo.CurrentTokSec
		}
	}
}
