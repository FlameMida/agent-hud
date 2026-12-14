package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	// DefaultLiteLLMURL is the hardcoded allowlisted LiteLLM public pricing catalog URL.
	DefaultLiteLLMURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"
	// DefaultOpenRouterURL is the hardcoded allowlisted OpenRouter public model catalog URL.
	DefaultOpenRouterURL = "https://openrouter.ai/api/v1/models"

	maxCatalogBodyBytes = 16 << 20 // 16 MiB decompressed cap
	maxRedirectHops     = 3
	defaultHTTPTimeout  = 12 * time.Second
)

// FetcherOption configures a pricing Fetcher (test URLs/client injected strictly via constructor DI).
type FetcherOption func(*Fetcher)

// WithLiteLLMURL overrides the LiteLLM source URL (intended for tests only).
func WithLiteLLMURL(u string) FetcherOption {
	return func(f *Fetcher) { f.liteLLMURL = u }
}

// WithOpenRouterURL overrides the OpenRouter source URL (intended for tests only).
func WithOpenRouterURL(u string) FetcherOption {
	return func(f *Fetcher) { f.openRouterURL = u }
}

// WithHTTPClient injects a custom HTTP client.
func WithHTTPClient(c *http.Client) FetcherOption {
	return func(f *Fetcher) { f.client = c }
}

// WithAllowedHosts replaces the redirect host allowlist (intended for tests only).
func WithAllowedHosts(hosts ...string) FetcherOption {
	return func(f *Fetcher) {
		f.allowedHosts = make(map[string]struct{}, len(hosts))
		for _, h := range hosts {
			if lh := strings.ToLower(strings.TrimSpace(h)); lh != "" {
				f.allowedHosts[lh] = struct{}{}
			}
		}
	}
}

// WithAllowHTTPForTest allows http:// scheme strictly for local httptest servers.
func WithAllowHTTPForTest(allow bool) FetcherOption {
	return func(f *Fetcher) { f.allowHTTPTest = allow }
}

// WithClock injects a deterministic clock.
func WithClock(nowFn func() time.Time) FetcherOption {
	return func(f *Fetcher) {
		if nowFn != nil {
			f.nowFn = nowFn
		}
	}
}

// Fetcher anonymously fetches and deterministically merges LiteLLM + OpenRouter pricing catalogs.
type Fetcher struct {
	liteLLMURL    string
	openRouterURL string
	allowedHosts  map[string]struct{}
	allowHTTPTest bool
	client        *http.Client
	nowFn         func() time.Time
}

// NewFetcher constructs a public pricing catalog fetcher enforcing allowlisted HTTPS redirects
// (<= 3 hops), 16 MiB + 1 byte decompressed overflow detection, and >= 10 valid models integrity gate.
func NewFetcher(opts ...FetcherOption) *Fetcher {
	f := &Fetcher{
		liteLLMURL:    DefaultLiteLLMURL,
		openRouterURL: DefaultOpenRouterURL,
		allowedHosts: map[string]struct{}{
			"raw.githubusercontent.com": {},
			"openrouter.ai":             {},
		},
		nowFn: time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(f)
		}
	}
	if f.client == nil {
		f.client = &http.Client{
			Timeout: defaultHTTPTimeout,
		}
	}
	// Clone client with enforced redirect policy so injected clients also respect redirect guards.
	base := *f.client
	base.CheckRedirect = f.checkRedirect
	f.client = &base
	return f
}

func (f *Fetcher) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirectHops {
		return fmt.Errorf("redirect limit exceeded (> %d hops)", maxRedirectHops)
	}
	if req == nil || req.URL == nil {
		return errors.New("invalid redirect target")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "https" && !(f.allowHTTPTest && scheme == "http") {
		return fmt.Errorf("disallowed redirect scheme %q", scheme)
	}
	host := strings.ToLower(strings.TrimSpace(req.URL.Hostname()))
	if _, ok := f.allowedHosts[host]; !ok {
		return fmt.Errorf("disallowed redirect host")
	}
	return nil
}

// Fetch downloads and deterministically merges LiteLLM and OpenRouter pricing sources.
// If one source fails, the surviving source succeeds if >= 10 valid models are present.
func (f *Fetcher) Fetch(ctx context.Context) (domainpricing.Catalog, error) {
	if f == nil {
		return domainpricing.Catalog{}, errors.New("pricing fetcher unavailable")
	}
	merged := make(map[string]domainpricing.ModelPrice)
	canonicalIDs := make(map[string]struct{})
	var sources []string
	var errs []string

	// 1. OpenRouter first as broad baseline; LiteLLM overlays richer cache/long-context fields deterministically.
	if f.openRouterURL != "" {
		raw, err := f.fetchBounded(ctx, f.openRouterURL)
		if err != nil {
			errs = append(errs, "openrouter:"+err.Error())
		} else if parsed, canon, pErr := parseOpenRouterCatalog(raw); pErr != nil {
			errs = append(errs, "openrouter:"+pErr.Error())
		} else if len(canon) > 0 {
			for k, v := range parsed {
				merged[k] = v
			}
			for id := range canon {
				canonicalIDs[id] = struct{}{}
			}
			sources = append(sources, "openrouter")
		}
	}

	if f.liteLLMURL != "" {
		raw, err := f.fetchBounded(ctx, f.liteLLMURL)
		if err != nil {
			errs = append(errs, "litellm:"+err.Error())
		} else if parsed, pErr := parseLiteLLMCatalog(raw); pErr != nil {
			errs = append(errs, "litellm:"+pErr.Error())
		} else if len(parsed) > 0 {
			// Deterministic sorted merge order.
			keys := make([]string, 0, len(parsed))
			for k := range parsed {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				v := parsed[k]
				if prev, ok := merged[k]; ok && v.ContextWindow == 0 && prev.ContextWindow > 0 {
					v.ContextWindow = prev.ContextWindow
				}
				merged[k] = v
				canonicalIDs[k] = struct{}{}
			}
			sources = append(sources, "litellm")
		}
	}

	if len(canonicalIDs) < pricingCatalogMinModels {
		if len(errs) > 0 {
			return domainpricing.Catalog{}, fmt.Errorf("pricing catalog fetch failed (%d valid models < %d)", len(canonicalIDs), pricingCatalogMinModels)
		}
		return domainpricing.Catalog{}, fmt.Errorf("pricing catalog integrity gate failed: %d valid models < %d", len(canonicalIDs), pricingCatalogMinModels)
	}

	sort.Strings(sources)
	return domainpricing.Catalog{
		SchemaVersion: 1,
		UpdatedAtUnix: f.nowFn().UTC().Unix(),
		Source:        strings.Join(sources, "+"),
		Models:        merged,
	}, nil
}

func (f *Fetcher) fetchBounded(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("invalid_request")
	}
	if req.URL == nil {
		return nil, errors.New("invalid_request")
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme != "https" && !(f.allowHTTPTest && scheme == "http") {
		return nil, errors.New("disallowed_scheme")
	}
	host := strings.ToLower(strings.TrimSpace(req.URL.Hostname()))
	if _, ok := f.allowedHosts[host]; !ok {
		return nil, errors.New("disallowed_host")
	}
	req.Header.Set("User-Agent", "agent-hud-pricing-sync/2")
	req.Header.Set("Accept", "application/json")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, errors.New("http_error")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http_status_%d", resp.StatusCode)
	}

	// Read 16 MiB + 1 bytes to accurately detect decompressed body overflow.
	limited := io.LimitReader(resp.Body, maxCatalogBodyBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, errors.New("read_error")
	}
	if len(raw) > maxCatalogBodyBytes {
		return nil, errors.New("body_exceeds_16mib")
	}
	return raw, nil
}

type liteLLMEntry struct {
	InputCostPerToken                       *float64 `json:"input_cost_per_token"`
	OutputCostPerToken                      *float64 `json:"output_cost_per_token"`
	CacheReadInputTokenCost                 *float64 `json:"cache_read_input_token_cost"`
	CacheCreationInputTokenCost             *float64 `json:"cache_creation_input_token_cost"`
	CacheCreationInputTokenCostAbove1Hr     *float64 `json:"cache_creation_input_token_cost_above_1hr"`
	InputCostPerTokenAbove200k              *float64 `json:"input_cost_per_token_above_200k_tokens"`
	OutputCostPerTokenAbove200k             *float64 `json:"output_cost_per_token_above_200k_tokens"`
	CacheReadInputTokenCostAbove200k        *float64 `json:"cache_read_input_token_cost_above_200k_tokens"`
	CacheCreationInputTokenCostAbove200k    *float64 `json:"cache_creation_input_token_cost_above_200k_tokens"`
	MaxInputTokens                          int64    `json:"max_input_tokens"`
	MaxTokens                               int64    `json:"max_tokens"`
	MaxOutputTokens                         int64    `json:"max_output_tokens"`
}

func parseLiteLLMCatalog(raw []byte) (map[string]domainpricing.ModelPrice, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, errors.New("invalid_json")
	}
	out := make(map[string]domainpricing.ModelPrice, len(doc))
	for k, v := range doc {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" || key == "sample_spec" {
			continue
		}
		var ent liteLLMEntry
		if json.Unmarshal(v, &ent) != nil {
			continue
		}
		// Require at least input & output price fields present (explicit 0 is valid!).
		if ent.InputCostPerToken == nil || ent.OutputCostPerToken == nil {
			continue
		}
		in1M, ok1 := perTokenToPer1M(*ent.InputCostPerToken)
		out1M, ok2 := perTokenToPer1M(*ent.OutputCostPerToken)
		if !ok1 || !ok2 {
			continue
		}
		mp := domainpricing.ModelPrice{
			InputPer1M:      in1M,
			OutputPer1M:     out1M,
			ContextWindow:   ent.MaxInputTokens,
			MaxOutputTokens: ent.MaxOutputTokens,
		}
		if mp.ContextWindow <= 0 && ent.MaxTokens > 0 {
			mp.ContextWindow = ent.MaxTokens
		}
		if ent.CacheReadInputTokenCost != nil {
			if v1M, ok := perTokenToPer1M(*ent.CacheReadInputTokenCost); ok {
				mp.CacheReadPer1M = v1M
			} else {
				continue
			}
		}
		if ent.CacheCreationInputTokenCost != nil {
			if v1M, ok := perTokenToPer1M(*ent.CacheCreationInputTokenCost); ok {
				mp.CacheWrite5mPer1M = v1M
			} else {
				continue
			}
		}
		if ent.CacheCreationInputTokenCostAbove1Hr != nil {
			if v1M, ok := perTokenToPer1M(*ent.CacheCreationInputTokenCostAbove1Hr); ok {
				mp.CacheWrite1hPer1M = v1M
			} else {
				continue
			}
		} else if mp.CacheWrite5mPer1M > 0 {
			mp.CacheWrite1hPer1M = mp.CacheWrite5mPer1M
		}
		if ent.InputCostPerTokenAbove200k != nil {
			if v1M, ok := perTokenToPer1M(*ent.InputCostPerTokenAbove200k); ok {
				mp.LongContextThreshold = 200_000
				mp.LongContextInputPer1M = v1M
			} else {
				continue
			}
		}
		if ent.OutputCostPerTokenAbove200k != nil {
			if v1M, ok := perTokenToPer1M(*ent.OutputCostPerTokenAbove200k); ok {
				mp.LongContextThreshold = 200_000
				mp.LongContextOutputPer1M = v1M
			} else {
				continue
			}
		}
		if ent.CacheReadInputTokenCostAbove200k != nil {
			if v1M, ok := perTokenToPer1M(*ent.CacheReadInputTokenCostAbove200k); ok {
				mp.LongContextCacheReadPer1M = v1M
			} else {
				continue
			}
		}
		if ent.CacheCreationInputTokenCostAbove200k != nil {
			if v1M, ok := perTokenToPer1M(*ent.CacheCreationInputTokenCostAbove200k); ok {
				mp.LongContextCacheWrite5mPer1M = v1M
			} else {
				continue
			}
		}
		if !mp.IsValid() {
			continue
		}
		out[key] = mp
	}
	return out, nil
}

type openRouterResponse struct {
	Data []struct {
		ID            string `json:"id"`
		ContextLength int64  `json:"context_length"`
		Pricing       struct {
			Prompt          string `json:"prompt"`
			Completion      string `json:"completion"`
			InputCacheRead  string `json:"input_cache_read"`
			InputCacheWrite string `json:"input_cache_write"`
		} `json:"pricing"`
	} `json:"data"`
}

func parseOpenRouterCatalog(raw []byte) (map[string]domainpricing.ModelPrice, map[string]struct{}, error) {
	var doc openRouterResponse
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, errors.New("invalid_json")
	}
	out := make(map[string]domainpricing.ModelPrice, len(doc.Data))
	canonical := make(map[string]struct{}, len(doc.Data))
	for _, item := range doc.Data {
		id := strings.ToLower(strings.TrimSpace(item.ID))
		if id == "" || item.Pricing.Prompt == "" || item.Pricing.Completion == "" {
			continue
		}
		in1M, ok1 := parseStrPerTokenToPer1M(item.Pricing.Prompt)
		out1M, ok2 := parseStrPerTokenToPer1M(item.Pricing.Completion)
		if !ok1 || !ok2 {
			continue
		}
		mp := domainpricing.ModelPrice{
			InputPer1M:    in1M,
			OutputPer1M:   out1M,
			ContextWindow: item.ContextLength,
		}
		if item.Pricing.InputCacheRead != "" {
			if v, ok := parseStrPerTokenToPer1M(item.Pricing.InputCacheRead); ok {
				mp.CacheReadPer1M = v
			} else {
				continue
			}
		}
		if item.Pricing.InputCacheWrite != "" {
			if v, ok := parseStrPerTokenToPer1M(item.Pricing.InputCacheWrite); ok {
				mp.CacheWrite5mPer1M = v
				mp.CacheWrite1hPer1M = v
			} else {
				continue
			}
		}
		if !mp.IsValid() {
			continue
		}
		out[id] = mp
		canonical[id] = struct{}{}
		// Also register bare suffix (e.g. "gpt-5.4" from "openai/gpt-5.4") if not already present.
		if idx := strings.LastIndex(id, "/"); idx >= 0 && idx+1 < len(id) {
			bare := id[idx+1:]
			if _, exists := out[bare]; !exists {
				out[bare] = mp
			}
		}
	}
	return out, canonical, nil
}

func perTokenToPer1M(perToken float64) (float64, bool) {
	if math.IsNaN(perToken) || math.IsInf(perToken, 0) || perToken < 0 {
		return 0, false
	}
	v := perToken * 1_000_000.0
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100_000 {
		return 0, false
	}
	return v, true
}

func parseStrPerTokenToPer1M(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return perTokenToPer1M(f)
}

var _ port.PricingCatalogFetcher = (*Fetcher)(nil)
