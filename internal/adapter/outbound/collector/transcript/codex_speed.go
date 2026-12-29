package transcript

import (
	"sort"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

const maxCodexSeenResponses = 256

type timeInterval struct {
	StartMs int64 `json:"startMs"`
	EndMs   int64 `json:"endMs"`
}

type codexRolloutState struct {
	SessionMetaID          string                 `json:"sessionMetaId,omitempty"`
	ModelProvider          string                 `json:"modelProvider,omitempty"`
	HistoryStartOrdinal    int64                  `json:"historyStartOrdinal,omitempty"`
	SessionMismatch        bool                   `json:"sessionMismatch,omitempty"`
	CurrentTurnID          string                 `json:"currentTurnId,omitempty"`
	CurrentModel           string                 `json:"currentModel,omitempty"`
	AuthoritativeTotal     hud.TokenPricingVector `json:"authoritativeTotal"`
	AppliedTotal           hud.TokenPricingVector `json:"appliedTotal"`
	AuthoritativeReasoning int64                  `json:"authoritativeReasoning,omitempty"`
	AppliedReasoning       int64                  `json:"appliedReasoning,omitempty"`
	SeenResponseIDs        []string               `json:"seenResponseIds,omitempty"`

	// Active turn timing & token accumulators for Union(gen) \ Union(tool).
	TurnActive        bool             `json:"turnActive,omitempty"`
	TurnStartMs       int64            `json:"turnStartMs,omitempty"`
	TurnOutputTokens  int64            `json:"turnOutputTokens,omitempty"`
	TurnGenIntervals  []timeInterval   `json:"turnGenIntervals,omitempty"`
	TurnToolIntervals []timeInterval   `json:"turnToolIntervals,omitempty"`
	TurnOpenTools     map[string]int64 `json:"turnOpenTools,omitempty"`
}

func (cs *CursorState) ensureCodexState() *codexRolloutState {
	if cs.Codex == nil {
		cs.Codex = &codexRolloutState{}
	}
	if cs.Codex.TurnOpenTools == nil {
		cs.Codex.TurnOpenTools = make(map[string]int64)
	}
	return cs.Codex
}

func codexUsageToVector(u *codexTokenUsage) (hud.TokenPricingVector, int64) {
	if u == nil {
		return hud.TokenPricingVector{}, 0
	}
	cacheRead := maxInt64(0, u.CachedInputTokens)
	cacheWrite5m := maxInt64(0, u.CacheWriteInputTokens)
	// Codex input_tokens includes cached + cache_write tokens; deduct to obtain uncached input.
	uncached := u.InputTokens - cacheRead - cacheWrite5m
	if uncached < 0 {
		uncached = 0
	}
	// Codex output_tokens ALREADY includes reasoning_output_tokens; never double-count.
	output := maxInt64(0, u.OutputTokens)
	prompt := u.InputTokens
	if sum := uncached + cacheRead + cacheWrite5m; sum > prompt {
		prompt = sum
	}
	return hud.TokenPricingVector{
		UncachedInput: uncached,
		Output:        output,
		CacheRead:     cacheRead,
		CacheWrite5m:  cacheWrite5m,
	}, prompt
}

func maxTokenVector(a, b hud.TokenPricingVector) hud.TokenPricingVector {
	return hud.TokenPricingVector{
		UncachedInput: maxInt64(a.UncachedInput, b.UncachedInput),
		Output:        maxInt64(a.Output, b.Output),
		CacheRead:     maxInt64(a.CacheRead, b.CacheRead),
		CacheWrite5m:  maxInt64(a.CacheWrite5m, b.CacheWrite5m),
		CacheWrite1h:  maxInt64(a.CacheWrite1h, b.CacheWrite1h),
	}
}

func (st *codexRolloutState) hasSeenResponse(id string) bool {
	for _, existing := range st.SeenResponseIDs {
		if existing == id {
			return true
		}
	}
	return false
}

func (st *codexRolloutState) markSeenResponse(id string) {
	if id == "" {
		return
	}
	st.SeenResponseIDs = appendBoundedString(st.SeenResponseIDs, id, maxCodexSeenResponses)
}

func (cs *CursorState) applyCodexLine(rec *rawTranscriptLine, tsMs int64, lineOrd int64, expectedSessionID string) bool {
	switch rec.Type {
	case "session_meta":
		if rec.Payload == nil {
			return true
		}
		st := cs.ensureCodexState()
		if id := strings.TrimSpace(rec.Payload.ID); id != "" {
			if expectedSessionID != "" && !strings.EqualFold(id, expectedSessionID) {
				st.SessionMismatch = true
			}
			st.SessionMetaID = layout.EncodeCorrelationID(id)
		}
		if prov := strings.TrimSpace(rec.Payload.ModelProvider); prov != "" {
			st.ModelProvider = layout.SanitizeExternalModelIdentifier(prov, "provider")
		}
		if rec.Payload.SubagentHistoryStartOrdinal > 0 {
			st.HistoryStartOrdinal = rec.Payload.SubagentHistoryStartOrdinal
		}
		return true

	case "compacted":
		cs.Compactions++
		cs.LatestContextUsed = 0
		cs.LatestContextEstimated = false
		return true

	case "turn_context", "token_usage_record", "response_item", "event_msg":
		if rec.Payload == nil {
			return true
		}
		st := cs.ensureCodexState()
		if st.SessionMismatch {
			return true
		}
		// Filter out copied parent history lines strictly before subagent_history_start_ordinal.
		if st.HistoryStartOrdinal > 0 && lineOrd < st.HistoryStartOrdinal {
			return true
		}
		switch rec.Type {
		case "turn_context":
			if m := layout.SanitizeExternalModelIdentifier(rec.Payload.Model, "model"); m != "" {
				if st.CurrentModel != "" && !strings.EqualFold(st.CurrentModel, m) {
					cs.LatestContextUsed = 0
					cs.LatestContextEstimated = false
					cs.LatestContextLimit = 0
					cs.LatestContextModel = m
				} else if cs.LatestContextModel == "" {
					cs.LatestContextModel = m
				}
				st.CurrentModel = m
				cs.LatestModel = m
			}
			if tid := strings.TrimSpace(rec.Payload.TurnID); tid != "" {
				st.CurrentTurnID = layout.EncodeCorrelationID(tid)
			}
		case "token_usage_record":
			cs.applyCodexTokenUsageRecord(st, rec.Payload)
		case "response_item", "event_msg":
			cs.applyCodexRolloutEventV3(st, rec.Type, rec.Payload, tsMs)
		}
		return true
	}
	return false
}

func (cs *CursorState) applyCodexUsageDelta(st *codexRolloutState, model string, delta hud.TokenPricingVector, promptForTier int64) {
	if delta.IsZero() {
		return
	}
	cs.InputTokens += delta.UncachedInput
	cs.OutputTokens += delta.Output
	cs.CacheReadTokens += delta.CacheRead
	cs.CacheWriteTokens += delta.CacheWrite5m + delta.CacheWrite1h
	if turnTot := delta.UncachedInput + delta.Output; turnTot > 0 {
		cs.TurnDelta = turnTot
	}
	if model == "" {
		model = st.CurrentModel
	}
	if model == "" {
		model = cs.LatestModel
	}
	if promptForTier <= 0 {
		promptForTier = delta.UncachedInput + delta.CacheRead + delta.CacheWrite5m + delta.CacheWrite1h
	}
	cs.addModelUsageVector(model, promptForTier > longContextThresholdTokens, delta)
	st.TurnOutputTokens += delta.Output
}

func (cs *CursorState) applyCodexTokenUsageRecord(st *codexRolloutState, p *codexPayload) {
	respID := layout.EncodeCorrelationID(p.ResponseID)
	if respID != "" && st.hasSeenResponse(respID) {
		return
	}
	if respID != "" {
		st.markSeenResponse(respID)
	}
	model := layout.SanitizeExternalModelIdentifier(p.Model, "model")
	if model != "" {
		st.CurrentModel = model
		cs.LatestModel = model
	}

	var promptForTier int64
	if p.Usage != nil {
		_, promptForTier = codexUsageToVector(p.Usage)
		if promptForTier > 0 {
			cs.LatestContextUsed = promptForTier
			cs.LatestContextEstimated = false
			if model != "" {
				cs.LatestContextModel = model
			} else if st.CurrentModel != "" {
				cs.LatestContextModel = st.CurrentModel
			}
		}
	}

	if p.ThreadTokenUsage != nil {
		tVec, tPrompt := codexUsageToVector(p.ThreadTokenUsage)
		delta := tVec.SubClamped(st.AppliedTotal)
		st.AppliedTotal = maxTokenVector(st.AppliedTotal, tVec)
		st.AuthoritativeTotal = maxTokenVector(st.AuthoritativeTotal, tVec)
		if tReason := maxInt64(0, p.ThreadTokenUsage.ReasoningOutputTokens); tReason > 0 {
			if tReason > st.AppliedReasoning {
				cs.ReasoningTokens += tReason - st.AppliedReasoning
				st.AppliedReasoning = tReason
			}
			if tReason > st.AuthoritativeReasoning {
				st.AuthoritativeReasoning = tReason
			}
		}
		if promptForTier == 0 {
			promptForTier = tPrompt
		}
		cs.applyCodexUsageDelta(st, model, delta, promptForTier)
		return
	}
	if p.Usage != nil {
		uVec, _ := codexUsageToVector(p.Usage)
		newAuth := st.AuthoritativeTotal.Add(uVec)
		delta := newAuth.SubClamped(st.AppliedTotal)
		st.AuthoritativeTotal = newAuth
		st.AppliedTotal = maxTokenVector(st.AppliedTotal, newAuth)
		if uReason := maxInt64(0, p.Usage.ReasoningOutputTokens); uReason > 0 {
			newAuthR := st.AuthoritativeReasoning + uReason
			if newAuthR > st.AppliedReasoning {
				cs.ReasoningTokens += newAuthR - st.AppliedReasoning
				st.AppliedReasoning = newAuthR
			}
			st.AuthoritativeReasoning = newAuthR
		}
		cs.applyCodexUsageDelta(st, model, delta, promptForTier)
	}
}

func (cs *CursorState) applyCodexTokenCount(st *codexRolloutState, p *codexPayload) {
	if p.Info == nil {
		return
	}
	if p.Info.ModelContextWindow > 0 {
		cs.LatestContextLimit = p.Info.ModelContextWindow
	}
	ctxModel := st.CurrentModel
	if ctxModel == "" {
		ctxModel = cs.LatestModel
	}
	var promptForTier int64
	if p.Info.LastTokenUsage != nil {
		_, promptForTier = codexUsageToVector(p.Info.LastTokenUsage)
		if promptForTier > 0 {
			cs.LatestContextUsed = promptForTier
			cs.LatestContextEstimated = false
			cs.LatestContextModel = ctxModel
		} else if p.Info.LastTokenUsage.TotalTokens > 0 {
			// Post-compaction Codex emits last_token_usage with total_tokens estimate and zero input_tokens.
			cs.LatestContextUsed = p.Info.LastTokenUsage.TotalTokens
			cs.LatestContextEstimated = true
			cs.LatestContextModel = ctxModel
		}
	}
	if p.Info.TotalTokenUsage != nil {
		tVec, tPrompt := codexUsageToVector(p.Info.TotalTokenUsage)
		delta := tVec.SubClamped(st.AppliedTotal)
		st.AppliedTotal = maxTokenVector(st.AppliedTotal, tVec)
		if tReason := maxInt64(0, p.Info.TotalTokenUsage.ReasoningOutputTokens); tReason > st.AppliedReasoning {
			cs.ReasoningTokens += tReason - st.AppliedReasoning
			st.AppliedReasoning = tReason
		}
		if promptForTier == 0 {
			promptForTier = tPrompt
		}
		cs.applyCodexUsageDelta(st, st.CurrentModel, delta, promptForTier)
	}
}

func (cs *CursorState) resetCodexTurn(st *codexRolloutState) {
	st.TurnActive = false
	st.TurnStartMs = 0
	st.TurnOutputTokens = 0
	st.TurnGenIntervals = nil
	st.TurnToolIntervals = nil
	clear(st.TurnOpenTools)
	cs.InFlightStartMs = 0
}

func (cs *CursorState) finalizeCodexTurn(st *codexRolloutState, completedAtMs int64) {
	// Close any lingering open tool calls at completedAtMs.
	if completedAtMs > 0 {
		for _, startMs := range st.TurnOpenTools {
			if startMs > 0 && completedAtMs > startMs {
				st.TurnToolIntervals = append(st.TurnToolIntervals, timeInterval{StartMs: startMs, EndMs: completedAtMs})
			}
		}
	}
	genIntervals := st.TurnGenIntervals
	if len(genIntervals) == 0 && st.TurnStartMs > 0 && completedAtMs > st.TurnStartMs {
		genIntervals = []timeInterval{{StartMs: st.TurnStartMs, EndMs: completedAtMs}}
	}

	if st.TurnOutputTokens > 0 && len(genIntervals) > 0 {
		effectiveMs := intervalUnionDiffMs(genIntervals, st.TurnToolIntervals)
		mergedGen := mergeIntervals(genIntervals)
		var spanMs int64
		if len(mergedGen) > 0 {
			spanMs = mergedGen[len(mergedGen)-1].EndMs - mergedGen[0].StartMs
		}
		if effectiveMs > 0 && spanMs <= hud.SpeedMaxResponseSpanMs {
			endTs := completedAtMs
			if endTs <= 0 && len(mergedGen) > 0 {
				endTs = mergedGen[len(mergedGen)-1].EndMs
			}
			cs.appendSpeedSample(hud.SpeedSample{
				OutputTokens:   st.TurnOutputTokens,
				EffectiveGenMs: effectiveMs,
				SpanMs:         spanMs,
				TTFTMs:         0,
				TTFTProvenance: hud.SpeedProvenanceUnavailable,
				Provenance:     hud.SpeedProvenanceMeasured,
				CompletedAtMs:  endTs,
			})
			denom := effectiveMs
			if denom < hud.SpeedMinEffectiveDenomMs {
				denom = hud.SpeedMinEffectiveDenomMs
			}
			cs.LastSpeedTokSec = float64(st.TurnOutputTokens) * 1000.0 / float64(denom)
		}
	}
	cs.resetCodexTurn(st)
}

func (cs *CursorState) applyCodexRolloutEventV3(st *codexRolloutState, lineType string, p *codexPayload, tsMs int64) {
	if lineType == "event_msg" {
		switch strings.ToLower(strings.TrimSpace(p.Type)) {
		case "task_started", "user_message":
			cs.resetCodexTurn(st)
			st.TurnActive = true
			if tsMs > 0 {
				st.TurnStartMs = tsMs
				cs.InFlightStartMs = tsMs
			}
		case "token_count":
			cs.applyCodexTokenCount(st, p)
		case "context_compacted":
			cs.Compactions++
			cs.LatestContextUsed = 0
			cs.LatestContextEstimated = false
		case "item_completed":
			if p.Item != nil {
				itemType := strings.ToLower(strings.TrimSpace(p.Item.Type))
				if itemType == "reasoning" || itemType == "agentmessage" || itemType == "agent_message" {
					sMs := parseTimestampMs(p.Item.StartedAt)
					eMs := parseTimestampMs(p.Item.CompletedAt)
					if eMs == 0 {
						eMs = tsMs
					}
					if sMs > 0 && eMs > sMs {
						st.TurnGenIntervals = append(st.TurnGenIntervals, timeInterval{StartMs: sMs, EndMs: eMs})
					}
				}
			}
		case "task_complete":
			clear(cs.ActiveTools)
			clear(cs.AnonQueues)
			cs.finalizeCodexTurn(st, tsMs)
		case "turn_aborted":
			clear(cs.ActiveTools)
			clear(cs.AnonQueues)
			cs.resetCodexTurn(st)
		}
		return
	}

	// response_item: reuse sanitized/opaque callID returned by applyCodexRolloutEvent for TurnOpenTools.
	switch p.Type {
	case "function_call", "custom_tool_call":
		callID := cs.applyCodexRolloutEvent(lineType, p, tsMs)
		if tsMs > 0 && callID != "" {
			st.TurnOpenTools[callID] = tsMs
		}

	case "function_call_output", "custom_tool_call_output":
		callID := cs.applyCodexRolloutEvent(lineType, p, tsMs)
		if callID != "" {
			if startMs, ok := st.TurnOpenTools[callID]; ok {
				delete(st.TurnOpenTools, callID)
				if startMs > 0 && tsMs > startMs {
					st.TurnToolIntervals = append(st.TurnToolIntervals, timeInterval{StartMs: startMs, EndMs: tsMs})
				}
			}
		}
	}
}

func mergeIntervals(ivs []timeInterval) []timeInterval {
	valid := make([]timeInterval, 0, len(ivs))
	for _, iv := range ivs {
		if iv.EndMs > iv.StartMs {
			valid = append(valid, iv)
		}
	}
	if len(valid) <= 1 {
		return valid
	}
	sort.Slice(valid, func(i, j int) bool {
		if valid[i].StartMs != valid[j].StartMs {
			return valid[i].StartMs < valid[j].StartMs
		}
		return valid[i].EndMs < valid[j].EndMs
	})
	merged := []timeInterval{valid[0]}
	for _, iv := range valid[1:] {
		last := &merged[len(merged)-1]
		if iv.StartMs <= last.EndMs {
			if iv.EndMs > last.EndMs {
				last.EndMs = iv.EndMs
			}
		} else {
			merged = append(merged, iv)
		}
	}
	return merged
}

// intervalUnionDiffMs computes duration(Union(gen) \ Union(tools)) in milliseconds.
func intervalUnionDiffMs(gen, tools []timeInterval) int64 {
	g := mergeIntervals(gen)
	if len(g) == 0 {
		return 0
	}
	t := mergeIntervals(tools)
	var total int64
	ti := 0
	for _, gi := range g {
		curStart := gi.StartMs
		for ti < len(t) && t[ti].EndMs <= curStart {
			ti++
		}
		j := ti
		for j < len(t) && t[j].StartMs < gi.EndMs {
			if t[j].StartMs > curStart {
				total += t[j].StartMs - curStart
			}
			if t[j].EndMs > curStart {
				curStart = t[j].EndMs
			}
			if curStart >= gi.EndMs {
				break
			}
			j++
		}
		if curStart < gi.EndMs {
			total += gi.EndMs - curStart
		}
	}
	return total
}
