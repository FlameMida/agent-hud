package transcript

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	cacheBucketTranscript = "transcript"
	maxScanAttempts       = 4
)

// ErrScanAborted indicates a bounded scan could not settle cleanly after retries due to concurrent mutations.
var ErrScanAborted = errors.New("transcript: scan aborted by concurrent file modification")

// Option configures a transcript Collector.
type Option func(*Collector)

// WithEnv supplies environment variables (HOME, ANTIGRAVITY_CLI_CONFIG_DIR, AGY_CONFIG_DIR, CODEX_HOME).
func WithEnv(env map[string]string) Option {
	return func(c *Collector) { c.env = env }
}

// WithNowFn injects a controllable clock for subagent liveness, speed, and duration calculations.
func WithNowFn(fn func() time.Time) Option {
	return func(c *Collector) {
		if fn != nil {
			c.nowFn = fn
		}
	}
}

// WithMidScanHook installs a test hook invoked after each line read during bounded scanning with cumulative bytes read.
func WithMidScanHook(fn func(bytesRead int64)) Option {
	return func(c *Collector) {
		c.midScanHook = fn
	}
}

// WithContinuityCheckAfterOpenHook installs a test hook invoked inside CollectWithContinuityCheck
// immediately after opening the target file descriptor and before verifying/reading its contents.
func WithContinuityCheckAfterOpenHook(fn func(path string)) Option {
	return func(c *Collector) {
		c.continuityAfterOpenHook = fn
	}
}

type collectorSharedState struct {
	subMu     sync.Mutex
	subCache  map[string]agySubagentCacheEntry
	subParses atomic.Int64

	rolloutMu    sync.Mutex
	rolloutPaths map[string]string

	commitMu sync.Mutex
	pathMus  map[string]*sync.Mutex
}

func (s *collectorSharedState) lockPath(path string) func() {
	s.commitMu.Lock()
	if s.pathMus == nil {
		s.pathMus = make(map[string]*sync.Mutex)
	}
	mu, ok := s.pathMus[path]
	if !ok {
		if len(s.pathMus) >= 256 {
			// Safe because active callers still hold a pointer to their *sync.Mutex.
			clear(s.pathMus)
		}
		mu = &sync.Mutex{}
		s.pathMus[path] = mu
	}
	s.commitMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// Collector incrementally parses multi-host JSONL transcripts and persisted Codex rollouts
// using SchemaVersion=3 bounded-scan anchors and monotonic SourceGen cursors.
type Collector struct {
	cache                   port.CacheStore
	commitBase              port.CacheStore
	env                     map[string]string
	nowFn                   func() time.Time
	midScanHook             func(bytesRead int64)
	continuityAfterOpenHook func(path string)
	lastBytesRead           *atomic.Int64
	shared                  *collectorSharedState
}

// NewCollector constructs a transcript Collector backed by CacheStore with optional configuration.
func NewCollector(cache port.CacheStore, opts ...Option) *Collector {
	c := &Collector{
		cache:         cache,
		commitBase:    cache,
		nowFn:         time.Now,
		lastBytesRead: new(atomic.Int64),
		shared: &collectorSharedState{
			subCache:     make(map[string]agySubagentCacheEntry),
			rolloutPaths: make(map[string]string),
			pathMus:      make(map[string]*sync.Mutex),
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// WithCache returns a lightweight Collector view using store while reusing shared subagent and rollout caches.
func (c *Collector) WithCache(store port.CacheStore) *Collector {
	base := store
	if _, isCond := store.(port.ConditionalStagingCacheStore); isCond && c.commitBase != nil {
		base = c.commitBase
	}
	return &Collector{
		cache:                   store,
		commitBase:              base,
		env:                     c.env,
		nowFn:                   c.nowFn,
		midScanHook:             c.midScanHook,
		continuityAfterOpenHook: c.continuityAfterOpenHook,
		lastBytesRead:           new(atomic.Int64),
		shared:                  c.shared,
	}
}

// WithCacheStore implements port.CacheScopedCollector.
func (c *Collector) WithCacheStore(store port.CacheStore) port.Collector {
	return c.WithCache(store)
}

// Name returns the collector name.
func (c *Collector) Name() string { return "transcript" }

// RequiredBy returns the segment IDs that rely unconditionally on transcript telemetry.
// NOTE: "cost" is intentionally excluded here and handled conditionally in RenderService so
// narrow official direct Claude renders with host-reported cost skip transcript scanning.
func (c *Collector) RequiredBy() []string {
	return []string{"tokens", "speed", "cache", "duration", "tools", "agents", "tasks", "mcp", "session"}
}

// LastBytesRead reports the number of transcript bytes scanned during the most recent Collect call.
func (c *Collector) LastBytesRead() int64 {
	if c.lastBytesRead == nil {
		return 0
	}
	return c.lastBytesRead.Load()
}

// SubagentFileParses reports cumulative disk parses of Agy subagent JSON files (for cache hit tests).
func (c *Collector) SubagentFileParses() int64 {
	if c.shared == nil {
		return 0
	}
	return c.shared.subParses.Load()
}

// ResolvePath resolves the canonical transcript or Codex rollout path for state.
func (c *Collector) ResolvePath(state *hud.CanonicalState) string {
	return c.resolvePath(state)
}

func (c *Collector) resolvePath(state *hud.CanonicalState) string {
	host := strings.ToLower(strings.TrimSpace(state.HostID))
	rawPath := strings.TrimSpace(state.Workspace.TranscriptPath)
	switch host {
	case "agy":
		return resolveAgyTranscriptPath(rawPath, state.Workspace.SessionID, c.env)
	case "codex":
		if rawPath != "" {
			return rawPath
		}
		return c.resolveCodexRolloutPath(state.Workspace.SessionID)
	default:
		return rawPath
	}
}

func (c *Collector) baselineStore() port.CacheStore {
	if _, isCond := c.cache.(port.ConditionalStagingCacheStore); isCond && c.commitBase != nil {
		return c.commitBase
	}
	return c.cache
}

func loadCachedCursorRaw(store port.CacheStore, path string) (CursorState, bool) {
	if store == nil || path == "" {
		return CursorState{}, false
	}
	raw, _, hit := store.Read(cacheBucketTranscript, path)
	if !hit || len(raw) == 0 {
		return CursorState{}, false
	}
	var cur CursorState
	if json.Unmarshal(raw, &cur) != nil {
		return CursorState{}, false
	}
	return cur, true
}

// LoadCachedCursor reads the persisted v3 CursorState for path from CacheStore and sanitizes
// it in memory without performing any disk writes.
func (c *Collector) LoadCachedCursor(path string) (CursorState, bool) {
	cur, hit := loadCachedCursorRaw(c.cache, path)
	if !hit {
		return CursorState{}, false
	}
	sanitizeLoadedCursor(&cur)
	return cur, true
}

// IsCandidateCoveringLiveCompleteLines checks whether probeOffset equals the live file's last complete '\n' line offset.
func (c *Collector) IsCandidateCoveringLiveCompleteLines(path string, probeOffset int64) bool {
	if path == "" || probeOffset < 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return false
	}
	lastComplete, err := findLastCompleteLineOffset(f, fi.Size())
	if err != nil {
		return false
	}
	return lastComplete == probeOffset
}

// ScanToCandidate performs a strictly bounded scan [startOffset, scanEnd) using io.LimitReader and
// starting/ending tail anchors. If the file shrinks or mutates mid-scan, the mixed scan is abandoned
// and retried cleanly without polluting cache or SourceGen.
func (c *Collector) ScanToCandidate(ctx context.Context, path, hostID, sessionID string) (ScanCandidate, error) {
	return c.ScanToCandidateWithHints(ctx, path, hostID, sessionID, true, 0)
}

// ScanToCandidateWithHints executes a bounded scan carrying read-only CostEnabled and PersistedSourceGen
// hints for unanchored rebuild tracking and evicted-cursor SourceGen continuity.
func (c *Collector) ScanToCandidateWithHints(ctx context.Context, path, hostID, sessionID string, costEnabled bool, persistedSourceGen uint64) (ScanCandidate, error) {
	if ctx != nil && ctx.Err() != nil {
		return ScanCandidate{}, ctx.Err()
	}

	var lastErr error
	for attempt := 0; attempt < maxScanAttempts; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			return ScanCandidate{}, ctx.Err()
		}
		cand, retry, err := c.scanOnce(ctx, path, sessionID, costEnabled, persistedSourceGen)
		if err != nil {
			return ScanCandidate{}, err
		}
		if !retry {
			return cand, nil
		}
		lastErr = ErrScanAborted
	}
	return ScanCandidate{}, lastErr
}

func (c *Collector) scanOnce(ctx context.Context, path, sessionID string, costEnabled bool, persistedSourceGen uint64) (ScanCandidate, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return ScanCandidate{}, false, err
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return ScanCandidate{}, false, err
	}
	if fi.IsDir() {
		return ScanCandidate{}, false, os.ErrInvalid
	}

	scanEnd := fi.Size()
	scanInode := fileInode(fi)
	scanHead, err := computeHeadAnchors(f, scanEnd)
	if err != nil {
		return ScanCandidate{}, true, nil
	}
	scanEndTail, err := computeTailWindowAnchor(f, scanEnd)
	if err != nil {
		return ScanCandidate{}, true, nil
	}

	var (
		kind                 = CandidateFullRebuild
		cur                  = newEmptyCursor(scanInode, HeadAnchor{FirstLineSHA256: emptySHA256Hex, Prefix4KSHA256: emptySHA256Hex}, emptySHA256Hex)
		ph                   = newAlignedPrefixHasher()
		startOffset          int64
		baseSourceGen        uint64
		baseOffset           int64
		baseTailAnchor       string
		needsSanitizeRewrite bool
		needsAnchorCalibrate bool
	)

	if disk, hit := loadCachedCursorRaw(c.baselineStore(), path); hit {
		dirty := sanitizeLoadedCursor(&disk)
		if isCursorContinuousWithFile(disk, f, scanEnd, scanInode) {
			if disk.TelemetryFieldsVersion < cursorTelemetryFieldsVersion {
				kind = CandidateTelemetryMigration
				baseSourceGen = disk.SourceGen
				baseOffset = disk.Offset
				baseTailAnchor = disk.TailWindowSHA256
				needsSanitizeRewrite = dirty
				needsAnchorCalibrate = disk.SourceGenUnanchored && costEnabled
			} else if restoredPH, rErr := restoreAlignedPrefixHasher(f, disk.AlignedPrefixOffset, disk.AlignedPrefixHashState, disk.Offset, disk.FullPrefixSHA256); rErr != nil {
				kind = CandidateTelemetryMigration
				baseSourceGen = disk.SourceGen
				baseOffset = disk.Offset
				baseTailAnchor = disk.TailWindowSHA256
				needsSanitizeRewrite = dirty
				needsAnchorCalibrate = disk.SourceGenUnanchored && costEnabled
			} else {
				kind = CandidateIncremental
				cur = disk.clone()
				ph = restoredPH
				startOffset = disk.Offset
				baseSourceGen = disk.SourceGen
				baseOffset = disk.Offset
				baseTailAnchor = disk.TailWindowSHA256
				needsSanitizeRewrite = dirty
				needsAnchorCalibrate = disk.SourceGenUnanchored && costEnabled
			}
		}
	}

	var scanned int64
	if startOffset < scanEnd {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return ScanCandidate{}, false, err
		}
		expectedBytes := scanEnd - startOffset
		lr := io.LimitReader(f, expectedBytes)
		reader := bufio.NewReaderSize(lr, 64*1024)
		for ctx == nil || ctx.Err() == nil {
			line, readErr := reader.ReadBytes('\n')
			if len(line) > 0 {
				scanned += int64(len(line))
				if line[len(line)-1] == '\n' {
					ph.Write(line)
					cur.applyLineWithContext(line, sessionID)
					cur.Offset += int64(len(line))
				}
				if c.midScanHook != nil {
					c.midScanHook(scanned)
				}
			}
			if readErr != nil {
				break
			}
		}
		if ctx != nil && ctx.Err() != nil {
			return ScanCandidate{}, false, ctx.Err()
		}
		// Premature EOF inside [startOffset, scanEnd) proves the file shrank mid-scan -> abandon mixed result!
		if scanned < expectedBytes {
			return ScanCandidate{}, true, nil
		}
	}

	alignedOff, alignedState, fullPrefixSHA, snapErr := ph.Snapshot()
	if snapErr != nil {
		return ScanCandidate{}, true, nil
	}

	// Re-open live path to verify scanEnd, scanEndTailAnchor, baseTailAnchor, and capture probe anchors.
	liveF, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ScanCandidate{}, false, err
		}
		return ScanCandidate{}, true, nil
	}
	defer func() { _ = liveF.Close() }()

	liveFI, err := liveF.Stat()
	if err != nil || liveFI.IsDir() {
		return ScanCandidate{}, true, nil
	}
	liveSize := liveFI.Size()
	liveInode := fileInode(liveFI)
	if liveSize < scanEnd || (liveInode != 0 && scanInode != 0 && liveInode != scanInode) {
		return ScanCandidate{}, true, nil
	}
	liveScanHead, err := computeHeadAnchors(liveF, scanEnd)
	if err != nil || liveScanHead != scanHead {
		return ScanCandidate{}, true, nil
	}
	liveScanEndTail, err := computeTailWindowAnchor(liveF, scanEnd)
	if err != nil || liveScanEndTail != scanEndTail {
		return ScanCandidate{}, true, nil
	}
	if kind == CandidateIncremental || kind == CandidateTelemetryMigration {
		if !hasNewlineBefore(liveF, baseOffset) {
			return ScanCandidate{}, true, nil
		}
		liveBaseTail, err := computeTailWindowAnchor(liveF, baseOffset)
		if err != nil || liveBaseTail != baseTailAnchor {
			return ScanCandidate{}, true, nil
		}
	}

	probeOffset := cur.Offset
	probeHead, err := computeHeadAnchors(liveF, probeOffset)
	if err != nil {
		return ScanCandidate{}, true, nil
	}
	probeTail, err := computeTailWindowAnchor(liveF, probeOffset)
	if err != nil {
		return ScanCandidate{}, true, nil
	}
	liveLastComplete, err := findLastCompleteLineOffset(liveF, liveSize)
	if err != nil {
		return ScanCandidate{}, true, nil
	}

	cur.SchemaVersion = cursorSchemaVersion
	cur.CorrelationEncodingVersion = cursorCorrelationEncodingVer
	cur.SanitizationVersion = cursorSanitizationVer
	cur.TelemetryFieldsVersion = cursorTelemetryFieldsVersion
	cur.Inode = scanInode
	cur.FirstLineSHA256 = probeHead.FirstLineSHA256
	cur.Prefix4KSHA256 = probeHead.Prefix4KSHA256
	cur.PrefixSHA256 = probeHead.Prefix4KSHA256
	cur.TailWindowSHA256 = probeTail
	cur.AlignedPrefixOffset = alignedOff
	cur.AlignedPrefixHashState = alignedState
	cur.FullPrefixSHA256 = fullPrefixSHA

	cand := ScanCandidate{
		Kind:                 kind,
		Path:                 path,
		BaseSourceGen:        baseSourceGen,
		BaseOffset:           baseOffset,
		BaseTailAnchor:       baseTailAnchor,
		ScanInode:            scanInode,
		ScanEnd:              scanEnd,
		ScanHeadAnchor:       formatHeadAnchor(scanHead),
		ScanEndTailAnchor:    scanEndTail,
		ProbeOffset:          probeOffset,
		ProbeHeadAnchor:      formatHeadAnchor(probeHead),
		ProbeTailAnchor:      probeTail,
		TranscriptComplete:   liveLastComplete == probeOffset,
		Cursor:               cur,
		BytesScanned:         scanned,
		NoChange:             kind == CandidateIncremental && probeOffset == startOffset && !needsSanitizeRewrite && !needsAnchorCalibrate,
		NeedsSanitizeRewrite: needsSanitizeRewrite,
		NeedsAnchorCalibrate: needsAnchorCalibrate,
		CostEnabled:          costEnabled,
		PersistedSourceGen:   persistedSourceGen,
	}
	return cand, false, nil
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

// evaluateCandidateAgainstStore validates cand against the live file and the cursor currently visible in store,
// computing the next CursorState and whether a disk write is needed.
func (c *Collector) evaluateCandidateAgainstStore(store port.CacheStore, path string, cand ScanCandidate) (next CursorState, needWrite bool, ok bool, err error) {
	disk, hasDisk := loadCachedCursorRaw(store, path)
	diskDirty := false
	if hasDisk {
		diskDirty = sanitizeLoadedCursor(&disk)
	}

	liveF, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return disk, false, false, nil
		}
		return disk, false, false, err
	}
	defer func() { _ = liveF.Close() }()

	liveFI, err := liveF.Stat()
	if err != nil || liveFI.IsDir() {
		return disk, false, false, nil
	}
	liveSize := liveFI.Size()
	liveInode := fileInode(liveFI)

	if cand.NoChange {
		if hasDisk && !diskDirty && disk.TelemetryFieldsVersion >= cursorTelemetryFieldsVersion && isCursorContinuousWithFile(disk, liveF, liveSize, liveInode) && disk.Offset == cand.ProbeOffset {
			if cand.CostEnabled && disk.SourceGenUnanchored {
				return disk, false, false, nil
			}
			return disk, false, true, nil
		}
		return disk, false, false, nil
	}

	switch cand.Kind {
	case CandidateIncremental:
		if !hasDisk {
			return CursorState{}, false, false, nil
		}
		if cand.ProbeOffset == disk.Offset {
			if !cand.NeedsSanitizeRewrite && !cand.NeedsAnchorCalibrate {
				return disk, false, false, nil
			}
			if !verifyZeroDeltaSanitize(disk, cand, liveF, liveSize, liveInode) {
				return disk, false, false, nil
			}
			needCal := cand.CostEnabled && disk.SourceGenUnanchored
			if !diskDirty && !needCal {
				// Already sanitized & anchored by a concurrent winner at the same offset/gen.
				return disk, false, true, nil
			}
			next = cand.Cursor.clone()
			next.SchemaVersion = cursorSchemaVersion
			next.CorrelationEncodingVersion = cursorCorrelationEncodingVer
			next.SanitizationVersion = cursorSanitizationVer
			next.TelemetryFieldsVersion = cursorTelemetryFieldsVersion
			if needCal {
				if disk.UnanchoredSawRebuild {
					next.SourceGen = maxUint64(disk.SourceGen, cand.PersistedSourceGen) + 1
				} else {
					next.SourceGen = maxUint64(1, cand.PersistedSourceGen)
				}
				next.SourceGenUnanchored = false
				next.UnanchoredSawRebuild = false
			} else {
				next.SourceGen = disk.SourceGen
				next.SourceGenUnanchored = disk.SourceGenUnanchored
				next.UnanchoredSawRebuild = disk.UnanchoredSawRebuild
			}
			return next, true, true, nil
		}

		if !verifyFiveWayIncremental(disk, cand, liveF, liveSize, liveInode) {
			return disk, false, false, nil
		}
		next = cand.Cursor.clone()
		next.SchemaVersion = cursorSchemaVersion
		next.CorrelationEncodingVersion = cursorCorrelationEncodingVer
		next.SanitizationVersion = cursorSanitizationVer
		next.TelemetryFieldsVersion = cursorTelemetryFieldsVersion
		if cand.CostEnabled && disk.SourceGenUnanchored {
			if disk.UnanchoredSawRebuild {
				next.SourceGen = maxUint64(disk.SourceGen, cand.PersistedSourceGen) + 1
			} else {
				next.SourceGen = maxUint64(1, cand.PersistedSourceGen)
			}
			next.SourceGenUnanchored = false
			next.UnanchoredSawRebuild = false
		} else {
			next.SourceGen = disk.SourceGen // Incremental commit NEVER advances SourceGen on anchored cursors.
			next.SourceGenUnanchored = disk.SourceGenUnanchored
			next.UnanchoredSawRebuild = disk.UnanchoredSawRebuild
		}
		return next, true, true, nil

	case CandidateTelemetryMigration:
		next, needWrite, ok = verifyTelemetryMigration(disk, hasDisk, cand, liveF, liveSize, liveInode)
		return next, needWrite, ok, nil

	case CandidateFullRebuild:
		if !verifyFullRebuild(disk, hasDisk, cand, liveF, liveSize, liveInode) {
			return disk, false, false, nil
		}
		next = cand.Cursor.clone()
		next.SchemaVersion = cursorSchemaVersion
		next.CorrelationEncodingVersion = cursorCorrelationEncodingVer
		next.SanitizationVersion = cursorSanitizationVer
		next.TelemetryFieldsVersion = cursorTelemetryFieldsVersion
		switch {
		case !hasDisk || (disk.SchemaVersion != cursorSchemaVersion && disk.SourceGen == 0):
			// Branch 1: Missing or legacy non-v3 schema rebuild (preserves persisted SourceGen without recompute).
			if cand.CostEnabled {
				next.SourceGen = maxUint64(1, cand.PersistedSourceGen)
				next.SourceGenUnanchored = false
				next.UnanchoredSawRebuild = false
			} else {
				next.SourceGen = 1
				next.SourceGenUnanchored = true
				next.UnanchoredSawRebuild = false
			}
		case hasDisk && disk.SchemaVersion == cursorSchemaVersion && disk.SourceGen == 0:
			// Branch 2: Broken-continuity zero-gen v3 cursor (independent of SourceGenUnanchored flag).
			isZeroOffsetSameInode := disk.Offset == 0 && (disk.Inode == 0 || disk.Inode == liveInode)
			if !isZeroOffsetSameInode {
				// Real file replacement or truncation.
				if cand.CostEnabled {
					next.SourceGen = maxUint64(1, cand.PersistedSourceGen) + 1
					next.SourceGenUnanchored = false
					next.UnanchoredSawRebuild = false
				} else {
					next.SourceGen = 1
					next.SourceGenUnanchored = true
					next.UnanchoredSawRebuild = true
				}
			} else {
				// Same-inode zero-offset initial completion.
				if !cand.CostEnabled {
					next.SourceGen = 1
					next.SourceGenUnanchored = true
					next.UnanchoredSawRebuild = disk.UnanchoredSawRebuild
				} else {
					if disk.UnanchoredSawRebuild {
						next.SourceGen = maxUint64(1, cand.PersistedSourceGen) + 1
					} else {
						next.SourceGen = maxUint64(1, cand.PersistedSourceGen)
					}
					next.SourceGenUnanchored = false
					next.UnanchoredSawRebuild = false
				}
			}
		case disk.SourceGenUnanchored:
			// Distinguish zero-offset same-inode initial completion from real file replacement/truncation.
			isZeroOffsetSameInode := disk.Offset == 0 && (disk.Inode == 0 || disk.Inode == liveInode)
			if isZeroOffsetSameInode {
				if !cand.CostEnabled {
					next.SourceGen = maxUint64(1, disk.SourceGen)
					next.SourceGenUnanchored = true
					next.UnanchoredSawRebuild = disk.UnanchoredSawRebuild
				} else {
					if disk.UnanchoredSawRebuild {
						next.SourceGen = maxUint64(disk.SourceGen, cand.PersistedSourceGen) + 1
					} else {
						next.SourceGen = maxUint64(1, cand.PersistedSourceGen)
					}
					next.SourceGenUnanchored = false
					next.UnanchoredSawRebuild = false
				}
			} else {
				// Real file replacement or truncation.
				if !cand.CostEnabled {
					next.SourceGen = maxUint64(1, disk.SourceGen) + 1
					next.SourceGenUnanchored = true
					next.UnanchoredSawRebuild = true
				} else {
					next.SourceGen = maxUint64(disk.SourceGen, cand.PersistedSourceGen) + 1
					next.SourceGenUnanchored = false
					next.UnanchoredSawRebuild = false
				}
			}
		case disk.Offset == 0 && (disk.Inode == 0 || disk.Inode == liveInode) && disk.SourceGen >= 1:
			next.SourceGen = disk.SourceGen
			next.SourceGenUnanchored = false
			next.UnanchoredSawRebuild = false
		default:
			next.SourceGen = maxUint64(disk.SourceGen, cand.PersistedSourceGen) + 1
			next.SourceGenUnanchored = false
			next.UnanchoredSawRebuild = false
		}
		return next, true, true, nil

	default:
		return disk, false, false, nil
	}
}

func (c *Collector) commitCandidateIntoStore(store port.CacheStore, path string, cand ScanCandidate) (CursorState, bool, error) {
	next, needWrite, ok, err := c.evaluateCandidateAgainstStore(store, path, cand)
	if err != nil || !ok {
		return next, false, err
	}
	if needWrite && store != nil {
		encoded, mErr := json.Marshal(next)
		if mErr != nil {
			return next, false, mErr
		}
		if wErr := store.WriteAtomic(cacheBucketTranscript, path, encoded); wErr != nil {
			return next, false, wErr
		}
	}
	return next, true, nil
}

// CommitCandidate executes lock-guarded anchor verification (five-way incremental, zero-delta sanitize/calibrate,
// or broken-continuity full rebuild) and atomically persists the cursor. Under ConditionalStagingCacheStore
// (PrepareRender), writes are staged in memory for read-your-writes and final lock-held verification/persistence
// runs during StagingCacheStore.Commit.
func (c *Collector) CommitCandidate(path string, cand ScanCandidate) (CursorState, bool, error) {
	if path == "" {
		return CursorState{}, false, nil
	}

	// Read-only view (Inspect): strictly zero disk writes.
	if ro, isRO := c.cache.(port.ReadOnlyCacheStore); isRO && ro.IsReadOnly() {
		next, _, ok, err := c.evaluateCandidateAgainstStore(c.cache, path, cand)
		return next, ok, err
	}

	// Conditional staging view (PrepareRender): evaluate against real commitBase so re-staging
	// (e.g. mid-render false->true recalibration) stays anchored to real disk state, while staging
	// previewBytes in memory for read-your-writes (LoadAgySteps) and deferring real lock-held commit.
	if condStaging, isCond := c.cache.(port.ConditionalStagingCacheStore); isCond {
		previewNext, needWrite, ok, err := c.evaluateCandidateAgainstStore(c.baselineStore(), path, cand)
		if err != nil || !ok {
			return previewNext, false, err
		}
		if !needWrite {
			return previewNext, true, nil
		}
		previewBytes, mErr := json.Marshal(previewNext)
		if mErr != nil {
			return previewNext, false, mErr
		}
		candCopy := cand
		candCopy.Cursor = cand.Cursor.clone()
		targetBase := c.commitBase
		condStaging.StageConditional(cacheBucketTranscript, path, previewBytes, func(ctx context.Context) error {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if targetBase == nil {
				return nil
			}
			var committed bool
			var commitErr error
			if lcs, hasLock := targetBase.(port.LockedCacheStore); hasLock {
				lockErr := lcs.WithEntryLock(cacheBucketTranscript, path, func(locked port.CacheStore) error {
					if ctx != nil && ctx.Err() != nil {
						return ctx.Err()
					}
					_, okInLock, cErr := c.commitCandidateIntoStore(locked, path, candCopy)
					committed = okInLock
					commitErr = cErr
					return cErr
				})
				if lockErr != nil {
					return lockErr
				}
			} else {
				unlock := c.shared.lockPath(path)
				_, committed, commitErr = c.commitCandidateIntoStore(targetBase, path, candCopy)
				unlock()
			}
			if commitErr != nil {
				return commitErr
			}
			if !committed {
				return port.ErrStagedCommitConflict
			}
			return nil
		})
		return previewNext, true, nil
	}

	// Direct writable path: use cross-instance LockedCacheStore.WithEntryLock when available.
	if lcs, hasLock := c.cache.(port.LockedCacheStore); hasLock {
		var committedCur CursorState
		var committed bool
		err := lcs.WithEntryLock(cacheBucketTranscript, path, func(locked port.CacheStore) error {
			cur, okInLock, cErr := c.commitCandidateIntoStore(locked, path, cand)
			committedCur = cur
			committed = okInLock
			return cErr
		})
		if err != nil {
			return committedCur, false, err
		}
		return committedCur, committed, nil
	}

	unlock := c.shared.lockPath(path)
	defer unlock()
	return c.commitCandidateIntoStore(c.cache, path, cand)
}

// Collect scans only newly appended bytes of the resolved transcript/rollout file, resetting
// automatically when truncated/rewritten or when upgrading from legacy v1/v2 cursors.
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	_, _ = c.CollectWithStatus(ctx, state)
	return nil
}

// CollectWithStatus executes bounded v3 transcript/rollout scanning and classifies the outcome for SWR.
func (c *Collector) CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (port.CollectStatus, error) {
	c.lastBytesRead.Store(0)
	if state == nil {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return port.CollectStatusCanceled, nil
	}
	path := c.resolvePath(state)
	if path == "" {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	// Persist resolved canonical path back onto state for downstream SWR/diagnostics.
	if state.Workspace.TranscriptPath == "" {
		state.Workspace.TranscriptPath = path
	}

	var (
		committed CursorState
		lastDisk  CursorState
		settled   bool
	)

	for attempt := 0; attempt < maxScanAttempts; attempt++ {
		if ctx != nil && ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return port.CollectStatusCanceled, nil
			}
			return port.CollectStatusFailedOrTimeout, ctx.Err()
		}

		cand, err := c.ScanToCandidateWithHints(ctx, path, state.HostID, state.Workspace.SessionID, state.CostEnabled, state.PersistedSourceGen)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrInvalid) {
				return port.CollectStatusEmptyOrUnsupported, nil
			}
			if errors.Is(err, context.Canceled) {
				return port.CollectStatusCanceled, nil
			}
			return port.CollectStatusFailedOrTimeout, err
		}
		c.lastBytesRead.Store(cand.BytesScanned)

		if cand.NoChange {
			committed = cand.Cursor
			settled = true
			break
		}

		cur, ok, err := c.CommitCandidate(path, cand)
		if err != nil {
			return port.CollectStatusFailedOrTimeout, err
		}
		if ok {
			committed = cur
			settled = true
			break
		}
		if cur.SchemaVersion == cursorSchemaVersion && cur.SourceGen > 0 {
			lastDisk = cur
		}
		// Rejected by concurrent writer/mutation -> retry bounded scan.
	}

	if !settled {
		if lastDisk.SchemaVersion == cursorSchemaVersion && lastDisk.SourceGen > 0 {
			committed = lastDisk
		} else {
			return port.CollectStatusFailedOrTimeout, ErrScanAborted
		}
	}

	if ctx != nil && ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return port.CollectStatusCanceled, nil
		}
		return port.CollectStatusFailedOrTimeout, ctx.Err()
	}

	now := time.Now()
	if c.nowFn != nil {
		now = c.nowFn()
	}

	var sub agySubagentSummary
	if strings.EqualFold(state.HostID, "agy") || strings.Contains(filepath.ToSlash(path), "/.system_generated/") {
		sub = c.scanAgySubagents(path, now)
	}

	committed.applyToState(state, sub, now)
	state.TranscriptComplete = c.IsCandidateCoveringLiveCompleteLines(path, committed.Offset)
	return port.CollectStatusOK, nil
}

// LoadAgySteps returns main-agent PLANNER_RESPONSE step observations for path.
// When backed by ReadOnlyCacheStore and the live file has unscanned complete lines, it performs
// a zero-write read-only scan so InspectService stays 100% consistent with RenderService.
func (c *Collector) LoadAgySteps(path string) []hud.AgyStepObservation {
	cur, ok := c.LoadCachedCursor(path)
	if ro, isRO := c.cache.(port.ReadOnlyCacheStore); isRO && ro.IsReadOnly() {
		if !ok || cur.SchemaVersion != cursorSchemaVersion || !c.IsCandidateCoveringLiveCompleteLines(path, cur.Offset) {
			if cand, err := c.ScanToCandidate(context.Background(), path, "agy", ""); err == nil {
				cur = cand.Cursor
				ok = true
			}
		}
	}
	if !ok || len(cur.AgyStepResponses) == 0 {
		return nil
	}
	out := make([]hud.AgyStepObservation, 0, len(cur.AgyStepResponses))
	for _, r := range cur.AgyStepResponses {
		out = append(out, hud.AgyStepObservation{
			StepIndex:    r.StepIndex,
			HasStepIndex: r.HasStepIndex,
			OutputTokens: r.OutputTokens,
			TimestampMs:  r.TimestampMs,
		})
	}
	return out
}

// VerifyAgyCompleteNonBYOM checks whether the live Agy transcript for state exists, matches
// full head/tail/inode anchors, covers all complete '\n' lines currently on disk, and contains
// zero BYOM models. If new complete lines or in-place rewrites occurred, it performs a bounded
// rescan and re-verifies anchors + live complete-line coverage on the same file handle.
func (c *Collector) VerifyAgyCompleteNonBYOM(ctx context.Context, state *hud.CanonicalState) (verifiedNonBYOM bool, sawBYOM bool) {
	if state == nil {
		return false, false
	}
	path := c.resolvePath(state)
	if path == "" {
		return false, false
	}
	cur, hasCur := c.LoadCachedCursor(path)
	if hasCur && cur.SchemaVersion == cursorSchemaVersion && !cur.SawBYOM {
		if f, err := os.Open(path); err == nil {
			fi, sErr := f.Stat()
			if sErr == nil && !fi.IsDir() {
				if isCursorContinuousWithFile(cur, f, fi.Size(), fileInode(fi)) {
					if lastComplete, lErr := findLastCompleteLineOffset(f, fi.Size()); lErr == nil && lastComplete == cur.Offset {
						_ = f.Close()
						return true, false
					}
				}
			}
			_ = f.Close()
		}
	}
	// Live file has unscanned complete lines, anchor/inode mismatch, or no v3 cursor -> rescan within ctx budget.
	if ctx != nil && ctx.Err() != nil {
		if hasCur && cur.SawBYOM {
			return false, true
		}
		return false, false
	}
	cand, err := c.ScanToCandidate(ctx, path, "agy", state.Workspace.SessionID)
	if err != nil {
		if hasCur && cur.SawBYOM {
			return false, true
		}
		return false, false
	}
	if cand.Cursor.SawBYOM {
		return false, true
	}
	if !cand.TranscriptComplete {
		return false, false
	}
	// Re-verify candidate head/tail/inode anchors and live complete-line coverage on a single open handle.
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return false, false
	}
	if !isCursorContinuousWithFile(cand.Cursor, f, fi.Size(), fileInode(fi)) {
		return false, false
	}
	lastComplete, err := findLastCompleteLineOffset(f, fi.Size())
	if err != nil || lastComplete != cand.ProbeOffset {
		return false, false
	}
	return true, false
}

// CollectWithContinuityCheck implements port.RolloutContinuityVerifier strictly read-only on a
// SINGLE open file descriptor: it verifies exact full-prefix [0, check.ExpectedOffset) SHA-256
// continuity AND reads the live rollout measurement from the exact same open *os.File, eliminating
// mid-file >4 KiB tamper blind spots and check-to-read path-swap TOCTOU races.
func (c *Collector) CollectWithContinuityCheck(
	ctx context.Context,
	state *hud.CanonicalState,
	check port.RolloutContinuityCheck,
) (port.CollectStatus, bool, error) {
	if state == nil {
		return port.CollectStatusEmptyOrUnsupported, false, nil
	}
	if ctx != nil && ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return port.CollectStatusCanceled, false, nil
		}
		return port.CollectStatusFailedOrTimeout, false, ctx.Err()
	}
	expectedSHA := strings.ToLower(strings.TrimSpace(check.ExpectedFullPrefixSHA))
	if check.ExpectedOffset <= 0 || len(expectedSHA) != 64 {
		return port.CollectStatusOK, false, nil
	}
	path := c.resolvePath(state)
	if path == "" {
		return port.CollectStatusEmptyOrUnsupported, false, nil
	}

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrInvalid) {
			return port.CollectStatusEmptyOrUnsupported, false, nil
		}
		return port.CollectStatusFailedOrTimeout, false, err
	}
	defer func() { _ = f.Close() }()

	if c.continuityAfterOpenHook != nil {
		c.continuityAfterOpenHook(path)
	}

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return port.CollectStatusEmptyOrUnsupported, false, nil
	}
	scanEnd := fi.Size()
	if scanEnd < check.ExpectedOffset {
		return port.CollectStatusOK, false, nil
	}
	scanInode := fileInode(fi)
	scanHead, err := computeHeadAnchors(f, scanEnd)
	if err != nil {
		return port.CollectStatusDegraded, false, nil
	}
	scanEndTail, err := computeTailWindowAnchor(f, scanEnd)
	if err != nil {
		return port.CollectStatusDegraded, false, nil
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return port.CollectStatusDegraded, false, err
	}

	cur := newEmptyCursor(scanInode, HeadAnchor{FirstLineSHA256: emptySHA256Hex, Prefix4KSHA256: emptySHA256Hex}, emptySHA256Hex)
	cur.SourceGen = 0
	ph := newAlignedPrefixHasher()
	expectedPrefixHash := sha256.New()
	var (
		totalRead       int64
		prefixRemaining = check.ExpectedOffset
	)

	lr := io.LimitReader(f, scanEnd)
	reader := bufio.NewReaderSize(lr, 64*1024)
	for ctx == nil || ctx.Err() == nil {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			n := int64(len(line))
			totalRead += n
			if prefixRemaining > 0 {
				take := n
				if take > prefixRemaining {
					take = prefixRemaining
				}
				_, _ = expectedPrefixHash.Write(line[:take])
				prefixRemaining -= take
			}
			if line[len(line)-1] == '\n' {
				ph.Write(line)
				cur.applyLineWithContext(line, state.Workspace.SessionID)
				cur.Offset += n
			}
		}
		if readErr != nil {
			break
		}
	}
	if ctx != nil && ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return port.CollectStatusCanceled, false, nil
		}
		return port.CollectStatusFailedOrTimeout, false, ctx.Err()
	}
	if totalRead < scanEnd || prefixRemaining != 0 {
		return port.CollectStatusDegraded, false, nil
	}
	if hex.EncodeToString(expectedPrefixHash.Sum(nil)) != expectedSHA {
		return port.CollectStatusOK, false, nil
	}

	// Re-verify the exact same open FD did not shrink or mutate in-place during streaming.
	fiAfter, err := f.Stat()
	if err != nil || fiAfter.Size() < scanEnd {
		return port.CollectStatusDegraded, false, nil
	}
	afterHead, err := computeHeadAnchors(f, scanEnd)
	if err != nil || afterHead != scanHead {
		return port.CollectStatusDegraded, false, nil
	}
	afterTail, err := computeTailWindowAnchor(f, scanEnd)
	if err != nil || afterTail != scanEndTail {
		return port.CollectStatusDegraded, false, nil
	}

	alignedOff, alignedState, fullSHA, err := ph.Snapshot()
	if err != nil {
		return port.CollectStatusDegraded, false, nil
	}
	probeHead, err := computeHeadAnchors(f, cur.Offset)
	if err != nil {
		return port.CollectStatusDegraded, false, nil
	}
	probeTail, err := computeTailWindowAnchor(f, cur.Offset)
	if err != nil {
		return port.CollectStatusDegraded, false, nil
	}
	lastComplete, err := findLastCompleteLineOffset(f, fiAfter.Size())
	if err != nil {
		return port.CollectStatusDegraded, false, nil
	}

	cur.FirstLineSHA256 = probeHead.FirstLineSHA256
	cur.Prefix4KSHA256 = probeHead.Prefix4KSHA256
	cur.PrefixSHA256 = probeHead.Prefix4KSHA256
	cur.TailWindowSHA256 = probeTail
	cur.AlignedPrefixOffset = alignedOff
	cur.AlignedPrefixHashState = alignedState
	cur.FullPrefixSHA256 = fullSHA

	// Preserve cached SourceGen read-only if a continuous cached cursor exists;
	// otherwise clear stale input SourceGen to 0 so evicted caches do not falsely mismatch.
	state.SourceGen = 0
	if cached, ok := c.LoadCachedCursor(path); ok && cached.SourceGen > 0 && isCursorContinuousWithFile(cached, f, fiAfter.Size(), scanInode) {
		cur.SourceGen = cached.SourceGen
	}

	now := time.Now()
	if c.nowFn != nil {
		now = c.nowFn()
	}
	if state.Workspace.TranscriptPath == "" {
		state.Workspace.TranscriptPath = path
	}
	cur.applyToState(state, agySubagentSummary{}, now)
	state.TranscriptComplete = lastComplete == cur.Offset
	return port.CollectStatusOK, true, nil
}

var (
	_ port.StatusCollector           = (*Collector)(nil)
	_ port.CacheScopedCollector      = (*Collector)(nil)
	_ port.RolloutContinuityVerifier = (*Collector)(nil)
)
