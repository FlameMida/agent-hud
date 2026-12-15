package pricing

import (
	"math"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// ModelPrice holds USD per 1M tokens pricing and context metadata for a single model.
type ModelPrice struct {
	InputPer1M                   float64 `json:"inputPer1M"`
	OutputPer1M                  float64 `json:"outputPer1M"`
	CacheReadPer1M               float64 `json:"cacheReadPer1M"`
	CacheWrite5mPer1M            float64 `json:"cacheWrite5mPer1M"`
	CacheWrite1hPer1M            float64 `json:"cacheWrite1hPer1M"`
	LongContextThreshold         int64   `json:"longContextThreshold,omitempty"`
	LongContextInputPer1M        float64 `json:"longContextInputPer1M,omitempty"`
	LongContextOutputPer1M       float64 `json:"longContextOutputPer1M,omitempty"`
	LongContextCacheReadPer1M    float64 `json:"longContextCacheReadPer1M,omitempty"`
	LongContextCacheWrite5mPer1M float64 `json:"longContextCacheWrite5mPer1M,omitempty"`
	LongContextCacheWrite1hPer1M float64 `json:"longContextCacheWrite1hPer1M,omitempty"`
	ContextWindow                int64   `json:"contextWindow,omitempty"`
	MaxOutputTokens              int64   `json:"maxOutputTokens,omitempty"`
}

// IsValid reports whether all numeric price fields are finite and non-negative.
func (p ModelPrice) IsValid() bool {
	vals := []float64{
		p.InputPer1M, p.OutputPer1M, p.CacheReadPer1M, p.CacheWrite5mPer1M, p.CacheWrite1hPer1M,
		p.LongContextInputPer1M, p.LongContextOutputPer1M,
		p.LongContextCacheReadPer1M, p.LongContextCacheWrite5mPer1M, p.LongContextCacheWrite1hPer1M,
	}
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return false
		}
	}
	return p.ContextWindow >= 0 && p.MaxOutputTokens >= 0 && p.LongContextThreshold >= 0
}

// Scale multiplies all price rates by a non-negative finite factor.
func (p ModelPrice) Scale(mult float64) ModelPrice {
	if math.IsNaN(mult) || math.IsInf(mult, 0) || mult < 0 {
		return p
	}
	p.InputPer1M *= mult
	p.OutputPer1M *= mult
	p.CacheReadPer1M *= mult
	p.CacheWrite5mPer1M *= mult
	p.CacheWrite1hPer1M *= mult
	p.LongContextInputPer1M *= mult
	p.LongContextOutputPer1M *= mult
	p.LongContextCacheReadPer1M *= mult
	p.LongContextCacheWrite5mPer1M *= mult
	p.LongContextCacheWrite1hPer1M *= mult
	return p
}

// EffectiveLongContextThreshold returns the prompt token threshold above which long-context
// pricing applies (defaults to 200,000 when long-context rates are present without an explicit threshold).
func (p ModelPrice) EffectiveLongContextThreshold() int64 {
	if p.LongContextThreshold > 0 {
		return p.LongContextThreshold
	}
	if p.LongContextInputPer1M > 0 || p.LongContextOutputPer1M > 0 {
		return 200_000
	}
	return 200_000
}

// CalculateCostUSD computes the USD cost for a 10-dimensional dual-bucket token usage vector.
func (p ModelPrice) CalculateCostUSD(usage hud.ModelTokenUsage) float64 {
	var total float64
	if !usage.Normal.IsZero() {
		total += (float64(usage.Normal.UncachedInput)*p.InputPer1M +
			float64(usage.Normal.Output)*p.OutputPer1M +
			float64(usage.Normal.CacheRead)*p.CacheReadPer1M +
			float64(usage.Normal.CacheWrite5m)*p.CacheWrite5mPer1M +
			float64(usage.Normal.CacheWrite1h)*p.CacheWrite1hPer1M) / 1_000_000.0
	}
	if !usage.LongContext.IsZero() {
		lcIn := p.LongContextInputPer1M
		if lcIn == 0 && p.InputPer1M > 0 {
			lcIn = p.InputPer1M
		}
		lcOut := p.LongContextOutputPer1M
		if lcOut == 0 && p.OutputPer1M > 0 {
			lcOut = p.OutputPer1M
		}
		lcCR := p.LongContextCacheReadPer1M
		if lcCR == 0 && p.CacheReadPer1M > 0 {
			lcCR = p.CacheReadPer1M
		}
		lcCW5 := p.LongContextCacheWrite5mPer1M
		if lcCW5 == 0 && p.CacheWrite5mPer1M > 0 {
			lcCW5 = p.CacheWrite5mPer1M
		}
		lcCW1 := p.LongContextCacheWrite1hPer1M
		if lcCW1 == 0 && p.CacheWrite1hPer1M > 0 {
			lcCW1 = p.CacheWrite1hPer1M
		}
		total += (float64(usage.LongContext.UncachedInput)*lcIn +
			float64(usage.LongContext.Output)*lcOut +
			float64(usage.LongContext.CacheRead)*lcCR +
			float64(usage.LongContext.CacheWrite5m)*lcCW5 +
			float64(usage.LongContext.CacheWrite1h)*lcCW1) / 1_000_000.0
	}
	if math.IsNaN(total) || math.IsInf(total, 0) || total < 0 {
		return 0
	}
	return total
}

// CalculateCostNano computes the fixed-point int64 nanoUSD cost (1 USD = 1_000_000_000 nanoUSD).
func (p ModelPrice) CalculateCostNano(usage hud.ModelTokenUsage) int64 {
	return int64(math.Round(p.CalculateCostUSD(usage) * 1e9))
}

// Catalog represents a compact normalized pricing catalog (either live-fetched or built-in).
type Catalog struct {
	SchemaVersion int                   `json:"schemaVersion"`
	UpdatedAtUnix int64                 `json:"updatedAtUnix"`
	Source        string                `json:"source,omitempty"`
	Models        map[string]ModelPrice `json:"models"`
}

// PriceOverride represents per-model user overrides with tri-state pointers (nil / 0 / non-zero).
// ContextWindow is completely decoupled from the 5 price override fields.
type PriceOverride struct {
	Input         *float64 `json:"input,omitempty"`
	Output        *float64 `json:"output,omitempty"`
	CacheRead     *float64 `json:"cacheRead,omitempty"`
	CacheWrite5m  *float64 `json:"cacheWrite5m,omitempty"`
	CacheWrite1h  *float64 `json:"cacheWrite1h,omitempty"`
	ContextWindow *int64   `json:"contextWindow,omitempty"`
}

// HasPriceFields reports whether at least one price field (excluding ContextWindow) is set.
func (o PriceOverride) HasPriceFields() bool {
	return o.Input != nil || o.Output != nil || o.CacheRead != nil || o.CacheWrite5m != nil || o.CacheWrite1h != nil
}
