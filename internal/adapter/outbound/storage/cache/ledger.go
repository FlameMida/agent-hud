package cache

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	ledgerLockStaleAge   = 2 * time.Second
	ledgerFlushLockLimit = 150 * time.Millisecond
	ledgerWriteWindow    = 30 * time.Second
	ledgerRetainDays     = 14
	maxSessionsPerDay    = 512
	overflowSessionKey   = "_overflow"
)

// ErrPeriodicFlushStopTimeout indicates StartPeriodicFlushBounded's stop function did not observe
// the background periodic flush goroutine exit within the caller's bounded timeout.
var ErrPeriodicFlushStopTimeout = errors.New("periodic flush stop timed out")

type pendingCommitEntry struct {
	seq    uint64
	commit port.LedgerOutboxCommit
}

// CostLedger maintains cross-session daily and weekly spend totals in version-isolated
// daily-cost-v2.json using fixed-point int64 nanoUSD arithmetic, pure-disk ConfigSeq
// lineage verification, causal FIFO outbox batches, per-session sparse archived watermarks,
// session-scoped persistence prefixes, and lock-free memVersion/flushedVersion disk flushes.
type CostLedger struct {
	cacheDir                   string
	writeThrottle              time.Duration
	mu                         sync.Mutex
	flushMu                    sync.Mutex // serializes disk flush Phase 2 without holding l.mu on hot paths
	inMemoryHotPath            bool
	policyVerifier             port.PricingPolicyVerifier
	recorder                   port.PersistenceErrorRecorder
	mem                        *ledgerV2Payload
	pendingCommits             []pendingCommitEntry
	nextPendingSeq             uint64
	lastDiskPersistedBySession map[string]map[string]struct{}
	memVersion                 uint64
	flushedVersion             uint64
	dirty                      bool

	// testBeforeDiskWriteHook is an optional test hook invoked in FlushWithContext
	// right after snapshotting V1 and releasing l.mu, before writing disk.
	testBeforeDiskWriteHook func()
}

// NewCostLedger creates a CostLedger rooted at cacheDir.
func NewCostLedger(cacheDir string) *CostLedger {
	return &CostLedger{
		cacheDir:      cacheDir,
		writeThrottle: ledgerWriteWindow,
	}
}

// SetPersistenceErrorRecorder attaches a service-lifetime persistence error tracker.
func (l *CostLedger) SetPersistenceErrorRecorder(rec port.PersistenceErrorRecorder) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.recorder = rec
	l.mu.Unlock()
}

// SetInMemoryHotPath configures long-lived MCP/Daemon mode where updates apply in memory
// with zero file-lock contention and persistence is deferred to FlushWithContext.
func (l *CostLedger) SetInMemoryHotPath(enabled bool) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.inMemoryHotPath = enabled
	l.mu.Unlock()
}

// SetPolicyVerifier injects the pure-disk configuration digest verifier checked under lock.
func (l *CostLedger) SetPolicyVerifier(v port.PricingPolicyVerifier) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.policyVerifier = v
	l.mu.Unlock()
}

// SetTestBeforeDiskWriteHook configures an optional hook called during FlushWithContext
// after releasing l.mu and before writing disk (for concurrency race tests).
func (l *CostLedger) SetTestBeforeDiskWriteHook(fn func()) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.testBeforeDiskWriteHook = fn
	l.mu.Unlock()
}

// IsDirty reports whether unpersisted in-memory ledger mutations exist.
func (l *CostLedger) IsDirty() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dirty
}

// LookupSessionWatermark implements port.LedgerSessionReader read-only without writing or creating files.
// Explicitly propagates non-ENOENT read/parse/future-schema errors so callers fail closed.
func (l *CostLedger) LookupSessionWatermark(ledgerSessionID string) (port.LedgerSessionWatermark, bool, error) {
	if l == nil || l.cacheDir == "" {
		return port.LedgerSessionWatermark{}, false, nil
	}
	sid := strings.TrimSpace(ledgerSessionID)
	if sid == "" {
		return port.LedgerSessionWatermark{}, false, nil
	}

	l.mu.Lock()
	inMem := l.inMemoryHotPath
	verifier := l.policyVerifier
	var data *ledgerV2Payload
	if inMem && l.mem != nil {
		data = cloneLedgerV2(l.mem)
		l.mu.Unlock()
	} else {
		pendingCopy := make([]pendingCommitEntry, len(l.pendingCommits))
		copy(pendingCopy, l.pendingCommits)
		l.mu.Unlock()

		disk, err := loadLedgerV2Strict(l.cacheDir)
		if err != nil {
			return port.LedgerSessionWatermark{}, false, err
		}
		if len(pendingCopy) > 0 {
			replayPendingEntries(disk, pendingCopy, time.Now().UTC(), verifier)
		}
		data = disk
	}

	if sess, ok := data.Sessions[sid]; ok && sess != nil {
		return port.LedgerSessionWatermark{
			Exists:                     true,
			Archived:                   false,
			TotalNano:                  sess.TotalNano,
			TrustTier:                  sess.TrustTier,
			SourceGen:                  sess.SourceGen,
			ConfigDomainKey:            sess.ConfigDomainKey,
			ConfigSeq:                  sess.ConfigSeq,
			LastAppliedConfigHash:      sess.LastAppliedConfigHash,
			BoundChannelHost:           sess.BoundChannelHost,
			LastAppliedCommitID:        sess.LastAppliedCommitID,
			RecoveryBaselineVersion:    sess.RecoveryBaselineVersion,
			LockedUsage:                cloneModelUsageV2(sess.LockedUsage),
			HasAuthoritativeModelUsage: sess.HasAuthoritativeModelUsage,
			HasLockedBaselineNano:      sess.HasLockedBaselineNano,
			LockedBaselineNano:         sess.LockedBaselineNano,
			PricingPolicyHash:          sess.PricingPolicyHash,
			StateRevision:              sess.StateRevision,
			LastLeafEntryID:            sess.LastLeafEntryID,
			LastBranchDepth:            sess.LastBranchDepth,
			LastBranchPathHash:         sess.LastBranchPathHash,
			PiUsageAccountingVersion:   sess.PiUsageAccountingVersion,
		}, true, nil
	}
	if arch, ok := data.ArchivedSessionWatermarks[sid]; ok && arch != nil {
		return port.LedgerSessionWatermark{
			Exists:                     true,
			Archived:                   true,
			TotalNano:                  arch.TotalNano,
			TrustTier:                  arch.TrustTier,
			SourceGen:                  arch.SourceGen,
			ConfigDomainKey:            arch.ConfigDomainKey,
			ConfigSeq:                  arch.ConfigSeq,
			LastAppliedConfigHash:      arch.LastAppliedConfigHash,
			BoundChannelHost:           arch.BoundChannelHost,
			LastAppliedCommitID:        arch.LastAppliedCommitID,
			RecoveryBaselineVersion:    arch.RecoveryBaselineVersion,
			LockedUsage:                cloneModelUsageV2(arch.LockedUsage),
			HasAuthoritativeModelUsage: arch.HasAuthoritativeModelUsage,
			HasLockedBaselineNano:      arch.HasLockedBaselineNano,
			LockedBaselineNano:         arch.LockedBaselineNano,
			PricingPolicyHash:          arch.PricingPolicyHash,
			StateRevision:              arch.StateRevision,
			LastLeafEntryID:            arch.LastLeafEntryID,
			LastBranchDepth:            arch.LastBranchDepth,
			LastBranchPathHash:         arch.LastBranchPathHash,
			PiUsageAccountingVersion:   arch.PiUsageAccountingVersion,
		}, true, nil
	}
	return port.LedgerSessionWatermark{}, false, nil
}

// RecordAndSummarize implements backward-compatible port.LedgerStore over fixed-point v2 storage.
func (l *CostLedger) RecordAndSummarize(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64, err error) {
	if l == nil || l.cacheDir == "" {
		return sessionUSD, sessionUSD, nil
	}
	if sessionUSD < 0 || math.IsNaN(sessionUSD) || math.IsInf(sessionUSD, 0) {
		sessionUSD = 0
	}
	if now.IsZero() {
		now = time.Now()
	}
	return l.RecordSessionCost(port.LedgerOutboxCommit{
		SessionID: sessionID,
		UTCDay:    now.UTC().Format("2006-01-02"),
		TotalNano: USDToNano(sessionUSD),
	}, now)
}

// RecordSessionCost applies a single fixed-point LedgerOutboxCommit to the ledger.
// Short-process mode bypasses the 30s write throttle immediately for brand-new sessions and
// critical revisions (downward corrections, SourceGen/ConfigSeq bumps, ForceFlush).
func (l *CostLedger) RecordSessionCost(commit port.LedgerOutboxCommit, now time.Time) (todayUSD, weekUSD float64, err error) {
	if l == nil || l.cacheDir == "" {
		usd := NanoToUSD(commit.TotalNano)
		return usd, usd, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	if commit.UTCDay == "" {
		commit.UTCDay = now.UTC().Format("2006-01-02")
	}

	l.mu.Lock()
	verifier := l.policyVerifier
	inMem := l.inMemoryHotPath
	if l.mem == nil {
		loaded, lErr := loadLedgerV2FromDisk(l.cacheDir)
		if lErr != nil {
			l.mu.Unlock()
			return 0, 0, lErr
		}
		l.rebuildPersistedFromPayloadLocked(loaded)
		l.mem = loaded
	} else if !inMem {
		disk, lErr := loadLedgerV2FromDisk(l.cacheDir)
		if lErr != nil {
			l.mu.Unlock()
			return 0, 0, lErr
		}
		l.rebuildPersistedFromPayloadLocked(disk)
		replayPendingEntries(disk, l.pendingCommits, now, verifier)
		l.mem = disk
	}

	outcomes := applyOutboxBatchToPayload(l.mem, []port.LedgerOutboxCommit{commit}, now, verifier)
	outcome := outcomes[0]
	if outcome.changed || outcome.isCriticalRevision {
		l.nextPendingSeq++
		l.pendingCommits = append(l.pendingCommits, pendingCommitEntry{seq: l.nextPendingSeq, commit: cloneOutboxCommit(commit)})
		l.memVersion++
		l.dirty = l.memVersion > l.flushedVersion
	}
	todayNano, weekNano := summarizeDaysV2(l.mem.Days, now.UTC())
	lastWrite := l.mem.LastWriteUnix
	dirty := l.dirty
	l.mu.Unlock()

	if inMem {
		return NanoToUSD(todayNano), NanoToUSD(weekNano), nil
	}

	elapsed := time.Duration(now.UTC().Unix()-lastWrite) * time.Second
	shouldFlush := outcome.isBrandNewSession ||
		outcome.isCriticalRevision ||
		(dirty && (lastWrite == 0 || elapsed >= l.writeThrottle))

	if shouldFlush {
		if fToday, fWeek, fErr := l.flushReturningSummary(context.Background(), now, 100*time.Millisecond); fErr == nil {
			return fToday, fWeek, nil
		} else if fErr == errLedgerFutureSchema || isFutureSchemaErr(fErr) {
			return 0, 0, fErr
		}
	}
	return NanoToUSD(todayNano), NanoToUSD(weekNano), nil
}

// ApplyOutboxBatch applies a causal FIFO batch of commits using unified batch replay,
// session-scoped persisted prefix confirmation, and bounded cross-instance disk reload in hot-path mode.
func (l *CostLedger) ApplyOutboxBatch(commits []port.LedgerOutboxCommit, now time.Time) (ackedIDs []string, todayUSD, weekUSD float64, err error) {
	if l == nil || l.cacheDir == "" {
		return nil, 0, 0, nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	l.mu.Lock()
	verifier := l.policyVerifier
	inMem := l.inMemoryHotPath
	if l.mem == nil {
		loaded, lErr := loadLedgerV2FromDisk(l.cacheDir)
		if lErr != nil {
			l.mu.Unlock()
			return nil, 0, 0, lErr
		}
		l.rebuildPersistedFromPayloadLocked(loaded)
		l.mem = loaded
	} else if !inMem {
		disk, lErr := loadLedgerV2FromDisk(l.cacheDir)
		if lErr != nil {
			l.mu.Unlock()
			return nil, 0, 0, lErr
		}
		l.rebuildPersistedFromPayloadLocked(disk)
		replayPendingEntries(disk, l.pendingCommits, now, verifier)
		l.mem = disk
	}

	// Execute against a working clone first in inMem mode so a predecessor mismatch can perform
	// at most 1 bounded disk reload + local pending merge cleanly without partial mutation.
	workMem := l.mem
	if inMem {
		workMem = cloneLedgerV2(l.mem)
	}
	outcomes := applyOutboxBatchToPayload(workMem, commits, now, verifier)

	if inMem {
		hasPredMismatch := false
		for _, o := range outcomes {
			if o.predMismatch {
				hasPredMismatch = true
				break
			}
		}
		if hasPredMismatch {
			if disk, lErr := loadLedgerV2FromDisk(l.cacheDir); lErr == nil {
				l.rebuildPersistedFromPayloadLocked(disk)
				replayPendingEntries(disk, l.pendingCommits, now, verifier)
				workMem = disk
				outcomes = applyOutboxBatchToPayload(workMem, commits, now, verifier)
			}
		}
		l.mem = workMem
	}

	anyCritical := false
	for i, c := range commits {
		out := outcomes[i]
		if !out.acked {
			continue
		}
		if out.changed || out.isCriticalRevision {
			if c.UTCDay == "" {
				c.UTCDay = now.UTC().Format("2006-01-02")
			}
			l.nextPendingSeq++
			l.pendingCommits = append(l.pendingCommits, pendingCommitEntry{seq: l.nextPendingSeq, commit: cloneOutboxCommit(c)})
			l.memVersion++
			l.dirty = l.memVersion > l.flushedVersion
		}
		if out.isCriticalRevision || out.isBrandNewSession {
			anyCritical = true
		}
	}
	persistedPrefix := l.computePersistedPrefixLocked(commits)
	todayNano, weekNano := summarizeDaysV2(l.mem.Days, now.UTC())
	dirty := l.dirty
	l.mu.Unlock()

	if !inMem && (dirty || anyCritical) {
		if fToday, fWeek, fErr := l.flushReturningSummary(context.Background(), now, 150*time.Millisecond); fErr == nil {
			l.mu.Lock()
			ackedOnDisk := l.computePersistedPrefixLocked(commits)
			l.mu.Unlock()
			return ackedOnDisk, fToday, fWeek, nil
		} else if isFutureSchemaErr(fErr) {
			return nil, 0, 0, fErr
		}
		// Flush failed (e.g. lock contention): return ONLY session-scoped commits already persisted on disk.
		return persistedPrefix, NanoToUSD(todayNano), NanoToUSD(weekNano), nil
	}

	// Both long-lived in-memory hot path and no-op idempotent calls ack ONLY commits truly persisted on disk.
	return persistedPrefix, NanoToUSD(todayNano), NanoToUSD(weekNano), nil
}

// PreviewOutboxBatch computes exact (todayUSD, weekUSD) for a causal FIFO commit batch with zero
// memory mutation and zero disk writes.
func (l *CostLedger) PreviewOutboxBatch(commits []port.LedgerOutboxCommit, now time.Time) (todayUSD, weekUSD float64) {
	if l == nil || l.cacheDir == "" {
		if len(commits) > 0 {
			usd := NanoToUSD(commits[len(commits)-1].TotalNano)
			return usd, usd
		}
		return 0, 0
	}
	if now.IsZero() {
		now = time.Now()
	}

	l.mu.Lock()
	verifier := l.policyVerifier
	inMem := l.inMemoryHotPath
	var base *ledgerV2Payload
	if inMem {
		if l.mem == nil {
			loaded, _ := loadLedgerV2FromDisk(l.cacheDir)
			l.rebuildPersistedFromPayloadLocked(loaded)
			l.mem = loaded
		}
		base = cloneLedgerV2(l.mem)
	} else {
		disk, err := loadLedgerV2FromDisk(l.cacheDir)
		if err != nil {
			base = cloneLedgerV2(l.mem)
		} else {
			replayPendingEntries(disk, l.pendingCommits, now, verifier)
			base = disk
		}
	}
	l.mu.Unlock()

	applyOutboxBatchToPayload(base, commits, now, verifier)
	todayNano, weekNano := summarizeDaysV2(base.Days, now.UTC())
	return NanoToUSD(todayNano), NanoToUSD(weekNano)
}

func (l *CostLedger) rebuildPersistedFromPayloadLocked(p *ledgerV2Payload) {
	next := make(map[string]map[string]struct{})
	if p == nil {
		l.lastDiskPersistedBySession = next
		return
	}
	add := func(sid, id string) {
		if id == "" {
			return
		}
		if sid == "" {
			sid = "_anonymous"
		}
		m := next[sid]
		if m == nil {
			m = make(map[string]struct{})
			next[sid] = m
		}
		m[id] = struct{}{}
	}
	for sid, s := range p.Sessions {
		if s == nil {
			continue
		}
		add(sid, s.LastAppliedCommitID)
		for _, id := range s.AppliedCommitIDs {
			add(sid, id)
		}
	}
	for sid, a := range p.ArchivedSessionWatermarks {
		if a == nil {
			continue
		}
		add(sid, a.LastAppliedCommitID)
		for _, id := range a.AppliedCommitIDs {
			add(sid, id)
		}
	}
	l.lastDiskPersistedBySession = next
}

// computePersistedPrefixLocked computes the exact session-scoped persisted commit prefix
// strictly from the latest on-disk snapshot, including unbroken over-64-window prefixes whose
// anchor commit is confirmed persisted for that exact session.
func (l *CostLedger) computePersistedPrefixLocked(commits []port.LedgerOutboxCommit) []string {
	if len(commits) == 0 || len(l.lastDiskPersistedBySession) == 0 {
		return nil
	}
	bySession := make(map[string][]int)
	for i, c := range commits {
		if c.CommitID == "" {
			continue
		}
		sid := c.SessionID
		if sid == "" {
			sid = "_anonymous"
		}
		bySession[sid] = append(bySession[sid], i)
	}

	persistedIdx := make([]bool, len(commits))
	for sid, idxs := range bySession {
		sessSet := l.lastDiskPersistedBySession[sid]
		if len(sessSet) == 0 {
			continue
		}
		// Find last index in this session's commits confirmed on disk.
		anchorPos := -1
		for pos, idx := range idxs {
			if _, ok := sessSet[commits[idx].CommitID]; ok {
				anchorPos = pos
			}
		}
		if anchorPos < 0 {
			continue
		}
		unbroken := true
		for pos := 1; pos <= anchorPos; pos++ {
			if commits[idxs[pos]].PrevCommitID != commits[idxs[pos-1]].CommitID {
				unbroken = false
				break
			}
		}
		if unbroken {
			for pos := 0; pos <= anchorPos; pos++ {
				persistedIdx[idxs[pos]] = true
			}
		} else {
			// Fallback: strictly contiguous leading persisted commits only.
			for _, idx := range idxs {
				if _, ok := sessSet[commits[idx].CommitID]; ok {
					persistedIdx[idx] = true
				} else {
					break
				}
			}
		}
	}

	var out []string
	for i, c := range commits {
		if persistedIdx[i] && c.CommitID != "" {
			out = append(out, c.CommitID)
		}
	}
	return out
}

// PreviewSessionCost computes exact (todayUSD, weekUSD) for a hypothetical commit with zero
// memory mutation and zero disk writes, matching RecordSessionCost bit-for-bit.
func (l *CostLedger) PreviewSessionCost(commit port.LedgerOutboxCommit, now time.Time) (todayUSD, weekUSD float64) {
	if l == nil || l.cacheDir == "" {
		usd := NanoToUSD(commit.TotalNano)
		return usd, usd
	}
	if now.IsZero() {
		now = time.Now()
	}
	if commit.UTCDay == "" {
		commit.UTCDay = now.UTC().Format("2006-01-02")
	}

	l.mu.Lock()
	verifier := l.policyVerifier
	inMem := l.inMemoryHotPath
	var base *ledgerV2Payload
	if inMem {
		if l.mem == nil {
			loaded, _ := loadLedgerV2FromDisk(l.cacheDir)
			l.rebuildPersistedFromPayloadLocked(loaded)
			l.mem = loaded
		}
		base = cloneLedgerV2(l.mem)
	} else {
		disk, err := loadLedgerV2FromDisk(l.cacheDir)
		if err != nil {
			base = cloneLedgerV2(l.mem)
		} else {
			replayPendingEntries(disk, l.pendingCommits, now, verifier)
			base = disk
		}
	}
	l.mu.Unlock()

	applyOutboxBatchToPayload(base, []port.LedgerOutboxCommit{commit}, now, verifier)
	todayNano, weekNano := summarizeDaysV2(base.Days, now.UTC())
	return NanoToUSD(todayNano), NanoToUSD(weekNano)
}

// PreviewSummary preserves backward-compatible read-only cost preview over v2 fixed-point storage.
func (l *CostLedger) PreviewSummary(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64) {
	if now.IsZero() {
		now = time.Now()
	}
	return l.PreviewSessionCost(port.LedgerOutboxCommit{
		SessionID: sessionID,
		UTCDay:    now.UTC().Format("2006-01-02"),
		TotalNano: USDToNano(sessionUSD),
	}, now)
}

// Flush persists buffered in-memory ledger updates under file lock.
func (l *CostLedger) Flush(now time.Time) error {
	return l.FlushWithContext(context.Background(), now)
}

// FlushWithContext persists buffered updates with lock-free memVersion/flushedVersion semantics:
// snapshots (snapPending, snapVer) under l.mu, releases l.mu before acquiring the OS file lock
// and writing disk, then re-acquires l.mu to merge disk cleanly without losing any concurrent V2.
func (l *CostLedger) FlushWithContext(ctx context.Context, now time.Time) error {
	if l == nil || l.cacheDir == "" {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if now.IsZero() {
		now = time.Now()
	}

	lockWait := ledgerFlushLockLimit
	if ctx != nil {
		if dl, ok := ctx.Deadline(); ok {
			rem := time.Until(dl)
			if rem <= 0 {
				return ctx.Err()
			}
			if rem < lockWait {
				lockWait = rem
			}
		}
	}

	_, _, err := l.flushReturningSummary(ctx, now, lockWait)
	return err
}

func (l *CostLedger) flushReturningSummary(ctx context.Context, now time.Time, lockWait time.Duration) (float64, float64, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, 0, ctx.Err()
	}

	// Serialize overlapping disk flushes without ever blocking l.mu hot paths.
	l.flushMu.Lock()
	defer l.flushMu.Unlock()

	if ctx != nil && ctx.Err() != nil {
		return 0, 0, ctx.Err()
	}

	// Phase 1: Snapshot under l.mu, then RELEASE l.mu before any disk/lock IO!
	l.mu.Lock()
	if !l.dirty || l.memVersion <= l.flushedVersion {
		var tNano, wNano int64
		if l.mem != nil {
			tNano, wNano = summarizeDaysV2(l.mem.Days, now.UTC())
		}
		l.mu.Unlock()
		return NanoToUSD(tNano), NanoToUSD(wNano), nil
	}
	snapVer := l.memVersion
	snapPending := make([]pendingCommitEntry, len(l.pendingCommits))
	copy(snapPending, l.pendingCommits)
	var snapMaxSeq uint64
	if len(snapPending) > 0 {
		snapMaxSeq = snapPending[len(snapPending)-1].seq
	}
	verifier := l.policyVerifier
	hook := l.testBeforeDiskWriteHook
	l.mu.Unlock()

	if hook != nil {
		hook()
		if ctx != nil && ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
	}

	// Phase 2: Acquire L2 shared lifecycle lock (0ms non-blocking degrade on uninstall)
	// then file lock, load disk, replay snapPending, atomic write (no l.mu held!).
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(l.cacheDir)
	if l2Err != nil {
		return 0, 0, l2Err
	}
	if !acquired {
		l.mu.Lock()
		var tNano, wNano int64
		if l.mem != nil {
			tNano, wNano = summarizeDaysV2(l.mem.Days, now.UTC())
		}
		l.mu.Unlock()
		return NanoToUSD(tNano), NanoToUSD(wNano), nil
	}
	defer unlockL2()

	ledgerPath := filepath.Join(l.cacheDir, ledgerV2FileName)
	unlock, err := paths.AcquireFileLock(ledgerPath+".lock", ledgerLockStaleAge, lockWait)
	if err != nil {
		return 0, 0, err
	}
	defer unlock()

	disk, err := loadLedgerV2FromDisk(l.cacheDir)
	if err != nil {
		return 0, 0, err
	}
	replayPendingEntries(disk, snapPending, now, verifier)
	pruneOldDaysV2(disk, now.UTC(), ledgerRetainDays)
	capArchivedWatermarksV2(disk)
	disk.LastWriteUnix = now.UTC().Unix()

	encoded, err := json.Marshal(disk)
	if err != nil {
		return 0, 0, err
	}
	if err := writeAtomic0600(ledgerPath, encoded); err != nil {
		return 0, 0, err
	}
	todayNano, weekNano := summarizeDaysV2(disk.Days, now.UTC())

	// Phase 3: Re-acquire l.mu and merge disk into current memory without overwriting concurrent V2!
	l.mu.Lock()
	// Rebuild session-scoped persisted map STRICTLY from what was truly persisted onto disk!
	l.rebuildPersistedFromPayloadLocked(disk)
	if snapVer > l.flushedVersion {
		l.flushedVersion = snapVer
	}
	// Remove strictly entries with seq <= snapMaxSeq so concurrent appends during Phase 2 are preserved losslessly.
	if len(l.pendingCommits) > 0 && snapMaxSeq > 0 {
		cut := 0
		for cut < len(l.pendingCommits) && l.pendingCommits[cut].seq <= snapMaxSeq {
			cut++
		}
		if cut >= len(l.pendingCommits) {
			l.pendingCommits = nil
		} else if cut > 0 {
			remaining := make([]pendingCommitEntry, len(l.pendingCommits)-cut)
			copy(remaining, l.pendingCommits[cut:])
			l.pendingCommits = remaining
		}
	}

	merged := cloneLedgerV2(disk)
	replayPendingEntries(merged, l.pendingCommits, now, l.policyVerifier)
	l.mem = merged
	l.dirty = l.memVersion > l.flushedVersion
	if l.dirty {
		todayNano, weekNano = summarizeDaysV2(l.mem.Days, now.UTC())
	}
	l.mu.Unlock()

	return NanoToUSD(todayNano), NanoToUSD(weekNano), nil
}

func cloneOutboxCommit(c port.LedgerOutboxCommit) port.LedgerOutboxCommit {
	cp := c
	if len(c.LockedUsage) > 0 {
		cp.LockedUsage = cloneModelUsageV2(c.LockedUsage)
	}
	return cp
}

func replayPendingEntries(p *ledgerV2Payload, entries []pendingCommitEntry, now time.Time, verifier port.PricingPolicyVerifier) {
	if len(entries) == 0 {
		return
	}
	commits := make([]port.LedgerOutboxCommit, len(entries))
	for i, e := range entries {
		commits[i] = e.commit
	}
	applyOutboxBatchToPayload(p, commits, now, verifier)
}

// FlushContext satisfies port.Flusher.
func (l *CostLedger) FlushContext(ctx context.Context) error {
	return l.FlushWithContext(ctx, time.Now())
}

func (l *CostLedger) startPeriodicFlushLoop(ctx context.Context, interval time.Duration) (cancel func(), done <-chan struct{}) {
	if ctx == nil {
		ctx = context.Background()
	}
	flushCtx, cancelFn := context.WithCancel(ctx)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-flushCtx.Done():
				return
			case <-ticker.C:
				if fErr := l.FlushWithContext(flushCtx, time.Now()); fErr != nil && !errors.Is(fErr, context.Canceled) {
					l.mu.Lock()
					rec := l.recorder
					l.mu.Unlock()
					if rec != nil {
						rec.RecordPersistenceError("cost_ledger.periodic_flush", fErr)
					}
				}
			}
		}
	}()
	return cancelFn, doneCh
}

// StartPeriodicFlushBounded runs a low-frequency background ticker flushing dirty state until canceled
// and returns an idempotent bounded stop function. Each invocation triggers cancellation once and waits
// up to timeout for goroutine exit (timeout <= 0 performs a non-blocking poll).
func (l *CostLedger) StartPeriodicFlushBounded(ctx context.Context, interval time.Duration) func(timeout time.Duration) error {
	if l == nil || interval <= 0 {
		return func(time.Duration) error { return nil }
	}
	cancel, done := l.startPeriodicFlushLoop(ctx, interval)
	var cancelOnce sync.Once
	return func(timeout time.Duration) error {
		cancelOnce.Do(cancel)
		if timeout <= 0 {
			select {
			case <-done:
				return nil
			default:
				return ErrPeriodicFlushStopTimeout
			}
		}
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-done:
			return nil
		case <-timer.C:
			return ErrPeriodicFlushStopTimeout
		}
	}
}

// StartPeriodicFlush runs a low-frequency background ticker flushing dirty state until ctx is canceled.
func (l *CostLedger) StartPeriodicFlush(ctx context.Context, interval time.Duration) func() {
	if l == nil || interval <= 0 {
		return func() {}
	}
	cancel, done := l.startPeriodicFlushLoop(ctx, interval)
	var cancelOnce sync.Once
	return func() {
		cancelOnce.Do(cancel)
		<-done
	}
}

// Summarize returns read-only daily and 7-day rolling spend totals plus distinct session count.
func (l *CostLedger) Summarize(now time.Time) (todayUSD, weekUSD float64, sessionCount int) {
	if l == nil || l.cacheDir == "" {
		return 0, 0, 0
	}
	if now.IsZero() {
		now = time.Now()
	}

	l.mu.Lock()
	var data *ledgerV2Payload
	if l.inMemoryHotPath {
		if l.mem == nil {
			loaded, _ := loadLedgerV2FromDisk(l.cacheDir)
			l.rebuildPersistedFromPayloadLocked(loaded)
			l.mem = loaded
		}
		data = cloneLedgerV2(l.mem)
	} else {
		disk, err := loadLedgerV2FromDisk(l.cacheDir)
		if err != nil {
			data = cloneLedgerV2(l.mem)
		} else {
			replayPendingEntries(disk, l.pendingCommits, now, l.policyVerifier)
			data = disk
		}
	}
	l.mu.Unlock()

	nowUTC := now.UTC()
	todayNano, weekNano := summarizeDaysV2(data.Days, nowUTC)

	todayKey := nowUTC.Format("2006-01-02")
	weekCutoff := nowUTC.AddDate(0, 0, -6).Format("2006-01-02")
	uniqueSessions := make(map[string]struct{})
	for day, sessions := range data.Days {
		if day < weekCutoff || day > todayKey {
			continue
		}
		for sid := range sessions {
			if sid == overflowSessionKey {
				continue
			}
			uniqueSessions[sid] = struct{}{}
		}
	}
	return NanoToUSD(todayNano), NanoToUSD(weekNano), len(uniqueSessions)
}

func isFutureSchemaErr(err error) bool {
	if err == nil {
		return false
	}
	return err == errLedgerFutureSchema || filepath.Base(err.Error()) == errLedgerFutureSchema.Error() ||
		len(err.Error()) >= len(errLedgerFutureSchema.Error()) && err.Error()[:len(errLedgerFutureSchema.Error())] == errLedgerFutureSchema.Error()
}

var (
	_ port.Flusher              = (*CostLedger)(nil)
	_ port.LedgerStore          = (*CostLedger)(nil)
	_ port.VersionedLedgerStore = (*CostLedger)(nil)
	_ port.LedgerSessionReader  = (*CostLedger)(nil)
)
