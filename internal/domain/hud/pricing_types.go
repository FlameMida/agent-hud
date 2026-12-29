package hud

// TokenPricingVector represents the 5-dimensional token breakdown used for model pricing.
// UncachedInput excludes cache read/write tokens; Output includes thinking/reasoning tokens
// without double-counting.
type TokenPricingVector struct {
	UncachedInput int64 `json:"uncachedInput,omitempty"`
	Output        int64 `json:"output,omitempty"`
	CacheRead     int64 `json:"cacheRead,omitempty"`
	CacheWrite5m  int64 `json:"cacheWrite5m,omitempty"`
	CacheWrite1h  int64 `json:"cacheWrite1h,omitempty"`
}

// Add returns the element-wise sum of two pricing vectors.
func (v TokenPricingVector) Add(other TokenPricingVector) TokenPricingVector {
	return TokenPricingVector{
		UncachedInput: v.UncachedInput + other.UncachedInput,
		Output:        v.Output + other.Output,
		CacheRead:     v.CacheRead + other.CacheRead,
		CacheWrite5m:  v.CacheWrite5m + other.CacheWrite5m,
		CacheWrite1h:  v.CacheWrite1h + other.CacheWrite1h,
	}
}

// SubClamped returns max(0, v - base) element-wise for incremental pricing delta computation.
func (v TokenPricingVector) SubClamped(base TokenPricingVector) TokenPricingVector {
	clamp := func(a, b int64) int64 {
		if a > b {
			return a - b
		}
		return 0
	}
	return TokenPricingVector{
		UncachedInput: clamp(v.UncachedInput, base.UncachedInput),
		Output:        clamp(v.Output, base.Output),
		CacheRead:     clamp(v.CacheRead, base.CacheRead),
		CacheWrite5m:  clamp(v.CacheWrite5m, base.CacheWrite5m),
		CacheWrite1h:  clamp(v.CacheWrite1h, base.CacheWrite1h),
	}
}

// IsZero reports whether all 5 token dimensions are zero.
func (v TokenPricingVector) IsZero() bool {
	return v.UncachedInput == 0 && v.Output == 0 && v.CacheRead == 0 && v.CacheWrite5m == 0 && v.CacheWrite1h == 0
}

// TotalTokens returns the sum of all 5 dimensions.
func (v TokenPricingVector) TotalTokens() int64 {
	return v.UncachedInput + v.Output + v.CacheRead + v.CacheWrite5m + v.CacheWrite1h
}

// ModelTokenUsage holds the 10-dimensional dual-bucket token totals for a single model ID.
// Requests are classified into Normal vs LongContext at parse/branch-scan time so future
// catalog threshold changes never retroactively reclassify historical usage.
type ModelTokenUsage struct {
	Normal      TokenPricingVector `json:"normal,omitempty"`
	LongContext TokenPricingVector `json:"longContext,omitempty"`
}

// Add returns the combined dual-bucket usage.
func (u ModelTokenUsage) Add(other ModelTokenUsage) ModelTokenUsage {
	return ModelTokenUsage{
		Normal:      u.Normal.Add(other.Normal),
		LongContext: u.LongContext.Add(other.LongContext),
	}
}

// SubClamped returns the non-negative incremental delta over base.
func (u ModelTokenUsage) SubClamped(base ModelTokenUsage) ModelTokenUsage {
	return ModelTokenUsage{
		Normal:      u.Normal.SubClamped(base.Normal),
		LongContext: u.LongContext.SubClamped(base.LongContext),
	}
}

// IsZero reports whether both Normal and LongContext buckets are empty.
func (u ModelTokenUsage) IsZero() bool {
	return u.Normal.IsZero() && u.LongContext.IsZero()
}

// Max returns the element-wise maximum of two 5-dimensional pricing vectors.
func (v TokenPricingVector) Max(other TokenPricingVector) TokenPricingVector {
	mx := func(a, b int64) int64 {
		if b > a {
			return b
		}
		return a
	}
	return TokenPricingVector{
		UncachedInput: mx(v.UncachedInput, other.UncachedInput),
		Output:        mx(v.Output, other.Output),
		CacheRead:     mx(v.CacheRead, other.CacheRead),
		CacheWrite5m:  mx(v.CacheWrite5m, other.CacheWrite5m),
		CacheWrite1h:  mx(v.CacheWrite1h, other.CacheWrite1h),
	}
}

// Max returns the element-wise maximum of two 10-dimensional dual-bucket model token vectors.
func (u ModelTokenUsage) Max(other ModelTokenUsage) ModelTokenUsage {
	return ModelTokenUsage{
		Normal:      u.Normal.Max(other.Normal),
		LongContext: u.LongContext.Max(other.LongContext),
	}
}
