package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	costStateSchemaVersion   = 1
	costStateSanitizationVer = 1
	costStateCausalProtoVer  = 1
	maxNonPiCASRetries       = 3
)

// CostEvalCandidate is the immutable read-only output of CostResolver.EvaluateReadOnly.
// Discarding it without calling CommitCandidate guarantees zero disk writes or ledger mutations.
type CostEvalCandidate struct {
	HostID                        string
	SessionID                     string
	SessionUSD                    float64
	SessionNano                   int64
	HasSession                    bool
	Estimated                     bool
	Source                        string
	TrustTier                     int
	TodayUSD                      float64
	HasToday                      bool
	WeekUSD                       float64
	HasWeek                       bool
	ContextLimit                  int64
	ContextLimitSource            string
	CatalogRawLimit               int64
	ResolvedContextPct            float64
	ResolvedHasPct                bool
	ResolvedPctDerived            bool
	HasUnknownModel               bool
	ShouldCommit                  bool
	RejectedByAncestry            bool
	NeedAuthoritativeResync       bool
	ExpectedBaseline              port.CostStateBaseline
	ConfigDomainKey               string
	ConfigFileHash                string
	NextCostState                 *port.CostState
	PendingOutboxToApply          []port.LedgerOutboxCommit
	SessionStateRevision          uint64
	SessionSourceGen              uint64
	SessionLeafEntryID            string
	SessionMigrationPrefixTargets map[string][10]int64
	SessionAccountingVersion      int
	BaselineAccountingVersion     int

	// Immutable recompute inputs used strictly for bounded non-Pi CAS conflict retries.
	recomputeState *hud.CanonicalState
	recomputeProf  config.Profile
}

// CostCommitResult summarizes the outcome of CommitCandidateWithResult including CAS conflict
// and persistence confirmation for authoritative Pi revision publishing.
type CostCommitResult struct {
	TodayUSD                 float64
	WeekUSD                  float64
	CostStatePersisted       bool
	CommitConflict           bool
	SessionStateRevision     uint64
	SessionSourceGen         uint64
	SessionLeafEntryID       string
	SessionAccountingVersion int
}

type ledgerReaderSetter interface {
	SetLedgerReader(r port.LedgerSessionReader)
}

// CostResolver evaluates decoupled context windows, anti-retroactive 10-dimensional tiered pricing,
// Pi forward/reverse branch ancestry rules, and causal FIFO Outbox ledger commits.
// Strictly depends only on domain packages and port interfaces (zero adapter/paths imports).
type CostResolver struct {
	catalogStore   port.PricingCatalogStore
	costState      port.CostStateStore
	ledger         port.LedgerStore
	cacheLease     port.CacheLeaseAcquirer
	pvMu           sync.RWMutex
	policyVerifier port.PricingPolicyVerifier
	recorder       port.PersistenceErrorRecorder
}

// NewCostResolver constructs a CostResolver from port dependencies and auto-wires
// CostStateStore -> LedgerSessionReader for ABA validation and un-backfilled Prune protection.
func NewCostResolver(catalogStore port.PricingCatalogStore, costState port.CostStateStore, ledger port.LedgerStore) *CostResolver {
	if cs, ok := costState.(ledgerReaderSetter); ok {
		if lr, ok2 := ledger.(port.LedgerSessionReader); ok2 {
			cs.SetLedgerReader(lr)
		}
	}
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

// SetPolicyVerifier configures pure-disk configuration digest verification for async CAS commits.
func (r *CostResolver) SetPolicyVerifier(v port.PricingPolicyVerifier) {
	if r == nil {
		return
	}
	r.pvMu.Lock()
	r.policyVerifier = v
	r.pvMu.Unlock()
}

func (r *CostResolver) getPolicyVerifier() port.PricingPolicyVerifier {
	if r == nil {
		return nil
	}
	r.pvMu.RLock()
	v := r.policyVerifier
	r.pvMu.RUnlock()
	return v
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

// PersistedSourceGen returns the persisted SourceGen for (hostID, sessionID) read-only from
// CostState (or LedgerSessionReader fallback when CostState was evicted).
func (r *CostResolver) PersistedSourceGen(hostID, sessionID string) uint64 {
	if r == nil || strings.TrimSpace(sessionID) == "" {
		return 0
	}
	h := strings.ToLower(strings.TrimSpace(hostID))
	sid := strings.TrimSpace(sessionID)
	var gen uint64
	if r.costState != nil && h != "" {
		if cs, ok := r.costState.Load(h, sid); ok && cs.SourceGen > gen {
			gen = cs.SourceGen
		}
	}
	if r.ledger != nil {
		if lr, ok := r.ledger.(port.LedgerSessionReader); ok {
			if wm, found, err := lr.LookupSessionWatermark(ledgerSessionKey(h, sid)); err == nil && found && wm.Exists && wm.SourceGen > gen {
				gen = wm.SourceGen
			}
		}
	}
	return gen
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
	cand.ConfigDomainKey = configDomainKey
	cand.ConfigFileHash = configFileHash

	// 1. Load cached public pricing catalog (read-only).
	var catalogPtr *pricing.Catalog
	if r != nil && r.catalogStore != nil {
		if cat, ok := r.catalogStore.Load(); ok && len(cat.Models) > 0 {
			catalogPtr = &cat
		}
	}

	domainOverrides := configOverridesToDomain(prof.Pricing.Overrides)
	modelID := layout.EnsureInternalModelSanitized(strings.TrimSpace(state.Model.ID), "model")
	if modelID == "" {
		modelID = layout.EnsureInternalModelSanitized(strings.TrimSpace(state.Model.DisplayName), "model")
	}

	// 2. Decoupled physical contextWindow resolution (ALWAYS runs even when cost.enabled=false!):
	// Delegates directly to shared pure hud.ResolvePhysicalContextWindow.
	var overrideWin int64
	if ov, ok := pricing.FindOverride(domainOverrides, modelID); ok && ov.ContextWindow != nil && *ov.ContextWindow > 0 {
		overrideWin = *ov.ContextWindow
	}
	var configuredPhysicalLimit int64
	var hostLimitIsUsable bool
	if state.HostContextHints != nil {
		configuredPhysicalLimit = state.HostContextHints.CodexConfigWindow
		hostLimitIsUsable = state.HostContextHints.CodexWindowIsUsable
	}
	var hostLimit int64
	hostLimitSource := state.Context.LimitSource
	if state.Context.Limit > 0 && (hostLimitSource == "" || hostLimitSource == "host" || hostLimitSource == "provisional" || hostLimitSource == "host_usable") {
		hostLimit = state.Context.Limit
	} else {
		hostLimitSource = ""
	}
	catalogRawLimit := pricing.LookupCatalogContextWindow(modelID, catalogPtr)
	cand.CatalogRawLimit = catalogRawLimit
	if lim, src := hud.ResolvePhysicalContextWindow(
		overrideWin,
		configuredPhysicalLimit,
		hostLimit,
		hostLimitSource,
		hostLimitIsUsable,
		modelID,
		catalogRawLimit,
		state.Context.Used,
		state.Context.UsedUnknown,
	); lim > 0 {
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

	// Hard cost.enabled gate: when disabled, perform ZERO CostState/Ledger IO and return context-only result!
	if !prof.CostEnabled() {
		return cand
	}

	// Defense-in-depth unanchored transcript guard (R15-08): never commit unanchored SourceGen.
	if state.SourceGenUnanchored {
		cand.ShouldCommit = false
		return cand
	}

	// Capture immutable recompute inputs for non-Pi bounded CAS retries.
	if hostID != "pi" {
		stCopy := cloneCanonicalState(*state)
		cand.recomputeState = &stCopy
		cand.recomputeProf = config.CloneProfile(prof)
	}

	// 3. Load persisted per-session CostState & read-only Ledger watermark (explicit error fail-closed).
	var disk port.CostState
	hasDisk := false
	if r != nil && r.costState != nil && hostID != "" && sessionID != "" {
		disk, hasDisk = r.costState.Load(hostID, sessionID)
	}

	ledgerSID := ledgerSessionKey(hostID, sessionID)
	var wm port.LedgerSessionWatermark
	hasWM := false
	if r != nil && r.ledger != nil && sessionID != "" {
		if lr, ok := r.ledger.(port.LedgerSessionReader); ok {
			gotWM, found, wmErr := lr.LookupSessionWatermark(ledgerSID)
			if wmErr != nil {
				// Explicit ledger read failure: fail closed, NEVER treat as !wm.Exists!
				r.recordPersistenceError("cost_ledger.lookup_watermark", wmErr)
				cand.ShouldCommit = false
				return cand
			}
			if found && gotWM.Exists {
				wm = gotWM
				hasWM = true
			}
		}
	}

	// Capture CAS baseline strictly from actual disk state before in-memory recovery/migration.
	if hasDisk {
		cand.ExpectedBaseline = port.CostStateBaseline{
			HasDisk:            true,
			StateRevision:      disk.StateRevision,
			SourceGen:          maxUint64(1, disk.SourceGen),
			LastLeafEntryID:    disk.LastLeafEntryID,
			LastOutboxCommitID: disk.LastOutboxCommitID,
			ConfigSeq:          disk.ConfigSeq,
		}
	} else {
		cand.ExpectedBaseline = port.CostStateBaseline{
			HasDisk:                false,
			ExpectedLedgerCommitID: wm.LastAppliedCommitID,
			StateRevision:          wm.StateRevision,
			SourceGen:              wm.SourceGen,
			LastLeafEntryID:        wm.LastLeafEntryID,
			ConfigSeq:              wm.ConfigSeq,
		}
	}

	recoveredFromLedger := false
	legacyReanchored := false

	// Unified missing CostState recovery (!hasDisk && wm.Exists): supports versioned recovery
	// (full LockedUsage + Pi branch anchor + $0 baseline) AND legacy/V1 fallback floor mode.
	if !hasDisk && hasWM {
		recoveredFromLedger = true
		disk = port.CostState{
			SchemaVersion:            costStateSchemaVersion,
			SanitizationVersion:      costStateSanitizationVer,
			CausalProtocolVersion:    costStateCausalProtoVer,
			HostID:                   hostID,
			SessionID:                sessionID,
			SourceGen:                maxUint64(1, wm.SourceGen),
			StateRevision:            wm.StateRevision,
			LastLeafEntryID:          wm.LastLeafEntryID,
			LastBranchDepth:          wm.LastBranchDepth,
			LastBranchPathHash:       wm.LastBranchPathHash,
			BoundChannelHost:         wm.BoundChannelHost,
			ConfigDomainKey:          wm.ConfigDomainKey,
			ConfigFileHash:           wm.LastAppliedConfigHash,
			ConfigSeq:                wm.ConfigSeq,
			AccumulatedNano:          wm.TotalNano,
			LastTrustTier:            wm.TrustTier,
			LastOutboxCommitID:       wm.LastAppliedCommitID,
			PiUsageAccountingVersion: wm.PiUsageAccountingVersion,
		}
		if wm.RecoveryBaselineVersion >= 1 {
			disk.LockedUsage = cloneModelUsageMap(wm.LockedUsage)
			disk.HasAuthoritativeModelUsage = wm.HasAuthoritativeModelUsage
			disk.HasLockedBaselineNano = wm.HasLockedBaselineNano
			disk.LockedBaselineNano = wm.LockedBaselineNano
			disk.PricingPolicyHash = wm.PricingPolicyHash
			disk.LegacyFloorPending = false
		} else {
			disk.LegacyFloorPending = true
		}
	}

	// Legacy protocol causal-first migration (hasDisk && CausalProtocolVersion == 0).
	if hasDisk && disk.CausalProtocolVersion == 0 {
		// Pre-upgrade CostState files with non-empty LockedUsage lacked the explicit HasAuthoritativeModelUsage flag.
		if !disk.HasAuthoritativeModelUsage && len(disk.LockedUsage) > 0 {
			disk.HasAuthoritativeModelUsage = true
		}
		if hasWM {
			if disk.BoundChannelHost == "" && wm.BoundChannelHost != "" {
				disk.BoundChannelHost = wm.BoundChannelHost
			}
			if wm.ConfigSeq > disk.ConfigSeq {
				disk.ConfigSeq = wm.ConfigSeq
			}
			if len(disk.PendingLedgerCommits) > 0 {
				if !isPendingQueueAnchoredToHead(disk.PendingLedgerCommits, wm.LastAppliedCommitID) {
					disk.PendingLedgerCommits = nil
					disk.LastOutboxCommitID = wm.LastAppliedCommitID
					legacyReanchored = true
				}
			} else {
				channelConflict := disk.BoundChannelHost != "" && wm.BoundChannelHost != "" &&
					!strings.EqualFold(disk.BoundChannelHost, wm.BoundChannelHost)
				if (disk.LastOutboxCommitID != "" && disk.LastOutboxCommitID != wm.LastAppliedCommitID) || channelConflict {
					if channelConflict {
						disk.BoundChannelHost = wm.BoundChannelHost
					}
					disk.LastOutboxCommitID = wm.LastAppliedCommitID
					legacyReanchored = true
				}
			}
		} else {
			// Ledger has no watermark for this session: preserve valid initial queue [prev==""],
			// and recover legacy mis-acked first commit (empty queue + non-empty LastOutboxCommitID,
			// or queue whose head has non-empty PrevCommitID).
			if len(disk.PendingLedgerCommits) == 0 && disk.LastOutboxCommitID != "" {
				disk.LastOutboxCommitID = ""
				legacyReanchored = true
			} else if len(disk.PendingLedgerCommits) > 0 && !isPendingQueueAnchoredToHead(disk.PendingLedgerCommits, "") {
				disk.PendingLedgerCommits = nil
				disk.LastOutboxCommitID = ""
				legacyReanchored = true
			}
		}
	} else if hasDisk && hasWM && wm.ConfigSeq > disk.ConfigSeq {
		disk.ConfigSeq = wm.ConfigSeq
	}

	hasEffectiveDisk := hasDisk || recoveredFromLedger
	if hasEffectiveDisk {
		cand.BaselineAccountingVersion = disk.PiUsageAccountingVersion
	}

	sourceGen := uint64(1)
	stateRev := uint64(0)
	leafID := ""
	branchDepth := 0
	branchPathHash := ""
	if hasEffectiveDisk {
		if disk.SourceGen > 0 {
			sourceGen = disk.SourceGen
		}
		stateRev = disk.StateRevision
		leafID = disk.LastLeafEntryID
		branchDepth = disk.LastBranchDepth
		branchPathHash = disk.LastBranchPathHash
	}

	isFullRebuild := false

	// 4. Pi monotonic revision & forward/reverse ancestry adjudication (Rule 3 STRICTLY before Rule 4),
	//    plus non-Pi low-SourceGen rejection guard.
	if hostID == "pi" {
		if state.BranchProof == nil {
			if hasEffectiveDisk && disk.StateRevision > 0 {
				// Fail-closed when Pi drops BranchProof after an established revision.
				cand.RejectedByAncestry = true
				cand.NeedAuthoritativeResync = true
				cand.SessionStateRevision = disk.StateRevision
				cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
				cand.SessionLeafEntryID = disk.LastLeafEntryID
				cand.SessionAccountingVersion = disk.PiUsageAccountingVersion
				r.populateRejectedFallback(&cand, disk, state, nowUTC)
				return cand
			}
		} else {
			bp := state.BranchProof
			if !hasEffectiveDisk || disk.StateRevision == 0 {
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
					// Rule 1: Same-leaf resume -> zero SourceGen bump.
					// If client's cached base anchor disagrees with authoritative disk (e.g. same rev
					// different leaf, or client rev ahead/behind disk), trigger authoritative resync!
					if bp.BaseStateRevision != disk.StateRevision || bp.BaseLeafEntryID != disk.LastLeafEntryID {
						cand.NeedAuthoritativeResync = true
						cand.SessionStateRevision = disk.StateRevision
						cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
						cand.SessionLeafEntryID = disk.LastLeafEntryID
						cand.SessionAccountingVersion = disk.PiUsageAccountingVersion
						r.populateRejectedFallback(&cand, disk, state, nowUTC)
						return cand
					}
					sourceGen = maxUint64(1, disk.SourceGen)
					stateRev = disk.StateRevision
					leafID = disk.LastLeafEntryID
					branchDepth = disk.LastBranchDepth
					branchPathHash = disk.LastBranchPathHash

				case sameBranchAdvance:
					// Rule 2: Same-branch advance across any depth -> StateRevision++, SourceGen unchanged.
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
					cand.NeedAuthoritativeResync = true
					cand.SessionStateRevision = disk.StateRevision
					cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
					cand.SessionLeafEntryID = disk.LastLeafEntryID
					cand.SessionAccountingVersion = disk.PiUsageAccountingVersion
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
					cand.NeedAuthoritativeResync = true
					cand.SessionStateRevision = disk.StateRevision
					cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
					cand.SessionLeafEntryID = disk.LastLeafEntryID
					cand.SessionAccountingVersion = disk.PiUsageAccountingVersion
					r.populateRejectedFallback(&cand, disk, state, nowUTC)
					return cand
				}
			}
		}
	} else if state.SourceGen > 0 {
		if hasEffectiveDisk && state.SourceGen < disk.SourceGen {
			// Reject stale lower SourceGen on non-Pi hosts!
			cand.RejectedByAncestry = true
			cand.SessionStateRevision = disk.StateRevision
			cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
			cand.SessionLeafEntryID = disk.LastLeafEntryID
			r.populateRejectedFallback(&cand, disk, state, nowUTC)
			return cand
		}
		if hasEffectiveDisk && state.SourceGen > disk.SourceGen {
			isFullRebuild = true
			sourceGen = state.SourceGen
		} else if !hasEffectiveDisk {
			sourceGen = state.SourceGen
		} else {
			sourceGen = maxUint64(disk.SourceGen, state.SourceGen)
		}
	}

	cand.SessionStateRevision = stateRev
	cand.SessionSourceGen = sourceGen
	cand.SessionLeafEntryID = leafID

	// 4b. Reject legacy v0 Pi client downgrade against an already-migrated v2 session (fail-closed freeze).
	if hostID == "pi" && hasEffectiveDisk && disk.PiUsageAccountingVersion >= 2 && state.PiUsageAccountingVersion < 2 {
		cand.RejectedByAncestry = true
		cand.ShouldCommit = false
		cand.NeedAuthoritativeResync = false
		cand.SessionStateRevision = disk.StateRevision
		cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
		cand.SessionLeafEntryID = disk.LastLeafEntryID
		cand.SessionAccountingVersion = disk.PiUsageAccountingVersion
		r.populateRejectedFallback(&cand, disk, state, nowUTC)
		return cand
	}

	// 4c. Global dropped-attribution read-only freeze (ModelUsageIncomplete && len(ModelUsage)==0):
	// NEVER fall back to active-model aggregate repricing, NEVER advance anchor/watermark/Outbox,
	// and NEVER trigger a resync loop (covers migrated v2, migrating v0, and brand-new sessions).
	if state.ModelUsageIncomplete && len(state.ModelUsage) == 0 {
		cand.ShouldCommit = false
		cand.NeedAuthoritativeResync = false
		if hasEffectiveDisk {
			cand.SessionStateRevision = disk.StateRevision
			cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
			cand.SessionLeafEntryID = disk.LastLeafEntryID
			cand.SessionAccountingVersion = disk.PiUsageAccountingVersion
			r.populateRejectedFallback(&cand, disk, state, nowUTC)
		} else {
			cand.SessionStateRevision = 0
			cand.SessionSourceGen = 0
			cand.SessionLeafEntryID = ""
			cand.SessionAccountingVersion = 0
			if state.Cost != nil && state.Cost.HasSession &&
				!math.IsNaN(state.Cost.SessionUSD) && !math.IsInf(state.Cost.SessionUSD, 0) && state.Cost.SessionUSD >= 0 {
				cand.HasSession = true
				cand.SessionUSD = state.Cost.SessionUSD
				cand.SessionNano = int64(math.Round(state.Cost.SessionUSD * 1e9))
				cand.Source = "host"
				cand.TrustTier = 3
				cand.Estimated = false
			}
			r.fillLedgerSummaryOnly(&cand, nowUTC)
		}
		return cand
	}

	// 5. Compute effective pricing policy digest (STRICTLY 5 price fields + channelMultipliers + cost.source)
	//    and apply empty-channel inheritance + channel conflict pre-guard.
	pricingPolicyHash := hashPricingPolicy(prof.Pricing, prof.Cost.Source)
	if configFileHash == "" {
		configFileHash = pricingPolicyHash
	}
	boundChannel := strings.ToLower(strings.TrimSpace(state.GatewayHost))
	if boundChannel == "" && hasEffectiveDisk && disk.BoundChannelHost != "" {
		boundChannel = disk.BoundChannelHost
	}
	if hasEffectiveDisk && disk.BoundChannelHost != "" && boundChannel != "" &&
		!strings.EqualFold(disk.BoundChannelHost, boundChannel) {
		// Anti-ping-pong pre-guard: preserve bound channel host for the session.
		boundChannel = disk.BoundChannelHost
	}

	prevPolicyHash := disk.PricingPolicyHash
	if prevPolicyHash == "" {
		prevPolicyHash = disk.ConfigFileHash
	}
	policyChanged := hasEffectiveDisk && prevPolicyHash != "" && prevPolicyHash != pricingPolicyHash

	// 6. Gather current 10-dimensional per-model usage (distinguishing authoritative vs aggregate).
	curUsage, hasAuthoritativeModelUsage := extractCanonicalModelUsage(state)

	// 6b. Pi v0 -> v2 exact paid-prefix migration (non-fork, authoritative disk, v0 -> v2).
	needsPiV2Migration := !isFullRebuild && !policyChanged &&
		hostID == "pi" && hasEffectiveDisk && !disk.LegacyFloorPending &&
		disk.HasAuthoritativeModelUsage &&
		disk.PiUsageAccountingVersion < 2 && state.PiUsageAccountingVersion >= 2

	freezePiMigration := func(resync bool, targets map[string][10]int64) CostEvalCandidate {
		cand.ShouldCommit = false
		cand.NeedAuthoritativeResync = resync
		cand.SessionMigrationPrefixTargets = clonePrefixTargetsMap(targets)
		cand.SessionStateRevision = disk.StateRevision
		cand.SessionSourceGen = maxUint64(1, disk.SourceGen)
		cand.SessionLeafEntryID = disk.LastLeafEntryID
		cand.SessionAccountingVersion = disk.PiUsageAccountingVersion
		r.populateRejectedFallback(&cand, disk, state, nowUTC)
		return cand
	}

	evalDisk := disk
	var piMigratedLockedUsage map[string]hud.ModelTokenUsage
	if needsPiV2Migration {
		if state.PiMigration != nil && state.PiMigration.BudgetExceeded {
			return freezePiMigration(false, nil)
		}
		if hasPiModelKeyHashCollision(curUsage, disk.LockedUsage) {
			return freezePiMigration(false, nil)
		}
		if !hasAuthoritativeModelUsage || state.ModelUsageIncomplete || state.PiMigration == nil || state.PiMigration.Incomplete {
			return freezePiMigration(true, nil)
		}
		recal, missingTargets, failClosed := computePiV2RecalibratedLockedUsage(disk.LockedUsage, curUsage, state.PiMigration)
		if failClosed {
			return freezePiMigration(false, nil)
		}
		if len(missingTargets) > 0 {
			return freezePiMigration(true, missingTargets)
		}
		piMigratedLockedUsage = recal
		evalDisk = disk
		evalDisk.LockedUsage = recal
	}

	canIncrementalLock := hasEffectiveDisk &&
		!disk.LegacyFloorPending &&
		disk.HasAuthoritativeModelUsage &&
		hasAuthoritativeModelUsage &&
		!isFullRebuild &&
		!policyChanged

	calcNano, calcTier, calcSource, calcEstimated, calcFound, hasUnknown, pricedUsage, rawLockedBasePlusDelta := evaluateEngineCost(
		curUsage,
		evalDisk,
		canIncrementalLock,
		layout.EnsureInternalModelSanitized(state.Model.Provider, "provider"),
		boundChannel,
		domainOverrides,
		prof.Pricing.ChannelMultipliers,
		catalogPtr,
	)
	cand.HasUnknownModel = hasUnknown

	// 7. Resolve cost.source tri-state ("auto" | "host" | "catalog") FIRST, then apply legacy floor / monotonicity.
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
			useCalc = true
		} else if hostHasCost {
			useHost = true
		} else if calcFound {
			useCalc = true
		}
	}

	// Pi v0 -> v2 migration requires authoritative calculation (!useCalc || !calcFound freezes anchor until ready).
	if needsPiV2Migration && (!useCalc || !calcFound) {
		return freezePiMigration(true, nil)
	}

	var selectedNano int64
	switch {
	case useCalc:
		cand.HasSession = true
		selectedNano = calcNano
		cand.Source = calcSource
		cand.TrustTier = calcTier
		cand.Estimated = calcEstimated || hasUnknown
	case useHost:
		cand.HasSession = true
		selectedNano = hostNano
		cand.Source = "host"
		cand.TrustTier = 3
		cand.Estimated = false
	default:
		if hasEffectiveDisk && (disk.AccumulatedNano > 0 || disk.LastPricingSource != "") {
			cand.HasSession = true
			selectedNano = disk.AccumulatedNano
			cand.Source = disk.LastPricingSource
			cand.TrustTier = disk.LastTrustTier
			cand.Estimated = disk.HasUnknownModel || disk.LastPricingSource == "catalog" || disk.LastPricingSource == "builtin"
		} else {
			r.fillLedgerSummaryOnly(&cand, nowUTC)
			return cand
		}
	}

	// Bidirectional authoritative <-> aggregate transitions, $0 baseline fidelity, and legacy floor graduation.
	isCompleteAuthoritativeUsage := hasAuthoritativeModelUsage && !state.ModelUsageIncomplete && !hasUnknown
	effectiveNano := selectedNano

	var nextLockedUsage map[string]hud.ModelTokenUsage
	nextHasAuth := false
	nextHasLockedBase := false
	var nextLockedBaseNano int64
	nextLegacyFloor := false
	nextRecoveryVer := 1
	nextAccountingVer := disk.PiUsageAccountingVersion

	switch {
	case isFullRebuild || policyChanged:
		nextLegacyFloor = false
		if hasAuthoritativeModelUsage && calcFound && useCalc && !state.ModelUsageIncomplete {
			nextLockedUsage = cloneModelUsageMap(pricedUsage)
			nextHasAuth = true
			nextHasLockedBase = true
			nextLockedBaseNano = calcNano
			if hostID == "pi" && state.PiUsageAccountingVersion > nextAccountingVer {
				nextAccountingVer = state.PiUsageAccountingVersion
			}
		}

	case hasEffectiveDisk && disk.LegacyFloorPending:
		if effectiveNano < disk.AccumulatedNano {
			effectiveNano = disk.AccumulatedNano
		}
		if isCompleteAuthoritativeUsage && calcFound && useCalc && calcNano >= effectiveNano {
			nextLegacyFloor = false
			nextLockedUsage = cloneModelUsageMap(pricedUsage)
			nextHasAuth = true
			nextHasLockedBase = true
			nextLockedBaseNano = calcNano
			nextRecoveryVer = 1
			if hostID == "pi" && state.PiUsageAccountingVersion > nextAccountingVer {
				nextAccountingVer = state.PiUsageAccountingVersion
			}
		} else {
			nextLegacyFloor = true
			nextRecoveryVer = 0
		}

	case !hasAuthoritativeModelUsage:
		// Aggregate-only observation: preserve any existing authoritative LockedUsage/$0 baseline untouched,
		// and NEVER write aggregate tokens into LockedUsage!
		if hasEffectiveDisk && effectiveNano < disk.AccumulatedNano {
			effectiveNano = disk.AccumulatedNano
		}
		if hasEffectiveDisk && disk.HasAuthoritativeModelUsage {
			nextLockedUsage = cloneModelUsageMap(disk.LockedUsage)
			nextHasAuth = true
			nextHasLockedBase = disk.HasLockedBaselineNano
			nextLockedBaseNano = disk.LockedBaselineNano
		}

	case hasEffectiveDisk && disk.HasAuthoritativeModelUsage:
		// Authoritative -> Authoritative incremental lock-in (uses LockedBaselineNano so $0 baseline is preserved!).
		if useCalc {
			if effectiveNano < disk.AccumulatedNano {
				effectiveNano = disk.AccumulatedNano
			}
			baseLocked := disk.LockedUsage
			if needsPiV2Migration {
				baseLocked = piMigratedLockedUsage
				nextAccountingVer = state.PiUsageAccountingVersion
			}
			nextLockedUsage = mergeModelUsageMax(baseLocked, pricedUsage)
			nextHasAuth = true
			nextHasLockedBase = true
			nextLockedBaseNano = rawLockedBasePlusDelta
		} else {
			if effectiveNano < disk.AccumulatedNano {
				effectiveNano = disk.AccumulatedNano
			}
			nextLockedUsage = cloneModelUsageMap(disk.LockedUsage)
			nextHasAuth = true
			nextHasLockedBase = disk.HasLockedBaselineNano
			nextLockedBaseNano = disk.LockedBaselineNano
		}

	default:
		// First authoritative build OR Aggregate -> Authoritative transition.
		if hasEffectiveDisk && effectiveNano < disk.AccumulatedNano {
			effectiveNano = disk.AccumulatedNano
		}
		if useCalc && calcFound && !state.ModelUsageIncomplete {
			if !hasEffectiveDisk {
				// First authoritative build: lock ONLY priced models (never unpriced unknown models!).
				nextLockedUsage = cloneModelUsageMap(pricedUsage)
				nextHasAuth = true
				nextHasLockedBase = true
				nextLockedBaseNano = calcNano
				if hostID == "pi" && state.PiUsageAccountingVersion > nextAccountingVer {
					nextAccountingVer = state.PiUsageAccountingVersion
				}
			} else if isCompleteAuthoritativeUsage && calcNano >= effectiveNano {
				// Aggregate -> Authoritative graduation once complete authoritative usage reaches watermark.
				nextLockedUsage = cloneModelUsageMap(pricedUsage)
				nextHasAuth = true
				nextHasLockedBase = true
				nextLockedBaseNano = calcNano
				if hostID == "pi" && state.PiUsageAccountingVersion > nextAccountingVer {
					nextAccountingVer = state.PiUsageAccountingVersion
				}
			}
		}
	}

	cand.SessionNano = effectiveNano
	cand.SessionUSD = float64(effectiveNano) / 1e9
	cand.SessionAccountingVersion = nextAccountingVer

	// 8. Build next CostState and causal FIFO Outbox entries (in-memory only; zero disk writes here).
	if sessionID != "" {
		nextState := port.CostState{
			SchemaVersion:              costStateSchemaVersion,
			SanitizationVersion:        costStateSanitizationVer,
			CausalProtocolVersion:      costStateCausalProtoVer,
			HostID:                     hostID,
			SessionID:                  sessionID,
			SourceGen:                  sourceGen,
			StateRevision:              stateRev,
			LastLeafEntryID:            leafID,
			LastBranchDepth:            branchDepth,
			LastBranchPathHash:         branchPathHash,
			BoundChannelHost:           boundChannel,
			ConfigDomainKey:            configDomainKey,
			ConfigFileHash:             configFileHash,
			PricingPolicyHash:          pricingPolicyHash,
			ConfigSeq:                  disk.ConfigSeq,
			LockedUsage:                nextLockedUsage,
			HasAuthoritativeModelUsage: nextHasAuth,
			HasLockedBaselineNano:      nextHasLockedBase,
			LockedBaselineNano:         nextLockedBaseNano,
			LegacyFloorPending:         nextLegacyFloor,
			AccumulatedNano:            cand.SessionNano,
			HasUnknownModel:            cand.HasUnknownModel,
			LastPricingSource:          cand.Source,
			LastTrustTier:              cand.TrustTier,
			LastOutboxCommitID:         disk.LastOutboxCommitID,
			PendingLedgerCommits:       append([]port.LedgerOutboxEntry(nil), disk.PendingLedgerCommits...),
			PiUsageAccountingVersion:   nextAccountingVer,
			UpdatedAtUnix:              nowUTC.Unix(),
		}

		utcDay := nowUTC.Format("2006-01-02")
		pendingHasStaleDigest := false
		if len(nextState.PendingLedgerCommits) > 0 && configFileHash != "" {
			lastPend := nextState.PendingLedgerCommits[len(nextState.PendingLedgerCommits)-1]
			if lastPend.ConfigFileHash != "" && lastPend.ConfigFileHash != configFileHash {
				pendingHasStaleDigest = true
			}
		}
		lockedUsageChanged := nextHasAuth && !modelUsageMapsEqual(nextLockedUsage, disk.LockedUsage)
		lockedBaseChanged := nextHasLockedBase && (!disk.HasLockedBaselineNano || nextLockedBaseNano != disk.LockedBaselineNano)
		channelBoundChanged := boundChannel != "" && !strings.EqualFold(boundChannel, disk.BoundChannelHost)
		accountingVerChanged := nextAccountingVer > disk.PiUsageAccountingVersion || (hasWM && nextAccountingVer > wm.PiUsageAccountingVersion)
		needsRecoveryCheckpoint := (hasWM && nextRecoveryVer > wm.RecoveryBaselineVersion) ||
			(nextHasAuth && !disk.HasAuthoritativeModelUsage) ||
			lockedUsageChanged ||
			lockedBaseChanged ||
			channelBoundChanged ||
			accountingVerChanged

		needsNewCommit := !hasEffectiveDisk ||
			recoveredFromLedger ||
			legacyReanchored ||
			pendingHasStaleDigest ||
			needsRecoveryCheckpoint ||
			cand.SessionNano != disk.AccumulatedNano ||
			sourceGen != disk.SourceGen ||
			stateRev != disk.StateRevision ||
			policyChanged ||
			cand.TrustTier > disk.LastTrustTier ||
			(hasEffectiveDisk && configFileHash != "" && disk.ConfigFileHash != "" && configFileHash != disk.ConfigFileHash)

		if needsNewCommit {
			prevID := nextState.LastOutboxCommitID
			commitID := buildOutboxCommitID(hostID, sessionID, utcDay, sourceGen, stateRev, cand.SessionNano, configFileHash, pricingPolicyHash, prevID, nextRecoveryVer, nextLockedUsage, nextHasLockedBase, nextLockedBaseNano, boundChannel, nextAccountingVer)
			forceFlush := isFullRebuild || policyChanged || pendingHasStaleDigest || legacyReanchored ||
				(hasEffectiveDisk && cand.SessionNano < disk.AccumulatedNano)
			entry := port.LedgerOutboxEntry{
				CommitID:                   commitID,
				PrevCommitID:               prevID,
				SessionID:                  ledgerSID,
				UTCDay:                     utcDay,
				TotalNano:                  cand.SessionNano,
				TrustTier:                  cand.TrustTier,
				SourceGen:                  sourceGen,
				ConfigDomainKey:            configDomainKey,
				ConfigFileHash:             configFileHash,
				PrevConfigFileHash:         disk.ConfigFileHash,
				ConfigSeq:                  disk.ConfigSeq,
				BoundChannelHost:           boundChannel,
				RecoveryBaselineVersion:    nextRecoveryVer,
				LockedUsage:                cloneModelUsageMap(nextLockedUsage),
				HasAuthoritativeModelUsage: nextHasAuth,
				HasLockedBaselineNano:      nextHasLockedBase,
				LockedBaselineNano:         nextLockedBaseNano,
				PricingPolicyHash:          pricingPolicyHash,
				StateRevision:              stateRev,
				LastLeafEntryID:            leafID,
				LastBranchDepth:            branchDepth,
				LastBranchPathHash:         branchPathHash,
				PiUsageAccountingVersion:   nextAccountingVer,
				CreatedAtUnix:              nowUTC.Unix(),
				ForceFlush:                 forceFlush,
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
					CommitID:                   e.CommitID,
					PrevCommitID:               e.PrevCommitID,
					SessionID:                  cSID,
					UTCDay:                     e.UTCDay,
					TotalNano:                  e.TotalNano,
					TrustTier:                  e.TrustTier,
					SourceGen:                  e.SourceGen,
					ConfigDomainKey:            e.ConfigDomainKey,
					ConfigFileHash:             e.ConfigFileHash,
					PrevConfigFileHash:         e.PrevConfigFileHash,
					ConfigSeq:                  e.ConfigSeq,
					BoundChannelHost:           e.BoundChannelHost,
					RecoveryBaselineVersion:    e.RecoveryBaselineVersion,
					LockedUsage:                cloneModelUsageMap(e.LockedUsage),
					HasAuthoritativeModelUsage: e.HasAuthoritativeModelUsage,
					HasLockedBaselineNano:      e.HasLockedBaselineNano,
					LockedBaselineNano:         e.LockedBaselineNano,
					PricingPolicyHash:          e.PricingPolicyHash,
					StateRevision:              e.StateRevision,
					LastLeafEntryID:            e.LastLeafEntryID,
					LastBranchDepth:            e.LastBranchDepth,
					LastBranchPathHash:         e.LastBranchPathHash,
					PiUsageAccountingVersion:   e.PiUsageAccountingVersion,
					ForceFlush:                 e.ForceFlush,
				})
			}
			cand.PendingOutboxToApply = commits
		}

		stateChanged := !hasDisk ||
			needsNewCommit ||
			disk.CausalProtocolVersion < costStateCausalProtoVer ||
			disk.SanitizationVersion < costStateSanitizationVer ||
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
	res, err := r.CommitCandidateWithResult(cand, now)
	return res.TodayUSD, res.WeekUSD, err
}

// CommitCandidateWithResult executes CAS-protected CostState persistence and causal Outbox replay,
// returning explicit CostStatePersisted and CommitConflict metadata for authoritative Pi publishing.
func (r *CostResolver) CommitCandidateWithResult(cand CostEvalCandidate, now time.Time) (CostCommitResult, error) {
	if now.IsZero() {
		now = time.Now()
	}
	nowUTC := now.UTC()
	out := CostCommitResult{
		TodayUSD:                 cand.TodayUSD,
		WeekUSD:                  cand.WeekUSD,
		SessionStateRevision:     cand.SessionStateRevision,
		SessionSourceGen:         cand.SessionSourceGen,
		SessionLeafEntryID:       cand.SessionLeafEntryID,
		SessionAccountingVersion: cand.SessionAccountingVersion,
	}

	if r == nil || cand.RejectedByAncestry || cand.NeedAuthoritativeResync || !cand.ShouldCommit {
		if r != nil && r.ledger != nil {
			t, w, _ := r.ledger.Summarize(nowUTC)
			out.TodayUSD, out.WeekUSD = t, w
		}
		return out, nil
	}

	resetOutToBaseline := func(c CostEvalCandidate) {
		if c.ExpectedBaseline.HasDisk {
			out.SessionStateRevision = c.ExpectedBaseline.StateRevision
			out.SessionSourceGen = c.ExpectedBaseline.SourceGen
			out.SessionLeafEntryID = c.ExpectedBaseline.LastLeafEntryID
			out.SessionAccountingVersion = c.BaselineAccountingVersion
		} else {
			out.SessionStateRevision = 0
			out.SessionSourceGen = 0
			out.SessionLeafEntryID = ""
			out.SessionAccountingVersion = 0
		}
	}

	// Acquire a single outer L2 shared cache lease spanning Save -> ApplyOutboxBatch -> AckOutbox.
	if r.cacheLease != nil {
		unlock, acquired, lErr := r.cacheLease.TryAcquireCacheSharedLease()
		if lErr != nil {
			r.recordPersistenceError("cost_resolver.lease", lErr)
			resetOutToBaseline(cand)
			return out, lErr
		}
		if !acquired {
			resetOutToBaseline(cand)
			return out, nil
		}
		defer unlock()
	}

	cur := cand
	for attempt := 0; attempt <= maxNonPiCASRetries; attempt++ {
		// Async policy verifier check BEFORE persisting to disk: abort stale process cleanly!
		if pv := r.getPolicyVerifier(); pv != nil && cur.ConfigDomainKey != "" && cur.ConfigFileHash != "" {
			if liveHash, valid := pv.VerifyCurrentFileHash(cur.ConfigDomainKey); !valid || liveHash != cur.ConfigFileHash {
				resetOutToBaseline(cur)
				if r.ledger != nil {
					t, w, _ := r.ledger.Summarize(nowUTC)
					out.TodayUSD, out.WeekUSD = t, w
				}
				return out, nil
			}
		}

		// 1. Atomically persist CostState with its causal PendingLedgerCommits Outbox FIRST.
		if r.costState != nil && cur.NextCostState != nil {
			if condStore, ok := r.costState.(port.ConditionalCostStateStore); ok {
				saved, conflict, latest, sErr := condStore.SaveIfBaselineMatches(cur.ExpectedBaseline, *cur.NextCostState, nowUTC)
				if sErr != nil {
					r.recordPersistenceError("cost_state.save", sErr)
					resetOutToBaseline(cur)
					return out, sErr
				}
				if conflict {
					if cur.HostID == "pi" {
						// Pi conflict: NEVER overwrite blindly or leak unpersisted candidate values;
						// unconditionally report authoritative disk anchor (zeroing if latest is empty).
						out.CommitConflict = true
						out.CostStatePersisted = false
						out.SessionStateRevision = latest.StateRevision
						if latest.StateRevision > 0 || latest.LastLeafEntryID != "" || latest.SourceGen > 0 {
							out.SessionSourceGen = maxUint64(1, latest.SourceGen)
						} else {
							out.SessionSourceGen = 0
						}
						out.SessionLeafEntryID = latest.LastLeafEntryID
						out.SessionAccountingVersion = latest.PiUsageAccountingVersion
						if r.ledger != nil {
							t, w, _ := r.ledger.Summarize(nowUTC)
							out.TodayUSD, out.WeekUSD = t, w
						}
						return out, nil
					}
					// Non-Pi conflict: bounded recompute against latest disk state (up to 3 retries).
					if attempt < maxNonPiCASRetries && cur.recomputeState != nil {
						recomputed := r.EvaluateReadOnlyWithPolicy(cur.recomputeState, cur.recomputeProf, cur.ConfigDomainKey, cur.ConfigFileHash, nowUTC)
						if recomputed.RejectedByAncestry || recomputed.NeedAuthoritativeResync || !recomputed.ShouldCommit {
							out.TodayUSD, out.WeekUSD = recomputed.TodayUSD, recomputed.WeekUSD
							out.SessionStateRevision = recomputed.SessionStateRevision
							out.SessionSourceGen = recomputed.SessionSourceGen
							out.SessionLeafEntryID = recomputed.SessionLeafEntryID
							return out, nil
						}
						cur = recomputed
						continue
					}
					out.CommitConflict = true
					resetOutToBaseline(cur)
					return out, nil
				}
				if !saved {
					// Lease not acquired (uninstall in progress): degrade with 0 writes.
					resetOutToBaseline(cur)
					return out, nil
				}
				out.CostStatePersisted = true
				out.SessionStateRevision = cur.SessionStateRevision
				out.SessionSourceGen = cur.SessionSourceGen
				out.SessionLeafEntryID = cur.SessionLeafEntryID
				out.SessionAccountingVersion = cur.SessionAccountingVersion
			} else {
				if sErr := r.costState.Save(*cur.NextCostState, nowUTC); sErr != nil {
					r.recordPersistenceError("cost_state.save", sErr)
					resetOutToBaseline(cur)
					return out, sErr
				}
				out.CostStatePersisted = true
			}
		} else {
			out.CostStatePersisted = true
		}

		// 2. Apply pending causal Outbox batch to CostLedger v2 (or fallback to basic LedgerStore).
		if r.ledger != nil {
			if vLedger, ok := r.ledger.(port.VersionedLedgerStore); ok && len(cur.PendingOutboxToApply) > 0 {
				acked, tUSD, wUSD, aErr := vLedger.ApplyOutboxBatch(cur.PendingOutboxToApply, nowUTC)
				out.TodayUSD, out.WeekUSD = tUSD, wUSD
				if aErr != nil {
					r.recordPersistenceError("cost_ledger.apply_outbox", aErr)
					return out, aErr
				}
				if r.costState != nil && len(acked) > 0 {
					if ackErr := r.costState.AckOutbox(cur.HostID, cur.SessionID, acked, nowUTC); ackErr != nil {
						r.recordPersistenceError("cost_state.ack_outbox", ackErr)
						return out, ackErr
					}
				}
				return out, nil
			}
			if cur.HasSession && cur.SessionID != "" {
				tUSD, wUSD, lErr := r.ledger.RecordAndSummarize(ledgerSessionKey(cur.HostID, cur.SessionID), cur.SessionUSD, nowUTC)
				out.TodayUSD, out.WeekUSD = tUSD, wUSD
				if lErr != nil {
					r.recordPersistenceError("cost_ledger.record", lErr)
				}
				return out, lErr
			}
			t, w, _ := r.ledger.Summarize(nowUTC)
			out.TodayUSD, out.WeekUSD = t, w
			return out, nil
		}

		out.TodayUSD, out.WeekUSD = cur.TodayUSD, cur.WeekUSD
		return out, nil
	}

	return out, nil
}

func isPendingQueueAnchoredToHead(pending []port.LedgerOutboxEntry, headID string) bool {
	if len(pending) == 0 {
		return true
	}
	// Verify internal continuity first.
	for i := 1; i < len(pending); i++ {
		if pending[i].PrevCommitID != pending[i-1].CommitID {
			return false
		}
	}
	if pending[0].PrevCommitID == headID {
		return true
	}
	if headID == "" {
		return false
	}
	for _, e := range pending {
		if e.CommitID == headID {
			return true
		}
	}
	return false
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
) (totalNano int64, trustTier int, source string, estimated bool, found bool, hasUnknown bool, pricedUsage map[string]hud.ModelTokenUsage, rawLockedBasePlusDelta int64) {
	if len(curUsage) == 0 {
		return 0, 0, "", false, false, false, nil, 0
	}

	keys := make([]string, 0, len(curUsage))
	for m := range curUsage {
		keys = append(keys, m)
	}
	sort.Strings(keys)

	var baseNano int64
	if incrementalLock {
		if disk.HasLockedBaselineNano {
			baseNano = disk.LockedBaselineNano
		} else {
			baseNano = disk.AccumulatedNano
		}
		if disk.LastTrustTier > 0 {
			trustTier = disk.LastTrustTier
		}
		if disk.LastPricingSource != "" {
			source = disk.LastPricingSource
		}
		if disk.HasLockedBaselineNano || disk.AccumulatedNano > 0 || len(disk.LockedUsage) > 0 {
			found = true
		}
	}

	var deltaTotalNano int64
	anyPriced := false
	anyTier4 := false
	anyEstimated := false
	bestTier := 0
	bestSource := ""
	pricedUsage = make(map[string]hud.ModelTokenUsage, len(curUsage))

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
		pricedUsage[modelID] = usage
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
		return 0, 0, "unknown", true, false, hasUnknown, nil, 0
	}

	rawLockedBasePlusDelta = baseNano + deltaTotalNano
	if rawLockedBasePlusDelta < 0 {
		rawLockedBasePlusDelta = 0
	}
	totalNano = rawLockedBasePlusDelta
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
	return totalNano, trustTier, source, estimated, true, hasUnknown, pricedUsage, rawLockedBasePlusDelta
}

func extractCanonicalModelUsage(state *hud.CanonicalState) (usage map[string]hud.ModelTokenUsage, authoritative bool) {
	if len(state.ModelUsage) > 0 {
		keys := make([]string, 0, len(state.ModelUsage))
		for k := range state.ModelUsage {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(map[string]hud.ModelTokenUsage, len(state.ModelUsage))
		for _, k := range keys {
			sk := layout.EnsureInternalModelSanitized(k, "model")
			if sk == "" {
				continue
			}
			v := state.ModelUsage[k]
			if prev, exists := out[sk]; exists {
				out[sk] = prev.Add(v)
			} else {
				out[sk] = v
			}
		}
		if len(out) > 0 {
			return out, true
		}
	}
	if state.ModelUsageIncomplete && len(state.ModelUsage) == 0 {
		return nil, false
	}
	if state.Tokens == nil {
		return nil, false
	}
	modelID := layout.EnsureInternalModelSanitized(strings.TrimSpace(state.Model.ID), "model")
	if modelID == "" {
		modelID = layout.EnsureInternalModelSanitized(strings.TrimSpace(state.Model.DisplayName), "model")
	}
	if modelID == "" {
		return nil, false
	}
	uncached := state.Tokens.Input
	if state.Tokens.HasUncachedInput {
		uncached = state.Tokens.UncachedInput
	}
	vec := hud.TokenPricingVector{
		UncachedInput: maxInt64Cost(0, uncached),
		Output:        maxInt64Cost(0, state.Tokens.Output),
		CacheRead:     maxInt64Cost(0, state.Tokens.CacheRead),
		CacheWrite5m:  maxInt64Cost(0, state.Tokens.CacheWrite),
	}
	if vec.IsZero() {
		return nil, false
	}
	return map[string]hud.ModelTokenUsage{
		modelID: {Normal: vec},
	}, false
}

func configOverridesToDomain(in map[string]config.PricingOverrideSpec) map[string]pricing.PriceOverride {
	if len(in) == 0 {
		return nil
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]pricing.PriceOverride, len(in))
	for _, k := range keys {
		v := in[k]
		sk := layout.SanitizeExternalModelIdentifier(k, "model")
		if sk == "" {
			continue
		}
		if _, exists := out[sk]; exists {
			continue
		}
		out[sk] = pricing.PriceOverride{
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

func buildOutboxCommitID(
	hostID, sessionID, utcDay string,
	sourceGen, stateRev uint64,
	totalNano int64,
	cfgHash, policyHash, prevID string,
	recoveryVer int,
	lockedUsage map[string]hud.ModelTokenUsage,
	hasLockedBase bool,
	lockedBaseNano int64,
	boundChannel string,
	accountingVer int,
) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%s|%d|%d|%d|%s|%s|%s|%d|%t|%d|%s|%d",
		hostID, sessionID, utcDay, sourceGen, stateRev, totalNano, cfgHash, policyHash, prevID, recoveryVer,
		hasLockedBase, lockedBaseNano, boundChannel, accountingVer)
	if len(lockedUsage) > 0 {
		keys := make([]string, 0, len(lockedUsage))
		for k := range lockedUsage {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			u := lockedUsage[k]
			fmt.Fprintf(&b, "|%s:%d,%d,%d,%d,%d/%d,%d,%d,%d,%d",
				k,
				u.Normal.UncachedInput, u.Normal.Output, u.Normal.CacheRead, u.Normal.CacheWrite5m, u.Normal.CacheWrite1h,
				u.LongContext.UncachedInput, u.LongContext.Output, u.LongContext.CacheRead, u.LongContext.CacheWrite5m, u.LongContext.CacheWrite1h)
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "c-" + hex.EncodeToString(sum[:10])
}

func modelUsageMapsEqual(a, b map[string]hud.ModelTokenUsage) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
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

func mergeModelUsageMax(base, add map[string]hud.ModelTokenUsage) map[string]hud.ModelTokenUsage {
	out := cloneModelUsageMap(base)
	if out == nil && len(add) > 0 {
		out = make(map[string]hud.ModelTokenUsage, len(add))
	}
	for k, v := range add {
		if prev, ok := out[k]; ok {
			out[k] = prev.Max(v)
		} else {
			out[k] = v
		}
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

func clonePrefixTargetsMap(in map[string][10]int64) map[string][10]int64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][10]int64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func piModelKeyHash(modelID string) string {
	sum := sha256.Sum256([]byte(modelID))
	return hex.EncodeToString(sum[:12])
}

func modelUsageTo10Tuple(u hud.ModelTokenUsage) [10]int64 {
	return [10]int64{
		u.Normal.UncachedInput,
		u.Normal.Output,
		u.Normal.CacheRead,
		u.Normal.CacheWrite5m,
		u.Normal.CacheWrite1h,
		u.LongContext.UncachedInput,
		u.LongContext.Output,
		u.LongContext.CacheRead,
		u.LongContext.CacheWrite5m,
		u.LongContext.CacheWrite1h,
	}
}

func piVectorHash(u hud.ModelTokenUsage) string {
	t := modelUsageTo10Tuple(u)
	s := fmt.Sprintf("pi-v0-target\x00%d,%d,%d,%d,%d,%d,%d,%d,%d,%d",
		t[0], t[1], t[2], t[3], t[4], t[5], t[6], t[7], t[8], t[9])
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func tokenVecLEQ(a, b hud.TokenPricingVector) bool {
	return a.UncachedInput >= 0 && a.UncachedInput <= b.UncachedInput &&
		a.Output >= 0 && a.Output <= b.Output &&
		a.CacheRead >= 0 && a.CacheRead <= b.CacheRead &&
		a.CacheWrite5m >= 0 && a.CacheWrite5m <= b.CacheWrite5m &&
		a.CacheWrite1h >= 0 && a.CacheWrite1h <= b.CacheWrite1h
}

func modelUsageLEQ(a, b hud.ModelTokenUsage) bool {
	return tokenVecLEQ(a.Normal, b.Normal) && tokenVecLEQ(a.LongContext, b.LongContext)
}

func hasPiModelKeyHashCollision(curUsage, lockedUsage map[string]hud.ModelTokenUsage) bool {
	seen := make(map[string]string, len(curUsage)+len(lockedUsage))
	check := func(m map[string]hud.ModelTokenUsage) bool {
		for k, v := range m {
			if v.IsZero() {
				continue
			}
			kh := piModelKeyHash(k)
			if prev, exists := seen[kh]; exists && prev != k {
				return true
			}
			seen[kh] = k
		}
		return false
	}
	return check(lockedUsage) || check(curUsage)
}

// validatePiPaidPrefixInvariants verifies all 5 mathematical invariants between a locked v0
// model vector (old), the branch's v2 base vector (v2Base), and a claimed paid prefix (paidV2).
func validatePiPaidPrefixInvariants(old, v2Base, paidV2 hud.ModelTokenUsage) bool {
	if !modelUsageLEQ(paidV2, v2Base) {
		return false
	}
	if paidV2.Normal.UncachedInput+paidV2.LongContext.UncachedInput != old.Normal.UncachedInput+old.LongContext.UncachedInput {
		return false
	}
	if paidV2.Normal.Output+paidV2.LongContext.Output != old.Normal.Output+old.LongContext.Output {
		return false
	}
	if paidV2.Normal.CacheRead+paidV2.LongContext.CacheRead != old.Normal.CacheRead+old.LongContext.CacheRead {
		return false
	}
	old1h := old.Normal.CacheWrite1h + old.LongContext.CacheWrite1h
	paid1h := paidV2.Normal.CacheWrite1h + paidV2.LongContext.CacheWrite1h
	if paid1h > old1h {
		return false
	}
	old5m := old.Normal.CacheWrite5m + old.LongContext.CacheWrite5m
	paid5m := paidV2.Normal.CacheWrite5m + paidV2.LongContext.CacheWrite5m
	diff5m := old5m - paid5m
	if diff5m < 0 || diff5m > old1h {
		return false
	}
	if !tokenVecLEQ(paidV2.LongContext, old.LongContext) {
		return false
	}
	return true
}

func computePiV2RecalibratedLockedUsage(
	lockedUsage map[string]hud.ModelTokenUsage,
	curUsage map[string]hud.ModelTokenUsage,
	mig *hud.PiMigrationEvidence,
) (recal map[string]hud.ModelTokenUsage, missingTargets map[string][10]int64, failClosed bool) {
	if len(lockedUsage) == 0 {
		return nil, nil, false
	}
	keys := make([]string, 0, len(lockedUsage))
	for m := range lockedUsage {
		keys = append(keys, m)
	}
	sort.Strings(keys)

	recal = make(map[string]hud.ModelTokenUsage, len(lockedUsage))
	for _, m := range keys {
		old := lockedUsage[m]
		if old.IsZero() {
			continue
		}
		kh := piModelKeyHash(m)
		var ent hud.PiMigrationEntry
		var hasEnt bool
		if mig != nil && len(mig.EntriesByKeyHash) > 0 {
			ent, hasEnt = mig.EntriesByKeyHash[kh]
		}

		var v2Base hud.ModelTokenUsage
		if mig != nil && mig.BaseLeafSameAsCurrent {
			v2Base = curUsage[m]
		} else if hasEnt {
			v2Base = ent.V2Base
		}

		legacyBase := v2Base
		if hasEnt && ent.HasExplicitLegacyV0 {
			legacyBase = ent.LegacyV0
		}

		switch {
		case old == legacyBase:
			if !v2Base.IsZero() {
				recal[m] = v2Base
			}
		case legacyBase == v2Base && modelUsageLEQ(old, legacyBase):
			recal[m] = old
		default:
			wantHash := piVectorHash(old)
			if !hasEnt || ent.PaidPrefix == nil || ent.PaidPrefix.TargetLegacyV0Hash != wantHash {
				if missingTargets == nil {
					missingTargets = make(map[string][10]int64)
				}
				missingTargets[kh] = modelUsageTo10Tuple(old)
				continue
			}
			if !ent.PaidPrefix.Matched {
				return nil, nil, true
			}
			if !validatePiPaidPrefixInvariants(old, v2Base, ent.PaidPrefix.PaidV2) {
				return nil, nil, true
			}
			if !ent.PaidPrefix.PaidV2.IsZero() {
				recal[m] = ent.PaidPrefix.PaidV2
			}
		}
	}
	return recal, missingTargets, false
}
