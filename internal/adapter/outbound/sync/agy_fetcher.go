package sync

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	agySyncTotalBudget = 45 * time.Second
	agyAuthCheckBudget = 5 * time.Second
	agyMaxStdoutBytes  = 256 << 10 // 256 KiB
	agyMaxStderrBytes  = 16 << 10  // 16 KiB
)

var reAgyEmail = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// AgyOption configures AgyQuotaFetcher.
type AgyOption func(*AgyQuotaFetcher)

// WithAgyBinary overrides the agy CLI executable path.
func WithAgyBinary(binPath string) AgyOption {
	return func(f *AgyQuotaFetcher) { f.binPath = binPath }
}

// WithCacheDir sets the cache root where .stub-* directories are created temporarily.
func WithCacheDir(cacheDir string) AgyOption {
	return func(f *AgyQuotaFetcher) { f.cacheDir = cacheDir }
}

// WithEnv injects environment variables for child agy executions.
func WithEnv(env map[string]string) AgyOption {
	return func(f *AgyQuotaFetcher) { f.env = env }
}

// WithAuthTimeout overrides the pre/post login --status timeout (default 5s).
func WithAuthTimeout(d time.Duration) AgyOption {
	return func(f *AgyQuotaFetcher) {
		if d > 0 {
			f.authTimeout = d
		}
	}
}

// WithTotalBudget overrides the overall Agy sync timeout (default 45s).
func WithTotalBudget(d time.Duration) AgyOption {
	return func(f *AgyQuotaFetcher) {
		if d > 0 {
			f.totalBudget = d
		}
	}
}

// AgyQuotaFetcher queries authoritative subscription quota usage via official non-interactive
// agy CLI commands with pre/post 5s login --status verification, popup-prevention stubs, and
// strict stderr non-echo redaction.
type AgyQuotaFetcher struct {
	binPath     string
	cacheDir    string
	env         map[string]string
	authTimeout time.Duration
	totalBudget time.Duration
}

// NewAgyQuotaFetcher creates an AgyQuotaFetcher.
func NewAgyQuotaFetcher(opts ...AgyOption) *AgyQuotaFetcher {
	f := &AgyQuotaFetcher{
		authTimeout: agyAuthCheckBudget,
		totalBudget: agySyncTotalBudget,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(f)
		}
	}
	return f
}

func (f *AgyQuotaFetcher) resolveBinary() (string, bool) {
	if f == nil {
		return "", false
	}
	if strings.TrimSpace(f.binPath) != "" {
		if fi, err := os.Stat(f.binPath); err == nil && !fi.IsDir() {
			return f.binPath, true
		}
		return "", false
	}
	// Respect injected PATH when present in f.env.
	if f.env != nil {
		if p, ok := f.env["PATH"]; ok {
			if found := lookPathInEnv(p, "agy"); found != "" {
				return found, true
			}
			return "", false
		}
	}
	p, err := exec.LookPath("agy")
	if err != nil {
		return "", false
	}
	return p, true
}

func lookPathInEnv(pathVal, name string) string {
	for _, dir := range filepath.SplitList(pathVal) {
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, name)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand
		}
		if runtime.GOOS == "windows" {
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				candExt := cand + ext
				if fi, err := os.Stat(candExt); err == nil && !fi.IsDir() {
					return candExt
				}
			}
		}
	}
	return ""
}

// IsInstalled reports whether the agy CLI binary is available.
func (f *AgyQuotaFetcher) IsInstalled() bool {
	_, ok := f.resolveBinary()
	return ok
}

// FetchAgyQuota performs pre-auth check -> agy usage --json -> post-auth check within totalBudget.
// Raw stderr and raw email addresses are NEVER returned or logged.
func (f *AgyQuotaFetcher) FetchAgyQuota(ctx context.Context, expectedScope string, now time.Time) (port.QuotaFetchResult, error) {
	bin, ok := f.resolveBinary()
	if !ok {
		return port.QuotaFetchResult{Reason: "agy_not_installed"}, errors.New("agy_not_installed")
	}
	if now.IsZero() {
		now = time.Now()
	}

	budgetCtx, cancel := context.WithTimeout(ctx, f.totalBudget)
	defer cancel()

	stubDir, cleanupStub := f.createNoOpBrowserStubDir()
	defer cleanupStub()
	childEnv := f.buildChildEnv(stubDir)

	// 1. Pre-check: agy login --status (5s timeout)
	preScope, reason, err := f.checkLoginScope(budgetCtx, bin, childEnv)
	if err != nil {
		return port.QuotaFetchResult{Reason: reason}, errors.New(reason)
	}
	if expectedScope != "" && expectedScope != "agy" && expectedScope != preScope {
		return port.QuotaFetchResult{ScopeLabel: "agy-***", Reason: "scope_mismatch"}, errors.New("scope_mismatch")
	}

	// 2. Fetch: agy usage --json (remaining budget)
	usageOut, timedOut, uErr := runBoundedCmd(budgetCtx, bin, []string{"usage", "--json"}, childEnv)
	if uErr != nil {
		r := "fetch_failed"
		if timedOut {
			r = "fetch_timeout"
		}
		return port.QuotaFetchResult{ScopeKey: preScope, ScopeLabel: "agy-***", Reason: r}, errors.New(r)
	}
	buckets, pErr := parseAgyUsageJSON(usageOut, now)
	if pErr != nil {
		return port.QuotaFetchResult{ScopeKey: preScope, ScopeLabel: "agy-***", Reason: "fetch_failed"}, errors.New("fetch_failed")
	}

	// 3. Post-check: agy login --status (5s timeout)
	postScope, postReason, postErr := f.checkLoginScope(budgetCtx, bin, childEnv)
	if postErr != nil {
		return port.QuotaFetchResult{ScopeKey: preScope, ScopeLabel: "agy-***", Reason: postReason}, errors.New(postReason)
	}
	if postScope != preScope {
		return port.QuotaFetchResult{ScopeLabel: "agy-***", Reason: "account_switched"}, errors.New("account_switched")
	}

	return port.QuotaFetchResult{
		ScopeKey:       preScope,
		ScopeLabel:     "agy-***",
		Buckets:        buckets,
		ObservedAtUnix: now.UTC().Unix(),
	}, nil
}

func (f *AgyQuotaFetcher) checkLoginScope(parent context.Context, bin string, childEnv []string) (scopeKey string, reason string, err error) {
	authCtx, cancel := context.WithTimeout(parent, f.authTimeout)
	defer cancel()

	stdout, timedOut, runErr := runBoundedCmd(authCtx, bin, []string{"login", "--status"}, childEnv)
	if timedOut {
		return "", "auth_check_timeout", errors.New("auth_check_timeout")
	}
	if runErr != nil {
		return "", "not_signed_in", errors.New("not_signed_in")
	}
	email := reAgyEmail.FindString(string(stdout))
	if email == "" {
		return "", "identity_unverified", errors.New("identity_unverified")
	}
	norm := strings.ToLower(strings.TrimSpace(email))
	sum := sha256.Sum256([]byte(norm))
	return "agy-" + hex.EncodeToString(sum[:])[:12], "", nil
}

func (f *AgyQuotaFetcher) createNoOpBrowserStubDir() (string, func()) {
	baseDir := filepath.Join(f.cacheDir, syncStateSubdir)
	if f.cacheDir == "" {
		baseDir = os.TempDir()
	}
	_ = os.MkdirAll(baseDir, 0o700)
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	stubDir := filepath.Join(baseDir, ".stub-"+hex.EncodeToString(rnd[:]))
	if err := os.MkdirAll(stubDir, 0o700); err != nil {
		return "", func() {}
	}
	if runtime.GOOS != "windows" {
		noop := []byte("#!/bin/sh\nexit 0\n")
		_ = os.WriteFile(filepath.Join(stubDir, "open"), noop, 0o700)     //nolint:gosec // G306: executable PATH stub inside 0700 temp directory
		_ = os.WriteFile(filepath.Join(stubDir, "xdg-open"), noop, 0o700) //nolint:gosec // G306: executable PATH stub inside 0700 temp directory
	}
	return stubDir, func() { _ = os.RemoveAll(stubDir) }
}

func (f *AgyQuotaFetcher) buildChildEnv(stubDir string) []string {
	envMap := make(map[string]string)
	if f.env != nil {
		for k, v := range f.env {
			envMap[k] = v
		}
	} else {
		for _, kv := range os.Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok {
				envMap[k] = v
			}
		}
	}
	envMap["BROWSER"] = "false"
	envMap["AGY_CLI_DISABLE_AUTO_UPDATE"] = "true"
	if stubDir != "" {
		if cur := envMap["PATH"]; cur != "" {
			envMap["PATH"] = stubDir + string(os.PathListSeparator) + cur
		} else {
			envMap["PATH"] = stubDir
		}
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}

type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func runBoundedCmd(ctx context.Context, bin string, args []string, env []string) (stdout []byte, timedOut bool, err error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	var outBuf boundedBuffer
	outBuf.max = agyMaxStdoutBytes
	var errBuf boundedBuffer
	errBuf.max = agyMaxStderrBytes
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf // Captured and discarded; NEVER echoed to callers!

	runErr := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, true, context.DeadlineExceeded
	}
	if runErr != nil {
		return outBuf.buf.Bytes(), false, runErr
	}
	return outBuf.buf.Bytes(), false, nil
}

type agyUsageResponse struct {
	Status  string `json:"status"`
	Command *struct {
		Data *struct {
			Groups []agyUsageGroup `json:"groups"`
		} `json:"data"`
	} `json:"command"`
	Groups  []agyUsageGroup  `json:"groups"`
	Buckets []agyUsageBucket `json:"buckets"`
}

type agyUsageGroup struct {
	ID      string           `json:"id"`
	Label   string           `json:"label"`
	Buckets []agyUsageBucket `json:"buckets"`
}

type agyUsageBucket struct {
	ID                string          `json:"id"`
	Label             string          `json:"label"`
	RemainingFraction *float64        `json:"remaining_fraction"`
	UsedPercentage    *float64        `json:"used_percentage"`
	ResetTime         json.RawMessage `json:"reset_time"`
	ResetAt           json.RawMessage `json:"reset_at"`
	ResetInSec        int64           `json:"reset_in_sec"`
	ResetInSeconds    int64           `json:"reset_in_seconds"`
	LeftText          string          `json:"left_text"`
	Disabled          bool            `json:"disabled"`
}

func parseAgyUsageJSON(raw []byte, now time.Time) ([]hud.QuotaBucket, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty_usage_json")
	}
	var resp agyUsageResponse
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, err
	}
	if resp.Status != "" && !strings.EqualFold(resp.Status, "SUCCESS") {
		return nil, fmt.Errorf("usage status %q", resp.Status)
	}

	var allRaw []agyUsageBucket
	if resp.Command != nil && resp.Command.Data != nil {
		for _, g := range resp.Command.Data.Groups {
			allRaw = append(allRaw, g.Buckets...)
		}
	}
	for _, g := range resp.Groups {
		allRaw = append(allRaw, g.Buckets...)
	}
	allRaw = append(allRaw, resp.Buckets...)

	nowUnix := now.UTC().Unix()
	out := make([]hud.QuotaBucket, 0, len(allRaw))
	for _, b := range allRaw {
		if b.Disabled {
			continue
		}
		id := normalizeAgyQuotaID(strings.TrimSpace(b.ID))
		if id == "" {
			id = normalizeAgyQuotaID(strings.TrimSpace(b.Label))
		}
		if id == "" {
			continue
		}
		var pct float64
		var hasPct bool
		if b.RemainingFraction != nil && !math.IsNaN(*b.RemainingFraction) && !math.IsInf(*b.RemainingFraction, 0) {
			pct = clampAgyPct((1.0 - *b.RemainingFraction) * 100.0)
			hasPct = true
		} else if b.UsedPercentage != nil && !math.IsNaN(*b.UsedPercentage) && !math.IsInf(*b.UsedPercentage, 0) {
			pct = clampAgyPct(*b.UsedPercentage)
			hasPct = true
		}
		leftText := strings.TrimSpace(b.LeftText)
		if !hasPct && leftText == "" {
			continue
		}

		resetAt := parseAgyFlexibleUnix(b.ResetTime)
		if resetAt == 0 {
			resetAt = parseAgyFlexibleUnix(b.ResetAt)
		}
		resetSec := b.ResetInSeconds
		if resetSec <= 0 {
			resetSec = b.ResetInSec
		}
		resetSource := ""
		if resetAt > 0 {
			resetSource = "absolute"
			if resetSec <= 0 && resetAt > nowUnix {
				resetSec = resetAt - nowUnix
			}
		} else if resetSec > 0 {
			resetSource = "relative"
		}

		label := strings.TrimSpace(b.Label)
		if label == "" {
			label = id
		}
		out = append(out, hud.QuotaBucket{
			ID:    id,
			Label: label,
			Ratio: hud.MetricRatio{
				UsedPct:  pct,
				HasPct:   hasPct,
				LeftText: leftText,
			},
			ResetInSec:    resetSec,
			ResetAtUnix:   resetAt,
			Authoritative: true,
			ResetSource:   resetSource,
		})
	}
	return out, nil
}

func parseAgyFlexibleUnix(raw json.RawMessage) int64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	var num float64
	if json.Unmarshal(raw, &num) == nil && num > 0 {
		sec := int64(num)
		if sec > 1_000_000_000_000 {
			sec /= 1000
		}
		return sec
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		str = strings.TrimSpace(str)
		if ts, err := time.Parse(time.RFC3339Nano, str); err == nil {
			return ts.Unix()
		}
		if ts, err := time.Parse(time.RFC3339, str); err == nil {
			return ts.Unix()
		}
		if v, err := strconv.ParseInt(str, 10, 64); err == nil && v > 0 {
			if v > 1_000_000_000_000 {
				v /= 1000
			}
			return v
		}
	}
	return 0
}

func normalizeAgyQuotaID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "_", "-")
	switch s {
	case "five-hour", "5hour", "5-hour":
		return "5h"
	case "seven-day", "7day", "7-day", "weekly":
		return "7d"
	default:
		return s
	}
}

func clampAgyPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*10) / 10
}

var _ port.QuotaUsageFetcher = (*AgyQuotaFetcher)(nil)
