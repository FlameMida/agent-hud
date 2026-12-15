package hud

import "math"

// SpeedProvenance indicates how a speed or TTFT metric was obtained.
type SpeedProvenance string

const (
	SpeedProvenanceMeasured    SpeedProvenance = "measured"
	SpeedProvenanceEstimated   SpeedProvenance = "estimated"
	SpeedProvenanceUnavailable SpeedProvenance = "unavailable"
)

const (
	SpeedMinEffectiveDenomMs     int64 = 500
	SpeedMaxResponseSpanMs       int64 = 15 * 60 * 1000
	SpeedMaxFutureSkewMs         int64 = 5_000
	SpeedInFlightProjectionMaxMs int64 = 300_000
)

// SpeedInfo holds unified cross-host generation speed and TTFT telemetry.
// When non-nil, TTFTMs and TTFTProvenance are always serialized explicitly in JSON.
type SpeedInfo struct {
	CurrentTokSec     float64         `json:"currentTokSec,omitempty"`
	CurrentProvenance SpeedProvenance `json:"currentProvenance,omitempty"`
	SessionAvgTokSec  float64         `json:"sessionAvgTokSec,omitempty"`
	SampleCount       int             `json:"sampleCount,omitempty"`
	TTFTMs            int64           `json:"ttftMs"`
	TTFTProvenance    SpeedProvenance `json:"ttftProvenance"`
	InFlight          bool            `json:"inFlight,omitempty"`
	InFlightStartMs   int64           `json:"inFlightStartMs,omitempty"`
}

// SpeedSample represents a single completed assistant response speed observation.
type SpeedSample struct {
	OutputTokens   int64           `json:"outputTokens"`
	EffectiveGenMs int64           `json:"effectiveGenMs"`
	SpanMs         int64           `json:"spanMs,omitempty"`
	TTFTMs         int64           `json:"ttftMs,omitempty"`
	TTFTProvenance SpeedProvenance `json:"ttftProvenance,omitempty"`
	Provenance     SpeedProvenance `json:"provenance,omitempty"`
	CompletedAtMs  int64           `json:"completedAtMs,omitempty"`
}

// LiveStreamSpeed carries an active streaming measurement (e.g., Pi 3s sliding window).
type LiveStreamSpeed struct {
	TokSec         float64         `json:"tokSec,omitempty"`
	Provenance     SpeedProvenance `json:"provenance,omitempty"`
	ElapsedMs      int64           `json:"elapsedMs,omitempty"`
	TTFTMs         int64           `json:"ttftMs,omitempty"`
	TTFTProvenance SpeedProvenance `json:"ttftProvenance,omitempty"`
	ObservedAtMs   int64           `json:"observedAtMs,omitempty"`
	HasTrueDelta   bool            `json:"hasTrueDelta,omitempty"`
}

func isFinitePositive(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
}

// ComputeSpeedSummary aggregates completed response samples and optional live/in-flight state
// according to the three-tier real-time speed contract:
//  1. Live stream with elapsed >= 500ms & true output watermark delta (measured), or explicit char estimate (estimated).
//  2. Non-streaming in-flight response within 300s using duration-weighted average of last <=3 valid samples (estimated).
//  3. Idle fallback to last valid completed response sample.
func ComputeSpeedSummary(samples []SpeedSample, live *LiveStreamSpeed, inFlightStartMs, nowMs int64) *SpeedInfo {
	type validEntry struct {
		sample  SpeedSample
		denomMs int64
		tokSec  float64
	}

	valid := make([]validEntry, 0, len(samples))
	var totalOut int64
	var totalDenomMs int64

	for _, s := range samples {
		if s.OutputTokens <= 0 || s.EffectiveGenMs < 0 || s.CompletedAtMs < 0 {
			continue
		}
		if s.EffectiveGenMs > SpeedMaxResponseSpanMs {
			continue
		}
		span := s.SpanMs
		if span <= 0 {
			span = s.EffectiveGenMs
		}
		if span > SpeedMaxResponseSpanMs {
			continue
		}
		if nowMs > 0 && s.CompletedAtMs > nowMs+SpeedMaxFutureSkewMs {
			continue
		}
		denom := s.EffectiveGenMs
		if denom < SpeedMinEffectiveDenomMs {
			denom = SpeedMinEffectiveDenomMs
		}
		rate := float64(s.OutputTokens) * 1000.0 / float64(denom)
		if !isFinitePositive(rate) {
			continue
		}
		if s.Provenance == "" {
			s.Provenance = SpeedProvenanceMeasured
		}
		valid = append(valid, validEntry{
			sample:  s,
			denomMs: denom,
			tokSec:  rate,
		})
		totalOut += s.OutputTokens
		totalDenomMs += denom
	}

	var liveRate float64
	var liveProv SpeedProvenance
	liveReady := false
	liveActive := false
	if live != nil {
		notFuture := nowMs <= 0 || live.ObservedAtMs <= nowMs+SpeedMaxFutureSkewMs
		elapsedOK := live.ElapsedMs >= 0 && live.ElapsedMs <= SpeedMaxResponseSpanMs
		if notFuture && elapsedOK {
			liveActive = true
			if isFinitePositive(live.TokSec) {
				if live.HasTrueDelta && live.ElapsedMs >= SpeedMinEffectiveDenomMs {
					liveReady = true
					liveRate = live.TokSec
					if live.Provenance == SpeedProvenanceEstimated {
						liveProv = SpeedProvenanceEstimated
					} else {
						liveProv = SpeedProvenanceMeasured
					}
				} else if !live.HasTrueDelta || live.Provenance == SpeedProvenanceEstimated {
					// Without a true output watermark advance, never report measured.
					liveReady = true
					liveRate = live.TokSec
					liveProv = SpeedProvenanceEstimated
				}
			}
		}
	}

	inFlightValid := false
	if inFlightStartMs > 0 {
		if nowMs <= 0 {
			inFlightValid = true
		} else if inFlightStartMs <= nowMs+SpeedMaxFutureSkewMs && nowMs-inFlightStartMs <= SpeedInFlightProjectionMaxMs {
			inFlightValid = true
		}
	}

	// Determine TTFT (prefer active live stream, else latest valid completed sample).
	var ttftMs int64
	ttftProv := SpeedProvenanceUnavailable
	if liveActive && live.TTFTMs > 0 && live.TTFTMs <= SpeedMaxResponseSpanMs &&
		live.TTFTProvenance != "" && live.TTFTProvenance != SpeedProvenanceUnavailable {
		ttftMs = live.TTFTMs
		ttftProv = live.TTFTProvenance
	} else if len(valid) > 0 {
		last := valid[len(valid)-1].sample
		if last.TTFTMs > 0 && last.TTFTMs <= SpeedMaxResponseSpanMs &&
			last.TTFTProvenance != "" && last.TTFTProvenance != SpeedProvenanceUnavailable {
			ttftMs = last.TTFTMs
			ttftProv = last.TTFTProvenance
		}
	}

	var currentTokSec float64
	currentProv := SpeedProvenanceUnavailable

	switch {
	case liveReady:
		// Tier 1: live streaming telemetry.
		currentTokSec = liveRate
		currentProv = liveProv
	case inFlightValid && len(valid) > 0:
		// Tier 2: non-streaming in-flight projection from last <=3 valid samples (duration-weighted).
		start := len(valid) - 3
		if start < 0 {
			start = 0
		}
		var recentOut, recentDenom int64
		for _, e := range valid[start:] {
			recentOut += e.sample.OutputTokens
			recentDenom += e.denomMs
		}
		if recentOut > 0 && recentDenom > 0 {
			r := float64(recentOut) * 1000.0 / float64(recentDenom)
			if isFinitePositive(r) {
				currentTokSec = r
				currentProv = SpeedProvenanceEstimated
			}
		}
	case len(valid) > 0:
		// Tier 3: idle fallback to last valid completed sample.
		last := valid[len(valid)-1]
		currentTokSec = last.tokSec
		currentProv = last.sample.Provenance
	}

	var sessionAvg float64
	if len(valid) > 0 && totalDenomMs > 0 {
		avg := float64(totalOut) * 1000.0 / float64(totalDenomMs)
		if isFinitePositive(avg) {
			sessionAvg = avg
		}
	}

	if currentTokSec == 0 && sessionAvg == 0 && ttftMs == 0 {
		return nil
	}

	info := &SpeedInfo{
		CurrentTokSec:     currentTokSec,
		CurrentProvenance: currentProv,
		SessionAvgTokSec:  sessionAvg,
		SampleCount:       len(valid),
		TTFTMs:            ttftMs,
		TTFTProvenance:    ttftProv,
		InFlight:          inFlightValid || liveReady,
	}
	if inFlightValid {
		info.InFlightStartMs = inFlightStartMs
	}
	return info
}
