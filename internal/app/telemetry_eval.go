package app

import (
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

// TelemetryReadOnlyDeps supplies strictly read-only port dependencies shared by RenderService and InspectService.
type TelemetryReadOnlyDeps struct {
	CostResolver    *CostResolver
	QuotaSnap       port.QuotaSnapshotStore
	HookStore       port.HookEventStore
	AgySteps        []hud.AgyStepObservation
	ConfigDomainKey string
	ConfigFileHash  string
}

// TelemetryEvalResult captures all read-only evaluated telemetry and optional deferred commit candidates.
type TelemetryEvalResult struct {
	CostCandidate     CostEvalCandidate
	AgyMatchedSpeed   []port.InvocationMatchCandidate
	AgyLatestInvNum   int
	HasAgySpeedCommit bool
}

// EvaluateTelemetryReadOnly evaluates speed (including Agy Hook step-range matching), decoupled
// context window limits, and tiered pricing / ledger previews without performing ANY disk writes.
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

	// 1. Agy read-only Hook invocation step-range speed evaluation (strictly zero TTFT).
	if hostID == "agy" && deps.HookStore != nil && sessionID != "" {
		if hst, ok := deps.HookStore.LoadFresh("agy", sessionID, now); ok {
			evaluateAgyHookSpeedReadOnly(state, hst, deps.AgySteps, now.UnixMilli(), &res)
		}
	}

	// 2. Cost & decoupled context window evaluation.
	if deps.CostResolver != nil {
		costCand := deps.CostResolver.EvaluateReadOnlyWithPolicy(state, prof, deps.ConfigDomainKey, deps.ConfigFileHash, now)
		res.CostCandidate = costCand

		// Apply decoupled context window limit (override > host > model_tag > catalog > builtin > unknown).
		if costCand.ContextLimit > 0 {
			state.Context.Limit = costCand.ContextLimit
			state.Context.HasLimit = true
			state.Context.LimitSource = costCand.ContextLimitSource
			if costCand.ResolvedHasPct {
				state.Context.UsedPct = costCand.ResolvedContextPct
				state.Context.HasPct = true
				if costCand.ResolvedPctDerived || state.Context.PctSource != "host" {
					state.Context.PctSource = "derived"
				}
			}
			if state.Context.Unit == "" {
				state.Context.Unit = "tokens"
			}
		}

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

	return res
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
		// Agy honestly omits TTFT.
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
