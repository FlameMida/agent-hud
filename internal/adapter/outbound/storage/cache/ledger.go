package cache

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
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

type pendingCommitEntry struct {
	seq    uint64
	commit port.LedgerOutboxCommit
}

// CostLedger maintains cross-session daily and weekly spend totals in version-isolated
// daily-cost-v2.json using fixed-point int64 nanoUSD arithmetic, pure-disk ConfigSeq
// lineage verification, causal FIFO outbox batches, per-session sparse archived watermarks,
// and lock-free memVersion/flushedVersion disk flushes.
type CostLedger struct {
	cacheDir           string
	writeThrottle      time.Duration
	mu                 sync.Mutex
	flushMu            sync.Mutex // serializes disk flush Phase 2 without holding l.mu on hot paths
	inMemoryHotPath    bool
	policyVerifier     port.PricingPolicyVerifier
	recorder           port.PersistenceErrorRecorder
	mem                *ledgerV2Payload
	pendingCommits     []pendingCommitEntry
	nextPendingSeq     uint64
	persistedCommitIDs map[string]struct{}
	memVersion         uint64
	flushedVersion     uint64
	dirty              bool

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
		l.recordPersistedFromPayloadLocked(loaded)
		l.mem = loaded
	} else if !inMem {
		// Short-process mode refreshes from disk before applying if no unpersisted changes or merges pending.
		disk, lErr := loadLedgerV2FromDisk(l.cacheDir)
		if lErr != nil {
			l.mu.Unlock()
			return 0, 0, lErr
		}
		l.recordPersistedFromPayloadLocked(disk)
		replayPendingEntries(disk, l.pendingCommits, now, verifier)
		l.mem = disk
	}

	outcome := applyCommitToLedgerV2(l.mem, commit, now, verifier)
	if outcome.changed || outcome.isCriticalRevision {
		l.nextPendingSeq++
		l.pendingCommits = append(l.pendingCommits, pendingCommitEntry{seq: l.nextPendingSeq, commit: commit})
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

// ApplyOutboxBatch applies a causal FIFO batch of commits: first idempotently acknowledging
// any leading prefix already present in AppliedCommitIDs, then verifying PrevCommitID
// sequentially for the remaining commits.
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
		l.recordPersistedFromPayloadLocked(loaded)
		l.mem = loaded
	} else if !inMem {
		disk, lErr := loadLedgerV2FromDisk(l.cacheDir)
		if lErr != nil {
			l.mu.Unlock()
			return nil, 0, 0, lErr
		}
		l.recordPersistedFromPayloadLocked(disk)
		replayPendingEntries(disk, l.pendingCommits, now, verifier)
		l.mem = disk
	}

	laterCurrent := computeHasLaterCurrentConfig(commits, verifier)
	var appliedIDs []string
	var persistedPrefix []string
	prefixPersisted := true
	anyCritical := false
	for i, c := range commits {
		if c.UTCDay == "" {
			c.UTCDay = now.UTC().Format("2006-01-02")
		}
		out := applyCommitToLedgerV2WithContext(l.mem, c, now, verifier, laterCurrent[i])
		if !out.acked {
			break
		}
		if c.CommitID != "" {
			appliedIDs = append(appliedIDs, c.CommitID)
			if prefixPersisted {
				if _, ok := l.persistedCommitIDs[c.CommitID]; ok {
					persistedPrefix = append(persistedPrefix, c.CommitID)
				} else {
					prefixPersisted = false
				}
			}
		}
		if out.changed || out.isCriticalRevision {
			l.nextPendingSeq++
			l.pendingCommits = append(l.pendingCommits, pendingCommitEntry{seq: l.nextPendingSeq, commit: c})
			l.memVersion++
			l.dirty = l.memVersion > l.flushedVersion
		}
		if out.isCriticalRevision || out.isBrandNewSession {
			anyCritical = true
		}
	}
	todayNano, weekNano := summarizeDaysV2(l.mem.Days, now.UTC())
	dirty := l.dirty
	targetVer := l.memVersion
	l.mu.Unlock()

	if !inMem && (dirty || anyCritical) {
		if fToday, fWeek, fErr := l.flushReturningSummary(context.Background(), now, 150*time.Millisecond); fErr == nil {
			l.mu.Lock()
			persisted := l.flushedVersion >= targetVer
			l.mu.Unlock()
			if persisted {
				return appliedIDs, fToday, fWeek, nil
			}
			return persistedPrefix, fToday, fWeek, nil
		} else if isFutureSchemaErr(fErr) {
			return nil, 0, 0, fErr
		}
		// Flush failed (e.g. daily-cost-v2.json.lock contention): only ack already-persisted prefix
		// so unpersisted commits remain in CostState.PendingLedgerCommits for lossless replay.
		return persistedPrefix, NanoToUSD(todayNano), NanoToUSD(weekNano), nil
	}

	if inMem {
		// Long-lived in-memory hot path: never prematurely ack commits before FlushWithContext persists them to disk.
		return persistedPrefix, NanoToUSD(todayNano), NanoToUSD(weekNano), nil
	}

	return appliedIDs, NanoToUSD(todayNano), NanoToUSD(weekNano), nil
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
			l.recordPersistedFromPayloadLocked(loaded)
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

	laterCurrent := computeHasLaterCurrentConfig(commits, verifier)
	for i, c := range commits {
		if c.UTCDay == "" {
			c.UTCDay = now.UTC().Format("2006-01-02")
		}
		out := applyCommitToLedgerV2WithContext(base, c, now, verifier, laterCurrent[i])
		if !out.acked {
			break
		}
	}
	todayNano, weekNano := summarizeDaysV2(base.Days, now.UTC())
	return NanoToUSD(todayNano), NanoToUSD(weekNano)
}

func (l *CostLedger) recordPersistedFromPayloadLocked(p *ledgerV2Payload) {
	if p == nil {
		return
	}
	if l.persistedCommitIDs == nil {
		l.persistedCommitIDs = make(map[string]struct{})
	}
	for _, s := range p.Sessions {
		if s == nil {
			continue
		}
		if s.LastAppliedCommitID != "" {
			l.persistedCommitIDs[s.LastAppliedCommitID] = struct{}{}
		}
		for _, id := range s.AppliedCommitIDs {
			if id != "" {
				l.persistedCommitIDs[id] = struct{}{}
			}
		}
	}
	for _, a := range p.ArchivedSessionWatermarks {
		if a == nil {
			continue
		}
		if a.LastAppliedCommitID != "" {
			l.persistedCommitIDs[a.LastAppliedCommitID] = struct{}{}
		}
		for _, id := range a.AppliedCommitIDs {
			if id != "" {
				l.persistedCommitIDs[id] = struct{}{}
			}
		}
	}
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

	applyCommitToLedgerV2(base, commit, now, verifier)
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
	// Record ONLY commit IDs truly persisted into disk payload (never blind snapPending IDs).
	l.recordPersistedFromPayloadLocked(disk)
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

func computeHasLaterCurrentConfig(commits []port.LedgerOutboxCommit, verifier port.PricingPolicyVerifier) []bool {
	res := make([]bool, len(commits))
	if verifier == nil || len(commits) < 2 {
		return res
	}
	hasLater := make(map[string]bool)
	for i := len(commits) - 1; i >= 0; i-- {
		c := commits[i]
		sid := c.SessionID
		if hasLater[sid] {
			res[i] = true
		}
		if c.ConfigFileHash != "" {
			domainKey := c.ConfigDomainKey
			if domainKey == "" {
				domainKey = "default"
			}
			if liveHash, valid := verifier.VerifyCurrentFileHash(domainKey); valid && liveHash == c.ConfigFileHash {
				hasLater[sid] = true
			}
		}
	}
	return res
}

func replayPendingEntries(p *ledgerV2Payload, entries []pendingCommitEntry, now time.Time, verifier port.PricingPolicyVerifier) {
	if len(entries) == 0 {
		return
	}
	commits := make([]port.LedgerOutboxCommit, len(entries))
	for i, e := range entries {
		commits[i] = e.commit
	}
	laterCurrent := computeHasLaterCurrentConfig(commits, verifier)
	for i, c := range commits {
		applyCommitToLedgerV2WithContext(p, c, now, verifier, laterCurrent[i])
	}
}

// FlushContext satisfies port.Flusher.
func (l *CostLedger) FlushContext(ctx context.Context) error {
	return l.FlushWithContext(ctx, time.Now())
}

// StartPeriodicFlush runs a low-frequency background ticker flushing dirty state until ctx is canceled.
func (l *CostLedger) StartPeriodicFlush(ctx context.Context, interval time.Duration) func() {
	if l == nil || interval <= 0 {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	flushCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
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
	return func() {
		cancel()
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
)
