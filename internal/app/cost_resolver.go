package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

const costStateSchemaVersion = 1

// CostEvalCandidate is the immutable read-only output of CostResolver.EvaluateReadOnly.
// Discarding it without calling CommitCandidate guarantees zero disk writes or ledger mutations.
type CostEvalCandidate struct {
	HostID               string
	SessionID            string
	SessionUSD           float64
	SessionNano          int64
	HasSession           bool
	Estimated            bool
	Source               string
	TrustTier            int
	TodayUSD             float64
	HasToday             bool
	WeekUSD              float64
	HasWeek              bool
	ContextLimit         int64
	ContextLimitSource   string
	ResolvedContextPct   float64
	ResolvedHasPct       bool
	ResolvedPctDerived   bool
	HasUnknownModel      bool
	ShouldCommit         bool
	RejectedByAncestry   bool
	NextCostState        *port.CostState
	PendingOutboxToApply []port.LedgerOutboxCommit
	SessionStateRevision uint64
	SessionSourceGen     uint64
	SessionLeafEntryID   string
}

// CostResolver evaluates decoupled context windows, anti-retroactive 10-dimensional tiered pricing,
// Pi forward/reverse branch ancestry rules, and causal FIFO Outbox ledger commits.
// Strictly depends only on domain packages and port interfaces (zero adapter/paths imports).
type CostResolver struct {
	catalogStore port.PricingCatalogStore
	costState    port.CostStateStore
	ledger       port.LedgerStore
	cacheLease   port.CacheLeaseAcquirer
	recorder     port.PersistenceErrorRecorder
}

// NewCostResolver constructs a CostResolver from port dependencies.
func NewCostResolver(catalogStore port.PricingCatalogStore, costState port.CostStateStore, ledger port.LedgerStore) *CostResolver {
	return &CostResolver{
		catalogStore: catalogStore,
		costState:    costState,
		ledger:       ledger,
	}
}

// SetCacheLeaseAcquirer configures the outer cache-domain shared lease acquirer for CommitCandidate.
func (r *CostResolver) SetCacheLeaseAcquirer(a port.CacheLeaseAcquirer) {
	if r != nil {
		r.cacheLease = a
	}
}

// SetPersistenceErrorRecorder attaches a service-lifetime persistence error tracker.
func (r *CostResolver) SetPersistenceErrorRecorder(rec port.PersistenceErrorRecorder) {
	if r != nil {
		r.recorder = rec
	}
}

func (r *CostResolver) recordPersistenceError(stage string, err error) {
	if r != nil && r.recorder != nil && err != nil {
		r.recorder.RecordPersistenceError(stage, err)
	}
}

// EvaluateReadOnly computes resolved context limits, session cost, Today/Week preview, and optional
// deferred Outbox commit state with strictly zero disk writes.
func (r *CostResolver) EvaluateReadOnly(state *hud.CanonicalState, prof config.Profile, now time.Time) CostEvalCandidate {
	return r.EvaluateReadOnlyWithPolicy(state, prof, "", "", now)
}

// EvaluateReadOnlyWithPolicy performs read-only cost evaluation bound to an optional on-disk
// configDomainKey and configFileHash for cross-process ConfigSeq verification.
func (r *CostResolver) EvaluateReadOnlyWithPolicy(
	state *hud.CanonicalState,
	prof config.Profile,
	configDomainKey string,
	configFileHash string,
	now time.Time,
) CostEvalCandidate {
	var cand CostEvalCandidate
	if state == nil {
		return cand
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()

	hostID := strings.ToLower(strings.TrimSpace(state.HostID))
	sessionID := strings.TrimSpace(state.Workspace.SessionID)
	cand.HostID = hostID
	cand.SessionID = sessionID

	// 1. Load cached public pricing catalog (read-only).
	var catalogPtr *pricing.Catalog
	if r != nil && r.catalogStore != nil {
		if cat, ok := r.catalogStore.Load(); ok && len(cat.Models) > 0 {
			catalogPtr = &cat
		}
	}

	domainOverrides := configOverridesToDomain(prof.Pricing.Overrides)
	modelID := strings.TrimSpace(state.Model.ID)
	if modelID == "" {
		modelID = strings.TrimSpace(state.Model.DisplayName)
	}

	// 2. Decoupled contextWindow resolution:
	// override(contextWindow) > host > model_tag([1m]) > catalog(max_input_tokens) > builtin > unknown.
	var overrideWin int64
	if ov, ok := pricing.FindOverride(domainOverrides, modelID); ok && ov.ContextWindow != nil && *ov.ContextWindow > 0 {
		overrideWin = *ov.ContextWindow
	}
	var hostLimit int64
	if state.Context.Limit > 0 && (state.Context.LimitSource == "" || state.Context.LimitSource == "host") {
		hostLimit = state.Context.Limit
	}
	if lim, src := pricing.ResolveContextWindow(modelID, overrideWin, hostLimit, catalogPtr); lim > 0 {
		// Guard replacement of provisional host limits (e.g. Agy cold-start 512k default):
		// - explicit override always wins;
		// - catalog / model_tag wins unless it undercuts already-used tokens;
		// - coarse builtin fallback only replaces provisional when it expands the window.
		accept := true
		if state.Context.LimitSource == "provisional" && src != "override" {
			if src == "builtin" {
				accept = lim > state.Context.Limit
			} else if !state.Context.UsedUnknown && state.Context.Used > 0 && lim < state.Context.Used {
				accept = false
			}
		}
		if accept {
			cand.ContextLimit = lim
			cand.ContextLimitSource = src
			limitChanged := state.Context.Limit > 0 && state.Context.Limit != lim
			shouldRecalcPct := !state.Context.UsedUnknown && state.Context.Used > 0 &&
				(state.Context.PctSource != "host" || src == "override" || limitChanged)
			if shouldRecalcPct {
				pct := float64(state.Context.Used) * 100.0 / float64(lim)
				if pct > 100 {
					pct = 100
				}
				cand.ResolvedContextPct = math.Round(pct*10) / 10
				cand.ResolvedHasPct = true
				cand.ResolvedPctDerived = true
			} else if state.Context.HasPct {
				cand.ResolvedContextPct = state.Context.UsedPct
				cand.ResolvedHasPct = true
			}
		}
	}

	// 3. Load persisted per-session CostState (read-only).
	var disk port.CostState
	hasDisk := false
	if r != nil && r.costState != nil && hostID != "" && sessionID != "" {
		disk, hasDisk = r.costState.Load(hostID, sessionID)
	}

	sourceGen := uint64(1)
	stateRev := uint64(0)
	leafID := ""
	branchDepth := 0
	branchPathHash := ""
	if hasDisk {
		if disk.SourceGen > 0 {
			sourceGen = disk.SourceGen
		}
		stateRev = disk.StateRevision
		leafID = disk.LastLeafEntryID
		branchDepth = disk.LastBranchDepth
		branchPathHash = disk.LastBranchPathHash
	}

	isFullRebuild := false

	// 4. Pi monotonic revision & forward/reverse ancestry adjudication (Rule 3 STRICTLY before Rule 4).
	if hostID == "pi" && state.BranchProof != nil {
		bp := state.BranchProof
		if !hasDisk || disk.StateRevision == 0 {
			sourceGen = 1
			stateRev = 1
			leafID = bp.LeafEntryID
			branchDepth = bp.BranchDepth
			branchPathHash = bp.BranchPathHash
		} else {
			sameLeaf := bp.LeafEntryID != "" &&
				bp.LeafEntryID == disk.LastLeafEntryID &&
				bp.BranchPathHash == disk.LastBranchPathHash

			sameBranchAdvance := bp.BaseStateRevision == disk.StateRevision &&
				bp.BaseLeafEntryID == disk.LastLeafEntryID &&
				bp.BranchDepth > disk.LastBranchDepth &&
				(containsStringSlice(bp.RecentAncestorIDs, disk.LastLeafEntryID) ||
					(bp.BranchScanComplete &&
						bp.BaseLeafFoundAtDepth == disk.LastBranchDepth &&
						bp.BaseLeafPrefixHash == disk.LastBranchPathHash))

			switch {
			case sameLeaf:
				// Rule 1: Same-leaf resume -> zero SourceGen bump, zero recalculation.
				sourceGen = maxUint64(1, disk.SourceGen)
				stateRev = disk.StateRevision
				leafID = disk.LastLeafEntryID
				branchDepth = disk.LastBranchDepth
				branchPathHash = disk.LastBranchPathHash

			case sameBranchAdvance:
				// Rule 2: Same-branch advance across any depth (64/65/80/1000+) -> StateRevision++, SourceGen unchanged.
				sourceGen = maxUint64(1, disk.SourceGen)
				stateRev = disk.StateRevision + 1
				leafID = bp.LeafEntryID
				branchDepth = bp.BranchDepth
				branchPathHash = bp.BranchPathHash

			case bp.BaseStateRevision < disk.StateRevision ||
				bp.BaseLeafEntryID != disk.LastLeafEntryID ||
				bp.TargetIsBaseAncestor ||
				!bp.ReverseScanComplete:
				// Rule 3 (strictly before Rule 4): Reject stale/sibling branch, ancestor rollback, or incomplete reverse proof.
				cand.RejectedByAncestry = true
				cand.SessionStateRevision = disk.StateRevision
				cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
				cand.SessionLeafEntryID = disk.LastLeafEntryID
				r.populateRejectedFallback(&cand, disk, state, nowUTC)
				return cand

			case bp.BaseStateRevision == disk.StateRevision &&
				bp.BaseLeafEntryID == disk.LastLeafEntryID &&
				bp.BranchScanComplete &&
				bp.BaseLeafFoundAtDepth == -1 &&
				bp.ReverseScanComplete &&
				!bp.TargetIsBaseAncestor:
				// Rule 4: Authorized true fork -> SourceGen++, StateRevision++, full recalculation.
				isFullRebuild = true
				sourceGen = maxUint64(1, disk.SourceGen) + 1
				stateRev = disk.StateRevision + 1
				leafID = bp.LeafEntryID
				branchDepth = bp.BranchDepth
				branchPathHash = bp.BranchPathHash

			default:
				// Fail closed on any ambiguous/unproven transition.
				cand.RejectedByAncestry = true
				cand.SessionStateRevision = disk.StateRevision
				cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
				cand.SessionLeafEntryID = disk.LastLeafEntryID
				r.populateRejectedFallback(&cand, disk, state, nowUTC)
				return cand
			}
		}
	} else if state.SourceGen > 0 {
		if hasDisk && state.SourceGen > disk.SourceGen {
			isFullRebuild = true
			sourceGen = state.SourceGen
		} else if !hasDisk {
			sourceGen = state.SourceGen
		} else {
			sourceGen = maxUint64(disk.SourceGen, state.SourceGen)
		}
	}

	cand.SessionStateRevision = stateRev
	cand.SessionSourceGen = sourceGen
	cand.SessionLeafEntryID = leafID

	// 5. Compute effective pricing policy digest (STRICTLY 5 price fields + channelMultipliers + cost.source,
	//    NEVER contextWindow/preset/locale/comments) decoupled from disk ConfigFileHash used by Ledger verifier.
	pricingPolicyHash := hashPricingPolicy(prof.Pricing, prof.Cost.Source)
	if configFileHash == "" {
		configFileHash = pricingPolicyHash
	}
	boundChannel := strings.ToLower(strings.TrimSpace(state.GatewayHost))
	prevPolicyHash := disk.PricingPolicyHash
	if prevPolicyHash == "" {
		prevPolicyHash = disk.ConfigFileHash
	}
	policyChanged := hasDisk &&
		((prevPolicyHash != "" && prevPolicyHash != pricingPolicyHash) ||
			(disk.BoundChannelHost != boundChannel && len(prof.Pricing.ChannelMultipliers) > 0))

	// 6. Gather current 10-dimensional per-model usage.
	curUsage := extractCanonicalModelUsage(state)

	// Evaluate pricing engine across curUsage (anti-retroactive incremental lock-in unless fullRebuild or policyChanged).
	calcNano, calcTier, calcSource, calcEstimated, calcFound, hasUnknown := evaluateEngineCost(
		curUsage,
		disk,
		hasDisk && !isFullRebuild && !policyChanged,
		state.Model.Provider,
		boundChannel,
		domainOverrides,
		prof.Pricing.ChannelMultipliers,
		catalogPtr,
	)
	cand.HasUnknownModel = hasUnknown

	// 7. Resolve cost.source tri-state ("auto" | "host" | "catalog").
	hostHasCost := state.Cost != nil && state.Cost.HasSession &&
		!math.IsNaN(state.Cost.SessionUSD) && !math.IsInf(state.Cost.SessionUSD, 0) && state.Cost.SessionUSD >= 0
	hostNano := int64(0)
	if hostHasCost {
		hostNano = int64(math.Round(state.Cost.SessionUSD * 1e9))
	}

	costMode := strings.ToLower(strings.TrimSpace(prof.Cost.Source))
	if costMode == "" {
		costMode = "auto"
	}

	useCalc := false
	useHost := false
	switch costMode {
	case "host":
		if hostHasCost {
			useHost = true
		} else if calcFound {
			useCalc = true
		}
	case "catalog":
		if calcFound {
			useCalc = true
		} else if hostHasCost {
			useHost = true
		}
	default: // "auto"
		if calcFound && calcTier >= 4 {
			// User price override or channel multiplier (TrustTier 4) takes precedence over host cost.
			useCalc = true
		} else if hostHasCost {
			useHost = true
		} else if calcFound {
			useCalc = true
		}
	}

	switch {
	case useCalc:
		cand.HasSession = true
		cand.SessionNano = calcNano
		cand.SessionUSD = float64(calcNano) / 1e9
		cand.Source = calcSource
		cand.TrustTier = calcTier
		cand.Estimated = calcEstimated || hasUnknown
	case useHost:
		cand.HasSession = true
		cand.SessionNano = hostNano
		cand.SessionUSD = float64(hostNano) / 1e9
		cand.Source = "host"
		cand.TrustTier = 3
		cand.Estimated = false
	default:
		// No session cost available; still return ledger summary if available.
		r.fillLedgerSummaryOnly(&cand, nowUTC)
		return cand
	}

	// 8. Build next CostState and causal FIFO Outbox entries (in-memory only; zero disk writes here).
	if sessionID != "" {
		ledgerSID := ledgerSessionKey(hostID, sessionID)
		nextState := port.CostState{
			SchemaVersion:        costStateSchemaVersion,
			HostID:               hostID,
			SessionID:            sessionID,
			SourceGen:            sourceGen,
			StateRevision:        stateRev,
			LastLeafEntryID:      leafID,
			LastBranchDepth:      branchDepth,
			LastBranchPathHash:   branchPathHash,
			BoundChannelHost:     boundChannel,
			ConfigDomainKey:      configDomainKey,
			ConfigFileHash:       configFileHash,
			PricingPolicyHash:    pricingPolicyHash,
			ConfigSeq:            disk.ConfigSeq,
			LockedUsage:          cloneModelUsageMap(curUsage),
			AccumulatedNano:      cand.SessionNano,
			HasUnknownModel:      cand.HasUnknownModel,
			LastPricingSource:    cand.Source,
			LastTrustTier:        cand.TrustTier,
			LastOutboxCommitID:   disk.LastOutboxCommitID,
			PendingLedgerCommits: append([]port.LedgerOutboxEntry(nil), disk.PendingLedgerCommits...),
			UpdatedAtUnix:        nowUTC.Unix(),
		}

		utcDay := nowUTC.Format("2006-01-02")
		needsNewCommit := !hasDisk ||
			cand.SessionNano != disk.AccumulatedNano ||
			sourceGen != disk.SourceGen ||
			policyChanged ||
			cand.TrustTier > disk.LastTrustTier

		if needsNewCommit {
			prevID := nextState.LastOutboxCommitID
			commitID := buildOutboxCommitID(hostID, sessionID, utcDay, sourceGen, stateRev, cand.SessionNano, pricingPolicyHash, prevID)
			forceFlush := isFullRebuild || policyChanged || (hasDisk && cand.SessionNano < disk.AccumulatedNano)
			entry := port.LedgerOutboxEntry{
				CommitID:         commitID,
				PrevCommitID:     prevID,
				SessionID:        ledgerSID,
				UTCDay:           utcDay,
				TotalNano:        cand.SessionNano,
				TrustTier:        cand.TrustTier,
				SourceGen:        sourceGen,
				ConfigDomainKey:  configDomainKey,
				ConfigFileHash:   configFileHash,
				ConfigSeq:        disk.ConfigSeq,
				BoundChannelHost: boundChannel,
				CreatedAtUnix:    nowUTC.Unix(),
				ForceFlush:       forceFlush,
			}
			nextState.LastOutboxCommitID = commitID
			nextState.PendingLedgerCommits = append(nextState.PendingLedgerCommits, entry)
		}

		if len(nextState.PendingLedgerCommits) > 0 {
			commits := make([]port.LedgerOutboxCommit, 0, len(nextState.PendingLedgerCommits))
			for _, e := range nextState.PendingLedgerCommits {
				cSID := e.SessionID
				if cSID == "" {
					cSID = ledgerSID
				}
				commits = append(commits, port.LedgerOutboxCommit{
					CommitID:         e.CommitID,
					PrevCommitID:     e.PrevCommitID,
					SessionID:        cSID,
					UTCDay:           e.UTCDay,
					TotalNano:        e.TotalNano,
					TrustTier:        e.TrustTier,
					SourceGen:        e.SourceGen,
					ConfigDomainKey:  e.ConfigDomainKey,
					ConfigFileHash:   e.ConfigFileHash,
					ConfigSeq:        e.ConfigSeq,
					BoundChannelHost: e.BoundChannelHost,
					ForceFlush:       e.ForceFlush,
				})
			}
			cand.PendingOutboxToApply = commits
		}

		stateChanged := !hasDisk ||
			needsNewCommit ||
			stateRev != disk.StateRevision ||
			leafID != disk.LastLeafEntryID ||
			len(nextState.PendingLedgerCommits) > 0
		cand.NextCostState = &nextState
		cand.ShouldCommit = stateChanged
	}

	// 9. Read-only ledger Today/Week preview (zero disk mutation).
	r.fillLedgerPreview(&cand, nowUTC)
	return cand
}

// CommitCandidate persists CostState + causal Outbox, replays the full pending prefix to CostLedger
// via ApplyOutboxBatch, and acknowledges applied commit IDs.
func (r *CostResolver) CommitCandidate(cand CostEvalCandidate, now time.Time) (todayUSD, weekUSD float64, err error) {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()

	if r == nil || cand.RejectedByAncestry || !cand.ShouldCommit {
		if r != nil && r.ledger != nil {
			t, w, _ := r.ledger.Summarize(nowUTC)
			return t, w, nil
		}
		return cand.TodayUSD, cand.WeekUSD, nil
	}

	// Acquire a single outer L2 shared cache lease spanning Save -> ApplyOutboxBatch -> AckOutbox.
	// On exclusive uninstall contention, degrade non-blockingly in 0ms without writing disk.
	if r.cacheLease != nil {
		unlock, acquired, lErr := r.cacheLease.TryAcquireCacheSharedLease()
		if lErr != nil {
			r.recordPersistenceError("cost_resolver.lease", lErr)
			return cand.TodayUSD, cand.WeekUSD, lErr
		}
		if !acquired {
			return cand.TodayUSD, cand.WeekUSD, nil
		}
		defer unlock()
	}

	// 1. Atomically persist CostState with its causal PendingLedgerCommits Outbox FIRST.
	if r.costState != nil && cand.NextCostState != nil {
		if sErr := r.costState.Save(*cand.NextCostState, nowUTC); sErr != nil {
			r.recordPersistenceError("cost_state.save", sErr)
			return cand.TodayUSD, cand.WeekUSD, sErr
		}
	}

	// 2. Apply pending causal Outbox batch to CostLedger v2 (or fallback to basic LedgerStore).
	if r.ledger != nil {
		if vLedger, ok := r.ledger.(port.VersionedLedgerStore); ok && len(cand.PendingOutboxToApply) > 0 {
			acked, tUSD, wUSD, aErr := vLedger.ApplyOutboxBatch(cand.PendingOutboxToApply, nowUTC)
			if aErr != nil {
				r.recordPersistenceError("cost_ledger.apply_outbox", aErr)
				return tUSD, wUSD, aErr
			}
			if r.costState != nil && len(acked) > 0 {
				if ackErr := r.costState.AckOutbox(cand.HostID, cand.SessionID, acked, nowUTC); ackErr != nil {
					r.recordPersistenceError("cost_state.ack_outbox", ackErr)
					return tUSD, wUSD, ackErr
				}
			}
			return tUSD, wUSD, nil
		}
		if cand.HasSession && cand.SessionID != "" {
			tUSD, wUSD, lErr := r.ledger.RecordAndSummarize(ledgerSessionKey(cand.HostID, cand.SessionID), cand.SessionUSD, nowUTC)
			if lErr != nil {
				r.recordPersistenceError("cost_ledger.record", lErr)
			}
			return tUSD, wUSD, lErr
		}
		t, w, _ := r.ledger.Summarize(nowUTC)
		return t, w, nil
	}

	return cand.TodayUSD, cand.WeekUSD, nil
}

func (r *CostResolver) populateRejectedFallback(cand *CostEvalCandidate, disk port.CostState, state *hud.CanonicalState, nowUTC time.Time) {
	if disk.AccumulatedNano > 0 || disk.LastPricingSource != "" {
		cand.HasSession = true
		cand.SessionNano = disk.AccumulatedNano
		cand.SessionUSD = float64(disk.AccumulatedNano) / 1e9
		cand.Source = disk.LastPricingSource
		cand.TrustTier = disk.LastTrustTier
		cand.Estimated = disk.HasUnknownModel || disk.LastPricingSource == "catalog" || disk.LastPricingSource == "builtin"
	} else if state.Cost != nil && state.Cost.HasSession {
		cand.HasSession = true
		cand.SessionUSD = state.Cost.SessionUSD
		cand.SessionNano = int64(math.Round(state.Cost.SessionUSD * 1e9))
		cand.Source = state.Cost.Source
		cand.TrustTier = state.Cost.TrustTier
		cand.Estimated = state.Cost.Estimated
	}
	r.fillLedgerSummaryOnly(cand, nowUTC)
}

func (r *CostResolver) fillLedgerSummaryOnly(cand *CostEvalCandidate, nowUTC time.Time) {
	if r == nil || r.ledger == nil {
		return
	}
	t, w, count := r.ledger.Summarize(nowUTC)
	if count > 0 || t > 0 || w > 0 {
		cand.TodayUSD = t
		cand.HasToday = true
		cand.WeekUSD = w
		cand.HasWeek = true
	}
}

func (r *CostResolver) fillLedgerPreview(cand *CostEvalCandidate, nowUTC time.Time) {
	if r == nil || r.ledger == nil {
		return
	}
	type outboxBatchPreviewer interface {
		PreviewOutboxBatch(commits []port.LedgerOutboxCommit, now time.Time) (float64, float64)
	}
	if len(cand.PendingOutboxToApply) > 0 {
		if bp, ok := r.ledger.(outboxBatchPreviewer); ok {
			t, w := bp.PreviewOutboxBatch(cand.PendingOutboxToApply, nowUTC)
			cand.TodayUSD = t
			cand.HasToday = true
			cand.WeekUSD = w
			cand.HasWeek = true
			return
		}
		if vLedger, ok := r.ledger.(port.VersionedLedgerStore); ok {
			last := cand.PendingOutboxToApply[len(cand.PendingOutboxToApply)-1]
			t, w := vLedger.PreviewSessionCost(last, nowUTC)
			cand.TodayUSD = t
			cand.HasToday = true
			cand.WeekUSD = w
			cand.HasWeek = true
			return
		}
	}
	r.fillLedgerSummaryOnly(cand, nowUTC)
}

func evaluateEngineCost(
	curUsage map[string]hud.ModelTokenUsage,
	disk port.CostState,
	incrementalLock bool,
	provider string,
	gatewayHost string,
	overrides map[string]pricing.PriceOverride,
	multipliers map[string]float64,
	catalog *pricing.Catalog,
) (totalNano int64, trustTier int, source string, estimated bool, found bool, hasUnknown bool) {
	if len(curUsage) == 0 {
		return 0, 0, "", false, false, false
	}

	keys := make([]string, 0, len(curUsage))
	for m := range curUsage {
		keys = append(keys, m)
	}
	sort.Strings(keys)

	var baseNano int64
	if incrementalLock {
		baseNano = disk.AccumulatedNano
		if disk.LastTrustTier > 0 {
			trustTier = disk.LastTrustTier
		}
		if disk.LastPricingSource != "" {
			source = disk.LastPricingSource
		}
		if disk.AccumulatedNano > 0 || len(disk.LockedUsage) > 0 {
			found = true
		}
	}

	var deltaTotalNano int64
	anyPriced := false
	anyTier4 := false
	anyEstimated := false
	bestTier := 0
	bestSource := ""

	for _, modelID := range keys {
		usage := curUsage[modelID]
		if usage.IsZero() {
			continue
		}
		res := pricing.LookupPrice(pricing.LookupRequest{
			ModelID:            modelID,
			Provider:           provider,
			GatewayHost:        gatewayHost,
			Overrides:          overrides,
			ChannelMultipliers: multipliers,
			Catalog:            catalog,
		})
		if !res.Found {
			hasUnknown = true
			continue
		}
		anyPriced = true
		if res.TrustTier >= 4 {
			anyTier4 = true
		}
		if res.Estimated {
			anyEstimated = true
		}
		if res.TrustTier > bestTier {
			bestTier = res.TrustTier
			bestSource = res.Source
		}

		toPrice := usage
		if incrementalLock {
			if locked, ok := disk.LockedUsage[modelID]; ok {
				toPrice = usage.SubClamped(locked)
			}
		}
		if !toPrice.IsZero() {
			deltaTotalNano += res.Price.CalculateCostNano(toPrice)
		}
	}

	if !anyPriced && !found {
		return 0, 0, "unknown", true, false, hasUnknown
	}

	totalNano = baseNano + deltaTotalNano
	if totalNano < 0 {
		totalNano = 0
	}
	if anyTier4 {
		trustTier = 4
		source = bestSource
	} else if bestTier > trustTier || source == "" {
		trustTier = bestTier
		source = bestSource
	}
	if !incrementalLock {
		estimated = anyEstimated || hasUnknown
	} else {
		estimated = anyEstimated || hasUnknown || source == "catalog" || source == "builtin"
	}
	return totalNano, trustTier, source, estimated, true, hasUnknown
}

func extractCanonicalModelUsage(state *hud.CanonicalState) map[string]hud.ModelTokenUsage {
	if len(state.ModelUsage) > 0 {
		return cloneModelUsageMap(state.ModelUsage)
	}
	if state.Tokens == nil {
		return nil
	}
	modelID := strings.TrimSpace(state.Model.ID)
	if modelID == "" {
		modelID = strings.TrimSpace(state.Model.DisplayName)
	}
	if modelID == "" {
		return nil
	}
	vec := hud.TokenPricingVector{
		UncachedInput: maxInt64Cost(0, state.Tokens.Input),
		Output:        maxInt64Cost(0, state.Tokens.Output),
		CacheRead:     maxInt64Cost(0, state.Tokens.CacheRead),
		CacheWrite5m:  maxInt64Cost(0, state.Tokens.CacheWrite),
	}
	if vec.IsZero() {
		return nil
	}
	return map[string]hud.ModelTokenUsage{
		modelID: {Normal: vec},
	}
}

func configOverridesToDomain(in map[string]config.PricingOverrideSpec) map[string]pricing.PriceOverride {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]pricing.PriceOverride, len(in))
	for k, v := range in {
		out[k] = pricing.PriceOverride{
			Input:         v.Input,
			Output:        v.Output,
			CacheRead:     v.CacheRead,
			CacheWrite5m:  v.CacheWrite5m,
			CacheWrite1h:  v.CacheWrite1h,
			ContextWindow: v.ContextWindow,
		}
	}
	return out
}

// BoundChannelHost returns the persisted gateway channel host for (hostID, sessionID) read-only.
func (r *CostResolver) BoundChannelHost(hostID, sessionID string) string {
	if r == nil || r.costState == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	if cs, ok := r.costState.Load(strings.ToLower(strings.TrimSpace(hostID)), strings.TrimSpace(sessionID)); ok {
		return strings.TrimSpace(cs.BoundChannelHost)
	}
	return ""
}

// HasUnknownModel reports whether persisted CostState recorded an unknown model for (hostID, sessionID).
func (r *CostResolver) HasUnknownModel(hostID, sessionID string) bool {
	if r == nil || r.costState == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	if cs, ok := r.costState.Load(strings.ToLower(strings.TrimSpace(hostID)), strings.TrimSpace(sessionID)); ok {
		return cs.HasUnknownModel
	}
	return false
}

func ledgerSessionKey(hostID, sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_anonymous"
	}
	h := strings.ToLower(strings.TrimSpace(hostID))
	if h == "" || strings.HasPrefix(sid, h+":") {
		return sid
	}
	return h + ":" + sid
}

func hashPricingPolicy(spec config.PricingSpec, costSource string) string {
	var b strings.Builder
	b.WriteString("src:")
	b.WriteString(strings.ToLower(strings.TrimSpace(costSource)))
	b.WriteByte(';')
	if len(spec.Overrides) > 0 {
		keys := make([]string, 0, len(spec.Overrides))
		for k := range spec.Overrides {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ov := spec.Overrides[k]
			// Deliberately hash ONLY the 5 price fields (NOT contextWindow) so changing contextWindow
			// alone never forces a cost recalculation or bumps ConfigSeq!
			if ov.Input == nil && ov.Output == nil && ov.CacheRead == nil && ov.CacheWrite5m == nil && ov.CacheWrite1h == nil {
				continue
			}
			b.WriteString("ov:")
			b.WriteString(k)
			b.WriteByte('=')
			writeOptFloat(&b, ov.Input)
			b.WriteByte(',')
			writeOptFloat(&b, ov.Output)
			b.WriteByte(',')
			writeOptFloat(&b, ov.CacheRead)
			b.WriteByte(',')
			writeOptFloat(&b, ov.CacheWrite5m)
			b.WriteByte(',')
			writeOptFloat(&b, ov.CacheWrite1h)
			b.WriteByte(';')
		}
	}
	if len(spec.ChannelMultipliers) > 0 {
		keys := make([]string, 0, len(spec.ChannelMultipliers))
		for k := range spec.ChannelMultipliers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString("cm:")
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(strconv.FormatFloat(spec.ChannelMultipliers[k], 'g', 12, 64))
			b.WriteByte(';')
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:16])
}

func writeOptFloat(b *strings.Builder, p *float64) {
	if p == nil {
		b.WriteByte('-')
		return
	}
	b.WriteString(strconv.FormatFloat(*p, 'g', 12, 64))
}

func buildOutboxCommitID(hostID, sessionID, utcDay string, sourceGen, stateRev uint64, totalNano int64, cfgHash, prevID string) string {
	raw := fmt.Sprintf("%s|%s|%s|%d|%d|%d|%s|%s", hostID, sessionID, utcDay, sourceGen, stateRev, totalNano, cfgHash, prevID)
	sum := sha256.Sum256([]byte(raw))
	return "c-" + hex.EncodeToString(sum[:10])
}

func cloneModelUsageMap(in map[string]hud.ModelTokenUsage) map[string]hud.ModelTokenUsage {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]hud.ModelTokenUsage, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func containsStringSlice(list []string, target string) bool {
	if target == "" {
		return false
	}
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

func maxInt64Cost(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
