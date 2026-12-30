package agydb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	agyDBCacheBucket        = "agydb"
	agyDBCacheSchemaVersion = 2
	stepTypePlanner         = 15
	stepTypeCheckpoint      = 23
	stepStatusPending       = 0
	stepStatusDone          = 3
)

// Option configures an agydb.Collector instance.
type Option func(*Collector)

// WithEnv binds an explicit environment map for AgyCLIConfigDir resolution.
func WithEnv(env map[string]string) Option {
	return func(c *Collector) {
		if env != nil {
			cp := make(map[string]string, len(env))
			for k, v := range env {
				cp[k] = v
			}
			c.env = cp
		}
	}
}

// WithCLIDirOverride overrides the Antigravity CLI config directory (primarily for tests).
func WithCLIDirOverride(dir string) Option {
	return func(c *Collector) {
		c.cliDirOverride = dir
	}
}

// WithBudgetFactory overrides OperationBudget construction (primarily for tests).
func WithBudgetFactory(fn func(ctx context.Context) *OperationBudget) Option {
	return func(c *Collector) {
		c.budgetFactory = fn
	}
}

// Collector reads Antigravity CLI conversations/<convId>.db strictly read-only with zero mutations,
// shared OperationBudget, bounded cache reads, and conditional locked-entry cache publication.
type Collector struct {
	readStore          port.CacheStore
	commitStore        port.LockedCacheStore
	env                map[string]string
	cliDirOverride     string
	budgetFactory      func(ctx context.Context) *OperationBudget
	lastBTreePagesRead atomic.Int64
}

var (
	_ port.Collector                = (*Collector)(nil)
	_ port.StatusCollector          = (*Collector)(nil)
	_ port.CacheScopedCollector     = (*Collector)(nil)
	_ port.ChangeSignatureCollector = (*Collector)(nil)
	_ port.DomainKeyCollector       = (*Collector)(nil)
	_ port.ScopedBudgetCollector    = (*Collector)(nil)
)

// NewCollector constructs an agydb.Collector backed by cache (retaining its LockedCacheStore
// handle across WithCacheStore cloning so staged commits persist under WithEntryLock("agydb", ...)).
func NewCollector(cache port.CacheStore, opts ...Option) *Collector {
	c := &Collector{
		readStore: cache,
	}
	if ls, ok := cache.(port.LockedCacheStore); ok {
		c.commitStore = ls
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Name returns the collector identifier.
func (c *Collector) Name() string { return "agydb" }

// RequiredBy returns the HUD capabilities served by this collector.
func (c *Collector) RequiredBy() []string {
	return []string{"context", "tokens", "speed", "model"}
}

// LastBTreePagesRead returns the B-tree page count read by the most recent CollectWithStatus call
// (0 on verified cache hit).
func (c *Collector) LastBTreePagesRead() int {
	if c == nil {
		return 0
	}
	return int(c.lastBTreePagesRead.Load())
}

// WithCacheStore returns a request-scoped clone reading/staging through store while preserving
// the underlying commitStore for locked monotonic publication.
func (c *Collector) WithCacheStore(store port.CacheStore) port.Collector {
	if c == nil {
		return nil
	}
	cp := &Collector{
		readStore:      store,
		commitStore:    c.commitStore,
		env:            c.env,
		cliDirOverride: c.cliDirOverride,
		budgetFactory:  c.budgetFactory,
	}
	if cp.commitStore == nil {
		if ls, ok := store.(port.LockedCacheStore); ok {
			cp.commitStore = ls
		}
	}
	return cp
}

// WithOperationBudget binds a shared request-level OperationBudget onto ctx if one is not already present.
func (c *Collector) WithOperationBudget(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := BudgetFromContext(ctx); ok {
		return ctx
	}
	return WithBudget(ctx, c.newBudget(ctx))
}

func (c *Collector) newBudget(ctx context.Context) *OperationBudget {
	if c != nil && c.budgetFactory != nil {
		if b := c.budgetFactory(ctx); b != nil {
			return b
		}
	}
	return NewOperationBudget(ctx)
}

func (c *Collector) budgetFor(ctx context.Context) *OperationBudget {
	if b, ok := BudgetFromContext(ctx); ok {
		return b
	}
	return c.newBudget(ctx)
}

func (c *Collector) resolveTarget(state *hud.CanonicalState) (cliDir, convRoot, convID string, ok bool) {
	if c == nil || state == nil || !strings.EqualFold(strings.TrimSpace(state.HostID), "agy") {
		return "", "", "", false
	}
	convID = strings.TrimSpace(state.Workspace.ConversationID)
	if convID == "" {
		convID = strings.TrimSpace(state.Workspace.SessionID)
	}
	if err := ValidateConvID(convID); err != nil {
		return "", "", "", false
	}
	if c.cliDirOverride != "" {
		cliDir = filepath.Clean(c.cliDirOverride)
	} else {
		cliDir = paths.AgyCLIConfigDir(c.env)
	}
	if cliDir == "" || !filepath.IsAbs(cliDir) {
		return "", "", "", false
	}
	rawConv := filepath.Join(cliDir, "conversations")
	if canon, err := paths.ResolveCanonicalTarget(rawConv); err == nil && canon != "" {
		convRoot = canon
	} else {
		convRoot = filepath.Clean(rawConv)
	}
	return cliDir, convRoot, convID, true
}

func agyDBCacheKey(canonicalConvRoot, convID string) string {
	sum := sha256.Sum256([]byte(canonicalConvRoot + "\x00" + convID))
	return hex.EncodeToString(sum[:16])
}

// SWRDomainKey isolates SWR cache slots by canonical (convRoot, convID) rather than CWD.
func (c *Collector) SWRDomainKey(state *hud.CanonicalState) string {
	_, convRoot, convID, ok := c.resolveTarget(state)
	if !ok {
		return ""
	}
	return agyDBCacheKey(convRoot, convID)
}

// ChangeSignature performs a fast budget-bound change probe for SWR invalidation.
func (c *Collector) ChangeSignature(ctx context.Context, state *hud.CanonicalState) port.ChangeSignatureResult {
	cliDir, _, convID, ok := c.resolveTarget(state)
	if !ok {
		return port.ChangeSignatureResult{Status: port.ChangeSigAbsent}
	}
	return FastChangeSignature(c.budgetFor(ctx), cliDir, convID)
}

// Collect implements port.Collector by delegating to CollectWithStatus.
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	_, err := c.CollectWithStatus(ctx, state)
	return err
}

// cachedAgyDBSnapshot stores strictly numeric and sanitized telemetry (ZERO summary or error plaintext).
type cachedAgyDBSnapshot struct {
	SchemaVersion int                `json:"schemaVersion"`
	Identity      DBVersionIdentity  `json:"identity"`
	Telemetry     hud.AgyDBTelemetry `json:"telemetry"`
}

// CollectWithStatus executes bounded cache lookup (skipping all B-tree pages on verified EqualForCache
// hit) and deterministic streaming full scan on miss or unverifiable identity.
func (c *Collector) CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (port.CollectStatus, error) {
	c.lastBTreePagesRead.Store(0)
	cliDir, convRoot, convID, ok := c.resolveTarget(state)
	if !ok {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	budget := c.budgetFor(ctx)
	if err := budget.Check(); err != nil {
		state.AgyDB = &hud.AgyDBTelemetry{Available: false, DBReadFailed: true}
		if errors.Is(err, context.Canceled) {
			return port.CollectStatusCanceled, err
		}
		return port.CollectStatusFailedOrTimeout, err
	}

	key := agyDBCacheKey(convRoot, convID)

	// Step 1: Read version identity (charges budget, verifies pinned dirs & no non-empty -journal).
	id, err := ReadFileVersionTag(budget, cliDir, convID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.CollectStatusEmptyOrUnsupported, nil
		}
		state.AgyDB = &hud.AgyDBTelemetry{Available: false, DBReadFailed: true}
		if errors.Is(err, context.Canceled) {
			return port.CollectStatusCanceled, err
		}
		return port.CollectStatusFailedOrTimeout, err
	}

	// Step 2: Bounded cache lookup (only when EqualForCache is possible: <=16 MiB & StableFileID).
	if id.ScanConsistent && id.StableFileID && id.HasContentDigest {
		if cached, hit := c.tryReadBoundedCache(budget, key, id); hit {
			c.lastBTreePagesRead.Store(0)
			cached.ScanChangeSig = id.SignatureString()
			state.AgyDB = cached
			return port.CollectStatusOK, nil
		}
		if err := budget.Check(); err != nil {
			state.AgyDB = &hud.AgyDBTelemetry{Available: false, DBReadFailed: true}
			if errors.Is(err, context.Canceled) {
				return port.CollectStatusCanceled, err
			}
			return port.CollectStatusFailedOrTimeout, err
		}
	}

	// Step 3: Deterministic bounded streaming full scan inside attempt-local sink.
	summary, sinkAny, err := ScanDatabase(budget, cliDir, convID, func() ScanSink {
		return &agyTelemetrySink{budget: budget}
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.CollectStatusEmptyOrUnsupported, nil
		}
		state.AgyDB = &hud.AgyDBTelemetry{Available: false, DBReadFailed: true}
		if errors.Is(err, context.Canceled) {
			return port.CollectStatusCanceled, err
		}
		return port.CollectStatusFailedOrTimeout, err
	}
	c.lastBTreePagesRead.Store(int64(summary.BTreePagesRead))

	sink := sinkAny.(*agyTelemetrySink)
	tel, status := buildAgyDBTelemetry(summary, sink)
	state.AgyDB = tel

	// Step 4: Persist bounded numeric/sanitized snapshot when cacheable & writable.
	if tel != nil && tel.Available && summary.Identity.ScanConsistent && summary.Identity.StableFileID && summary.Identity.HasContentDigest {
		c.persistSnapshot(ctx, key, summary.Identity, *tel)
	}

	return status, nil
}

func (c *Collector) tryReadBoundedCache(budget *OperationBudget, key string, liveID DBVersionIdentity) (*hud.AgyDBTelemetry, bool) {
	if c.readStore == nil {
		return nil, false
	}
	bs, ok := c.readStore.(port.BoundedCacheStore)
	if !ok {
		// Fail-closed: never perform unbounded cache Read.
		return nil, false
	}
	effCap := budget.EffectiveCacheReadCap(MaxCacheEntryBytes)
	if effCap <= 0 {
		return nil, false
	}
	res := bs.ReadBounded(agyDBCacheBucket, key, effCap)
	// Charge both success and failure IO/allocations against OperationBudget.
	if res.BytesRead > 0 {
		_ = budget.ChargeRead(res.BytesRead)
	}
	if res.AllocBytes > 0 {
		_ = budget.ChargeAlloc(res.AllocBytes)
	}
	if !res.Found || res.Oversized || len(res.Data) == 0 {
		return nil, false
	}
	var snap cachedAgyDBSnapshot
	if err := json.Unmarshal(res.Data, &snap); err != nil {
		return nil, false
	}
	if snap.SchemaVersion != agyDBCacheSchemaVersion || !snap.Identity.EqualForCache(liveID) {
		return nil, false
	}
	return hud.CloneAgyDBTelemetry(&snap.Telemetry), true
}

func isReadOnlyCacheStore(store port.CacheStore) bool {
	if store == nil {
		return true
	}
	if ro, ok := store.(port.ReadOnlyCacheStore); ok && ro.IsReadOnly() {
		return true
	}
	return false
}

func (c *Collector) persistSnapshot(ctx context.Context, key string, identity DBVersionIdentity, tel hud.AgyDBTelemetry) {
	if isReadOnlyCacheStore(c.readStore) {
		return
	}
	sanitized := *hud.CloneAgyDBTelemetry(&tel)
	sanitized.ScanChangeSig = "" // computed dynamically from verified identity
	snap := cachedAgyDBSnapshot{
		SchemaVersion: agyDBCacheSchemaVersion,
		Identity:      identity,
		Telemetry:     sanitized,
	}
	encoded, err := json.Marshal(snap)
	if err != nil || int64(len(encoded)) > MaxCacheEntryBytes {
		return
	}

	commitFn := func(commitCtx context.Context) error {
		if commitCtx != nil && commitCtx.Err() != nil {
			return commitCtx.Err()
		}
		if c.commitStore == nil {
			if c.readStore != nil {
				return c.readStore.WriteAtomic(agyDBCacheBucket, key, encoded)
			}
			return nil
		}
		return c.commitStore.WithEntryLock(agyDBCacheBucket, key, func(locked port.CacheStore) error {
			if bs, ok := locked.(port.BoundedCacheStore); ok {
				res := bs.ReadBounded(agyDBCacheBucket, key, MaxCacheEntryBytes)
				if res.Found && !res.Oversized && len(res.Data) > 0 {
					var existing cachedAgyDBSnapshot
					if json.Unmarshal(res.Data, &existing) == nil && existing.SchemaVersion == agyDBCacheSchemaVersion {
						if isStrictlyNewerSnapshot(existing, snap) {
							return port.ErrStagedCommitConflict
						}
					}
				}
			}
			return locked.WriteAtomic(agyDBCacheBucket, key, encoded)
		})
	}

	if stager, ok := c.readStore.(port.ConditionalStagingCacheStore); ok {
		stager.StageConditional(agyDBCacheBucket, key, encoded, commitFn)
		return
	}
	_ = commitFn(ctx)
}

func isStrictlyNewerSnapshot(existing, candidate cachedAgyDBSnapshot) bool {
	if existing.Telemetry.PhysicalRowCount > candidate.Telemetry.PhysicalRowCount {
		return true
	}
	if existing.Telemetry.PhysicalRowCount == candidate.Telemetry.PhysicalRowCount &&
		existing.Telemetry.MaxSQLIdx > candidate.Telemetry.MaxSQLIdx {
		return true
	}
	if existing.Identity.HasWAL && candidate.Identity.HasWAL &&
		existing.Identity.WALSalt1 == candidate.Identity.WALSalt1 &&
		existing.Identity.WALSalt2 == candidate.Identity.WALSalt2 &&
		existing.Identity.MaxCommittedFrame > candidate.Identity.MaxCommittedFrame {
		return true
	}
	return false
}

type decodedGenEntry struct {
	idx int64
	gen *DecodedGenMetadata
}

type decodedStepEntry struct {
	idx        int64
	stepType   int64
	status     int64
	summaryEst int64
	validCkpt  bool
}

type agyTelemetrySink struct {
	budget           *OperationBudget
	physicalGenCount int64
	maxSQLIdx        int64
	hasSQLIdx        bool
	gens             []decodedGenEntry
	steps            []decodedStepEntry
}

func (s *agyTelemetrySink) OnGen(r GenMetadataRow) error {
	s.physicalGenCount++
	if !s.hasSQLIdx || r.Idx > s.maxSQLIdx {
		s.maxSQLIdx = r.Idx
		s.hasSQLIdx = true
	}
	// Row-level rejection: skip empty or >16 MiB oversized gen_metadata rows.
	if r.Oversized || len(r.Data) == 0 {
		return nil
	}
	dec, err := DecodeGenMetadataBlob(s.budget, r.Data)
	if err != nil {
		if errors.Is(err, ErrBudgetExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		// Malformed protobuf row -> row-level skip (fall back to earlier usable row).
		return nil
	}
	if dec == nil || !dec.HasChatModel {
		return nil
	}
	s.gens = append(s.gens, decodedGenEntry{idx: r.Idx, gen: dec})
	return nil
}

func (s *agyTelemetrySink) OnStep(r StepRow) error {
	ent := decodedStepEntry{
		idx:      r.Idx,
		stepType: r.StepType,
		status:   r.Status,
	}
	if r.StepType == stepTypeCheckpoint && (r.Status == stepStatusPending || r.Status == stepStatusDone) {
		ent.validCkpt = true
		if !r.Oversized && len(r.Payload) > 0 {
			nBytes, err := DecodeCheckpointPayloadBytes(s.budget, r.Payload)
			if err != nil {
				if errors.Is(err, ErrBudgetExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return err
				}
				// Row-level fallback on malformed <=16 MiB CHECKPOINT payload: byte length estimate.
				nBytes = int64(len(r.Payload))
			}
			if nBytes == 0 {
				nBytes = int64(len(r.Payload))
			}
			if nBytes > 0 {
				est := (nBytes + 2) / 3
				if est < 1 {
					est = 1
				}
				ent.summaryEst = est
			}
		}
	}
	s.steps = append(s.steps, ent)
	return nil
}

func buildAgyDBTelemetry(summary *ScanSummary, sink *agyTelemetrySink) (*hud.AgyDBTelemetry, port.CollectStatus) {
	if sink.physicalGenCount == 0 {
		return &hud.AgyDBTelemetry{
			Available:     false,
			DBReadFailed:  false,
			ScanChangeSig: summary.Identity.SignatureString(),
		}, port.CollectStatusEmptyOrUnsupported
	}
	if len(sink.gens) == 0 {
		// Non-empty gen_metadata with zero usable rows upgrades to DB-wide failure.
		return &hud.AgyDBTelemetry{
			Available:        false,
			DBReadFailed:     true,
			PhysicalRowCount: sink.physicalGenCount,
			MaxSQLIdx:        sink.maxSQLIdx,
		}, port.CollectStatusDegraded
	}

	sort.Slice(sink.gens, func(i, j int) bool { return sink.gens[i].idx < sink.gens[j].idx })
	sort.Slice(sink.steps, func(i, j int) bool { return sink.steps[i].idx < sink.steps[j].idx })

	tel := &hud.AgyDBTelemetry{
		Available:        true,
		ScanChangeSig:    summary.Identity.SignatureString(),
		PhysicalRowCount: sink.physicalGenCount,
		MaxSQLIdx:        sink.maxSQLIdx,
		UsableGenCount:   int64(len(sink.gens)),
	}

	// Track per-modelEnum limits for Orchestrator dual-role min(planner, executor).
	modelEnumLimits := make(map[int64]int64)
	var lastPlanEnum, lastExecEnum int64
	var latestGenStepIdx int64 = -1

	// Speed & TTFT independent accumulators.
	var hasThroughput bool
	var lastCurTokSec float64
	var avgOut int64
	var avgEffSec float64
	var avgSamples int
	var hasTTFT bool
	var lastTTFTMs int64

	var latestEntry decodedGenEntry
	for _, ent := range sink.gens {
		latestEntry = ent
		g := ent.gen

		if g.PlanModelEnum > 0 {
			lastPlanEnum = g.PlanModelEnum
		}
		if g.ExecModelEnum > 0 {
			lastExecEnum = g.ExecModelEnum
		}
		if g.ModelEnum > 0 && g.CtxMax > 0 {
			modelEnumLimits[g.ModelEnum] = g.CtxMax
		}
		if g.HasStepIndex && g.MaxStepIndex > latestGenStepIdx {
			latestGenStepIdx = g.MaxStepIndex
		}

		// Canceled rows are excluded from CumulativeReasoning, CurrentTokSec, TTFT, and SessionAvg.
		if !g.Canceled {
			if sum, ok := CheckedAddInt64(tel.CumulativeReasoning, g.ThinkingTokens); ok {
				tel.CumulativeReasoning = sum
			}
			if sum, ok := CheckedAddInt64(tel.CumulativeUncached, g.InputTokens); ok {
				tel.CumulativeUncached = sum
			}
			if sum, ok := CheckedAddInt64(tel.CumulativeCacheRead, g.CacheReadTokens); ok {
				tel.CumulativeCacheRead = sum
			}
			if sum, ok := CheckedAddInt64(tel.CumulativeCacheWrite, g.CacheWriteTokens); ok {
				tel.CumulativeCacheWrite = sum
			}
			if sum, ok := CheckedAddInt64(tel.CumulativeOutput, g.OutputTokens); ok {
				tel.CumulativeOutput = sum
			}

			// Independent TTFT evaluation (allows out == 0 TTFT-only rows!).
			if g.HasTTFT && g.TTFTValid && g.TTFTSec > 0 && g.TTFTSec <= 900.0 {
				hasTTFT = true
				lastTTFTMs = int64(math.Round(g.TTFTSec * 1000.0))
			}

			// Independent throughput evaluation with isBurst, isTailFlush, and RetryInfo guards.
			ttftSec := 0.0
			if g.HasTTFT && g.TTFTValid {
				ttftSec = g.TTFTSec
			}
			streamSec := 0.0
			if g.HasStream && g.StreamValid {
				streamSec = g.StreamSec
			}
			totalDur := ttftSec + streamSec
			if g.OutputTokens > 0 && totalDur > 0 && totalDur <= 900.0 {
				isBurst := ttftSec > streamSec && (streamSec < 0.5 || (streamSec > 0 && float64(g.OutputTokens)/streamSec > 400.0))
				isTailFlush := streamSec < 1.5 && totalDur > 0 && (streamSec/totalDur < 0.06) && g.OutputTokens >= 500
				effSec := streamSec
				if g.QuarantinedRate || streamSec <= 0 || isBurst || isTailFlush {
					effSec = totalDur
				}
				if effSec < 0.5 {
					effSec = 0.5
				}
				rate := float64(g.OutputTokens) / effSec
				if !math.IsNaN(rate) && !math.IsInf(rate, 0) && rate > 0 {
					hasThroughput = true
					lastCurTokSec = rate
					if !g.QuarantinedRate {
						if sOut, ok := CheckedAddInt64(avgOut, g.OutputTokens); ok {
							avgOut = sOut
							avgEffSec += effSec
							avgSamples++
						}
					}
				}
			}
		}
	}

	latest := latestEntry.gen
	tel.LatestUsableGenIdx = latestEntry.idx
	tel.CtxUsed = latest.CtxUsed
	tel.CtxMax = latest.CtxMax
	tel.TokenBreakdown = hud.CloneContextTokenBreakdown(latest.Breakdown)

	// ProviderInputTokens = Input + CacheRead + CacheWrite (checked addition).
	provIn := latest.InputTokens
	if s, ok := CheckedAddInt64(provIn, latest.CacheReadTokens); ok {
		provIn = s
	}
	if s, ok := CheckedAddInt64(provIn, latest.CacheWriteTokens); ok {
		provIn = s
	}
	tel.ProviderInputTokens = provIn

	rawDisp := strings.TrimSpace(latest.DisplayName)
	rawResp := strings.TrimSpace(latest.ResponseModel)
	sanDisp := ""
	if rawDisp != "" {
		sanDisp = layout.SanitizeExternalModelIdentifier(rawDisp, "model")
	}
	sanResp := ""
	if rawResp != "" {
		sanResp = layout.SanitizeExternalModelIdentifier(rawResp, "model")
	}
	if (sanDisp != "" && hud.IsRedactedOrEscapedModelID(sanDisp)) ||
		(sanResp != "" && hud.IsRedactedOrEscapedModelID(sanResp)) {
		tel.LastModelRedacted = true
	}
	switch {
	case sanDisp != "":
		tel.LastModelName = sanDisp
	case sanResp != "":
		tel.LastModelName = sanResp
	}
	if !tel.LastModelRedacted {
		if sanDisp != "" {
			tel.LastModelFamily = hud.CanonicalAgyModelFamily(sanDisp)
		} else if sanResp != "" {
			tel.LastModelFamily = hud.CanonicalAgyModelFamily(sanResp)
		}
		if sanResp != "" {
			tel.LastResponseModelFamily = hud.CanonicalAgyModelFamily(sanResp)
		}
	}

	// Orchestrator dual-role limit reconciliation.
	if lastPlanEnum > 0 && lastExecEnum > 0 && lastPlanEnum != lastExecEnum {
		tel.IsOrchestrator = true
		tel.PlannerLimit = modelEnumLimits[lastPlanEnum]
		tel.ExecutorLimit = modelEnumLimits[lastExecEnum]
		switch latest.ModelEnum {
		case lastPlanEnum:
			tel.ActiveRole = "planner"
		case lastExecEnum:
			tel.ActiveRole = "executor"
		}
		if tel.PlannerLimit > 0 && tel.ExecutorLimit > 0 {
			if tel.PlannerLimit < tel.ExecutorLimit {
				tel.CtxMax = tel.PlannerLimit
			} else {
				tel.CtxMax = tel.ExecutorLimit
			}
		} else if tel.PlannerLimit > 0 {
			tel.CtxMax = tel.PlannerLimit
		} else if tel.ExecutorLimit > 0 {
			tel.CtxMax = tel.ExecutorLimit
		}
		if tel.LastModelFamily == "" {
			tel.LastModelFamily = "orchestrator"
		}
	}

	// Steps: CHECKPOINT compaction detection & independent clearance by PLANNER step or later generation stepIdx.
	var latestCkptIdx int64 = -1
	var latestCkptEst int64
	var latestCompletedPlannerIdx int64 = -1
	for _, st := range sink.steps {
		if st.validCkpt {
			tel.CompactionCount++
			if st.idx >= latestCkptIdx {
				latestCkptIdx = st.idx
				latestCkptEst = st.summaryEst
			}
		}
		if st.stepType == stepTypePlanner && st.status == stepStatusDone {
			if st.idx > latestCompletedPlannerIdx {
				latestCompletedPlannerIdx = st.idx
			}
		}
	}
	if latestCkptIdx >= 0 && latestCompletedPlannerIdx <= latestCkptIdx && latestGenStepIdx <= latestCkptIdx {
		tel.CompactionActive = true
		tel.CompactionSummaryEst = latestCkptEst
		tel.PreCompactionIn = tel.ProviderInputTokens
		tel.PreCompactionUsed = tel.CtxUsed
	}

	// Assemble SpeedInfo preserving independent HasMeasuredThroughput & HasMeasuredTTFT.
	tel.HasMeasuredThroughput = hasThroughput
	tel.HasMeasuredTTFT = hasTTFT
	if hasTTFT {
		tel.MeasuredTTFTMs = lastTTFTMs
	}
	if hasThroughput || hasTTFT {
		sp := &hud.SpeedInfo{
			TTFTProvenance: hud.SpeedProvenanceUnavailable,
		}
		if hasThroughput {
			sp.CurrentTokSec = lastCurTokSec
			sp.CurrentProvenance = hud.SpeedProvenanceMeasured
			if avgSamples >= 2 && avgEffSec > 0 {
				sp.SessionAvgTokSec = float64(avgOut) / avgEffSec
				sp.SampleCount = avgSamples
			}
		}
		if hasTTFT {
			sp.TTFTMs = lastTTFTMs
			sp.TTFTProvenance = hud.SpeedProvenanceMeasured
		}
		tel.Speed = sp
	}

	return tel, port.CollectStatusOK
}
