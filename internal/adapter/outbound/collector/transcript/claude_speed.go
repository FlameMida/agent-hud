package transcript

import (
	json "encoding/json/v2"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

const longContextThresholdTokens int64 = 200_000

const (
	maxTrackedClaudeRequests = 64
	maxTrackedClaudeMessages = 128
	maxSpeedSamples          = 256
)

// ClaudeCostState captures Claude Code's transcript "cost-state" snapshot lines.
type ClaudeCostState struct {
	TotalCostUSD                   float64 `json:"totalCostUsd,omitempty"`
	TotalAPIDurationWithoutRetries int64   `json:"totalApiDurationWithoutRetries,omitempty"`
	HasUnknownModelCost            bool    `json:"hasUnknownModelCost,omitempty"`
	TimestampMs                    int64   `json:"timestampMs,omitempty"`
	Present                        bool    `json:"present,omitempty"`
}

type claudeTrackedMsg struct {
	Key                     string                 `json:"key"`
	Model                   string                 `json:"model,omitempty"`
	RequestStartTsMs        int64                  `json:"requestStartTsMs,omitempty"`
	FirstEffectiveTsMs      int64                  `json:"firstEffectiveTsMs,omitempty"`
	LastTsMs                int64                  `json:"lastTsMs,omitempty"`
	FirstBlockThinkingDurMs int64                  `json:"firstBlockThinkingDurMs,omitempty"`
	EffectiveBlockCount     int                    `json:"effectiveBlockCount,omitempty"`
	IsLongContext           bool                   `json:"isLongContext,omitempty"`
	Classified              bool                   `json:"classified,omitempty"`
	LastVector              hud.TokenPricingVector `json:"lastVector"`
	SampleIdx               int                    `json:"sampleIdx"` // -1 if no speed sample recorded yet
}

type claudeTrackState struct {
	APIRequests     map[string]int64             `json:"apiRequests,omitempty"`
	APIRequestOrder []string                     `json:"apiRequestOrder,omitempty"`
	PendingAPIReqMs int64                        `json:"pendingApiReqMs,omitempty"`
	Messages        map[string]*claudeTrackedMsg `json:"messages,omitempty"`
	MessageOrder    []string                     `json:"messageOrder,omitempty"`
	Aliases         map[string]string            `json:"aliases,omitempty"`
}

func (cs *CursorState) ensureClaudeTrack() *claudeTrackState {
	if cs.ClaudeTrack == nil {
		cs.ClaudeTrack = &claudeTrackState{}
	}
	if cs.ClaudeTrack.APIRequests == nil {
		cs.ClaudeTrack.APIRequests = make(map[string]int64)
	}
	if cs.ClaudeTrack.Messages == nil {
		cs.ClaudeTrack.Messages = make(map[string]*claudeTrackedMsg)
	}
	if cs.ClaudeTrack.Aliases == nil {
		cs.ClaudeTrack.Aliases = make(map[string]string)
	}
	return cs.ClaudeTrack
}

func (cs *CursorState) addModelUsageVector(model string, isLongContext bool, delta hud.TokenPricingVector) {
	m := strings.TrimSpace(model)
	if m == "" || delta.IsZero() {
		return
	}
	if cs.ModelUsage == nil {
		cs.ModelUsage = make(map[string]hud.ModelTokenUsage)
	}
	cur := cs.ModelUsage[m]
	if isLongContext {
		cur.LongContext = cur.LongContext.Add(delta)
	} else {
		cur.Normal = cur.Normal.Add(delta)
	}
	cs.ModelUsage[m] = cur
}

func (cs *CursorState) appendSpeedSample(s hud.SpeedSample) int {
	cs.SpeedSamples = append(cs.SpeedSamples, s)
	if len(cs.SpeedSamples) > maxSpeedSamples {
		trim := len(cs.SpeedSamples) - maxSpeedSamples
		cs.SpeedSamples = append([]hud.SpeedSample(nil), cs.SpeedSamples[trim:]...)
		if cs.ClaudeTrack != nil {
			for _, m := range cs.ClaudeTrack.Messages {
				if m.SampleIdx >= 0 {
					m.SampleIdx -= trim
					if m.SampleIdx < 0 {
						m.SampleIdx = -1
					}
				}
			}
		}
	}
	return len(cs.SpeedSamples) - 1
}

func (cs *CursorState) applyClaudeAPIRequest(rec *rawTranscriptLine, tsMs int64) {
	if tsMs <= 0 {
		return
	}
	ct := cs.ensureClaudeTrack()
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		id = strings.TrimSpace(rec.RequestID)
	}
	if id == "" {
		id = strings.TrimSpace(rec.UUID)
	}
	if id != "" {
		id = layout.EncodeCorrelationID(id)
		if _, exists := ct.APIRequests[id]; !exists {
			ct.APIRequestOrder = append(ct.APIRequestOrder, id)
		}
		ct.APIRequests[id] = tsMs
		for len(ct.APIRequestOrder) > maxTrackedClaudeRequests {
			evict := ct.APIRequestOrder[0]
			ct.APIRequestOrder = ct.APIRequestOrder[1:]
			delete(ct.APIRequests, evict)
		}
	}
	ct.PendingAPIReqMs = tsMs
	cs.InFlightStartMs = tsMs
}

func (cs *CursorState) applyClaudeCostState(rec *rawTranscriptLine, tsMs int64) {
	cs.ClaudeCostState = &ClaudeCostState{
		TotalCostUSD:                   rec.TotalCostUSD,
		TotalAPIDurationWithoutRetries: rec.TotalAPIDurationWithoutRetries,
		HasUnknownModelCost:            rec.HasUnknownModelCost,
		TimestampMs:                    tsMs,
		Present:                        true,
	}
	cs.InFlightStartMs = 0
}

func claudeUsageToVector(u *usageBlock) hud.TokenPricingVector {
	if u == nil {
		return hud.TokenPricingVector{}
	}
	uncached := maxInt64(0, u.InputTokens)
	out := maxInt64(0, u.OutputTokens)
	cacheRead := maxInt64(0, u.CacheReadInputTokens)
	var cw5m, cw1h int64
	if u.CacheCreation != nil && (u.CacheCreation.Ephemeral5mInputTokens > 0 || u.CacheCreation.Ephemeral1hInputTokens > 0) {
		cw5m = maxInt64(0, u.CacheCreation.Ephemeral5mInputTokens)
		cw1h = maxInt64(0, u.CacheCreation.Ephemeral1hInputTokens)
	} else {
		cw5m = maxInt64(0, u.CacheCreationInputTokens)
	}
	return hud.TokenPricingVector{
		UncachedInput: uncached,
		Output:        out,
		CacheRead:     cacheRead,
		CacheWrite5m:  cw5m,
		CacheWrite1h:  cw1h,
	}
}

func parseContentBlocks(raw []byte) []contentBlock {
	if len(raw) == 0 || raw[0] != '[' {
		return nil
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	return blocks
}

func hasEffectiveClaudeContent(blocks []contentBlock) (effective bool, hasThinking bool) {
	for _, b := range blocks {
		switch b.Type {
		case "thinking":
			if strings.TrimSpace(b.Thinking) != "" || strings.TrimSpace(b.Text) != "" || strings.TrimSpace(b.Signature) != "" {
				effective = true
				hasThinking = true
			}
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				effective = true
			}
		case "tool_use":
			effective = true
		}
	}
	return effective, hasThinking
}

func collectClaudeAliasIDs(rec *rawTranscriptLine) []string {
	raw := [4]string{
		"",
		strings.TrimSpace(rec.RequestRef),
		strings.TrimSpace(rec.RequestID),
		strings.TrimSpace(rec.UUID),
	}
	if rec.Message != nil {
		raw[0] = strings.TrimSpace(rec.Message.ID)
	}
	ids := make([]string, 0, 4)
	for _, id := range raw {
		if id == "" {
			continue
		}
		enc := layout.EncodeCorrelationID(id)
		dup := false
		for _, prev := range ids {
			if prev == enc {
				dup = true
				break
			}
		}
		if !dup {
			ids = append(ids, enc)
		}
	}
	return ids
}

func (cs *CursorState) applyClaudeAssistantUsageAndSpeed(rec *rawTranscriptLine, blocks []contentBlock, turnModel string, tsMs int64) {
	if rec.IsAPIErrorMessage {
		cs.InFlightStartMs = 0
		return
	}

	u := rec.Usage
	if u == nil && rec.Message != nil {
		u = rec.Message.Usage
	}

	ids := collectClaudeAliasIDs(rec)
	if len(ids) == 0 {
		// ID-less legacy line: treat as an independent standalone record (compatible with 22k legacy logs).
		if u != nil {
			vec := claudeUsageToVector(u)
			cs.InputTokens += vec.UncachedInput
			cs.OutputTokens += vec.Output
			cs.CacheReadTokens += vec.CacheRead
			cs.CacheWriteTokens += vec.CacheWrite5m + vec.CacheWrite1h
			prompt := vec.UncachedInput + vec.CacheRead + vec.CacheWrite5m + vec.CacheWrite1h
			if prompt > 0 && !rec.IsSidechain && !strings.EqualFold(turnModel, "<synthetic>") {
				cs.LatestContextUsed = prompt
			}
			if turnTot := vec.UncachedInput + vec.Output; turnTot > 0 {
				cs.TurnDelta = turnTot
			}
			model := turnModel
			if model == "" {
				model = cs.LatestModel
			}
			cs.addModelUsageVector(model, prompt > longContextThresholdTokens, vec)

			durMs := rec.DurationMs
			if durMs <= 0 {
				durMs = rec.ElapsedMs
			}
			if vec.Output > 0 && durMs > 0 {
				cs.LastSpeedTokSec = float64(vec.Output) / (durMs / 1000.0)
				cs.appendSpeedSample(hud.SpeedSample{
					OutputTokens:   vec.Output,
					EffectiveGenMs: int64(durMs),
					SpanMs:         int64(durMs),
					TTFTMs:         0,
					TTFTProvenance: hud.SpeedProvenanceUnavailable,
					Provenance:     hud.SpeedProvenanceMeasured,
					CompletedAtMs:  tsMs,
				})
			}
		}
		return
	}

	ct := cs.ensureClaudeTrack()

	// Find an existing tracked message by any shared non-empty ID.
	var entry *claudeTrackedMsg
	for _, id := range ids {
		if canon, ok := ct.Aliases[id]; ok {
			if m, exists := ct.Messages[canon]; exists {
				entry = m
				break
			}
		}
	}
	if entry == nil {
		canon := ids[0]
		entry = &claudeTrackedMsg{
			Key:       canon,
			SampleIdx: -1,
		}
		ct.Messages[canon] = entry
		ct.MessageOrder = append(ct.MessageOrder, canon)
		for len(ct.MessageOrder) > maxTrackedClaudeMessages {
			evict := ct.MessageOrder[0]
			ct.MessageOrder = ct.MessageOrder[1:]
			delete(ct.Messages, evict)
			for alias, target := range ct.Aliases {
				if target == evict {
					delete(ct.Aliases, alias)
				}
			}
		}
	}
	// Register all non-empty IDs on this line as aliases of entry.Key.
	for _, id := range ids {
		ct.Aliases[id] = entry.Key
	}

	// Resolve model (keep non-empty).
	if turnModel != "" {
		entry.Model = turnModel
	} else if entry.Model == "" {
		entry.Model = cs.LatestModel
	}

	// Bind request start timestamp from api-request table or pending api-request.
	if entry.RequestStartTsMs == 0 {
		for _, id := range ids {
			if reqTs, ok := ct.APIRequests[id]; ok && reqTs > 0 {
				entry.RequestStartTsMs = reqTs
				break
			}
		}
		if entry.RequestStartTsMs == 0 && ct.PendingAPIReqMs > 0 && tsMs >= ct.PendingAPIReqMs && tsMs-ct.PendingAPIReqMs <= hud.SpeedMaxResponseSpanMs {
			entry.RequestStartTsMs = ct.PendingAPIReqMs
			ct.PendingAPIReqMs = 0
		}
	}

	// Track effective content blocks (skip empty metadata blocks like content:[]).
	effective, _ := hasEffectiveClaudeContent(blocks)
	if effective {
		entry.EffectiveBlockCount++
		if entry.FirstEffectiveTsMs == 0 && tsMs > 0 {
			entry.FirstEffectiveTsMs = tsMs
			if rec.ThinkingDurationMs > 0 {
				entry.FirstBlockThinkingDurMs = rec.ThinkingDurationMs
			}
		}
	}
	if tsMs > entry.LastTsMs {
		entry.LastTsMs = tsMs
	}

	// Delta-only 10-dim token accumulation across aliased blocks of the same response.
	if u != nil {
		vec := claudeUsageToVector(u)
		prompt := vec.UncachedInput + vec.CacheRead + vec.CacheWrite5m + vec.CacheWrite1h
		if !entry.Classified && prompt > 0 {
			entry.IsLongContext = prompt > longContextThresholdTokens
			entry.Classified = true
		}
		delta := vec.SubClamped(entry.LastVector)
		if !delta.IsZero() {
			cs.InputTokens += delta.UncachedInput
			cs.OutputTokens += delta.Output
			cs.CacheReadTokens += delta.CacheRead
			cs.CacheWriteTokens += delta.CacheWrite5m + delta.CacheWrite1h
			cs.addModelUsageVector(entry.Model, entry.IsLongContext, delta)
			entry.LastVector = hud.TokenPricingVector{
				UncachedInput: maxInt64(entry.LastVector.UncachedInput, vec.UncachedInput),
				Output:        maxInt64(entry.LastVector.Output, vec.Output),
				CacheRead:     maxInt64(entry.LastVector.CacheRead, vec.CacheRead),
				CacheWrite5m:  maxInt64(entry.LastVector.CacheWrite5m, vec.CacheWrite5m),
				CacheWrite1h:  maxInt64(entry.LastVector.CacheWrite1h, vec.CacheWrite1h),
			}
		}
		if prompt > 0 && !rec.IsSidechain && !strings.EqualFold(turnModel, "<synthetic>") {
			cs.LatestContextUsed = prompt
		}
		if turnTot := entry.LastVector.UncachedInput + entry.LastVector.Output; turnTot > 0 {
			cs.TurnDelta = turnTot
		}
	}

	// Compute / update in-place speed sample for this Claude response.
	outTok := entry.LastVector.Output
	if outTok > 0 {
		var ttftMs int64
		ttftProv := hud.SpeedProvenanceUnavailable
		var effectiveGenMs int64
		var spanMs int64

		reqStart := entry.RequestStartTsMs
		lastTs := entry.LastTsMs
		firstEff := entry.FirstEffectiveTsMs

		if reqStart > 0 && lastTs > reqStart {
			spanMs = lastTs - reqStart
			if firstEff > 0 && entry.FirstBlockThinkingDurMs > 0 {
				// Back-compute first-token timestamp from first effective block's thinkingDurationMs.
				firstTokTs := firstEff - entry.FirstBlockThinkingDurMs
				if firstTokTs >= reqStart && firstTokTs <= lastTs {
					if firstTokTs > reqStart {
						ttftMs = firstTokTs - reqStart
						ttftProv = hud.SpeedProvenanceEstimated
					}
					effectiveGenMs = lastTs - firstTokTs
				} else {
					effectiveGenMs = spanMs
				}
			} else if firstEff > reqStart && entry.EffectiveBlockCount >= 2 {
				// Multi-block without thinkingDurationMs: first effective block completion bounds TTFT.
				ttftMs = firstEff - reqStart
				ttftProv = hud.SpeedProvenanceEstimated
				effectiveGenMs = lastTs - firstEff
			} else {
				// Single block without thinkingDurationMs -> TTFT honestly unavailable.
				ttftMs = 0
				ttftProv = hud.SpeedProvenanceUnavailable
				effectiveGenMs = spanMs
			}
		} else {
			durMs := rec.DurationMs
			if durMs <= 0 {
				durMs = rec.ElapsedMs
			}
			if durMs > 0 {
				effectiveGenMs = int64(durMs)
				spanMs = int64(durMs)
			}
		}

		if effectiveGenMs > 0 && spanMs <= hud.SpeedMaxResponseSpanMs {
			sample := hud.SpeedSample{
				OutputTokens:   outTok,
				EffectiveGenMs: effectiveGenMs,
				SpanMs:         spanMs,
				TTFTMs:         ttftMs,
				TTFTProvenance: ttftProv,
				Provenance:     hud.SpeedProvenanceMeasured,
				CompletedAtMs:  lastTs,
			}
			if entry.SampleIdx >= 0 && entry.SampleIdx < len(cs.SpeedSamples) {
				// In-place update with exact latest (OutputTokens, EffectiveGenMs) -> exact (deltaOut, deltaDenomMs).
				cs.SpeedSamples[entry.SampleIdx] = sample
			} else {
				entry.SampleIdx = cs.appendSpeedSample(sample)
			}
			denom := effectiveGenMs
			if denom < hud.SpeedMinEffectiveDenomMs {
				denom = hud.SpeedMinEffectiveDenomMs
			}
			cs.LastSpeedTokSec = float64(outTok) * 1000.0 / float64(denom)
		}
	}

	// Clear in-flight state when a stop_reason terminates the response.
	if rec.Message != nil && strings.TrimSpace(rec.Message.StopReason) != "" {
		cs.InFlightStartMs = 0
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
