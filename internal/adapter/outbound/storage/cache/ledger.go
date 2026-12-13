package cache

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	ledgerFileName       = "daily-cost.json"
	ledgerLockStaleAge   = 2 * time.Second
	ledgerFlushLockLimit = 150 * time.Millisecond
	ledgerWriteWindow    = 30 * time.Second
	ledgerRetainDays     = 14
	maxSessionsPerDay    = 512
	maxOverflowTracked   = 2048
	overflowSessionKey   = "_overflow"
)

// CostLedger maintains cross-session daily and weekly spend totals with O_EXCL file locking,
// bounded daily session cardinality, delta-tracked overflow watermarks, 30-second write throttling,
// non-blocking long-lived in-memory hot path, and context-bounded Flush.
type CostLedger struct {
	cacheDir        string
	writeThrottle   time.Duration
	mu              sync.Mutex
	inMemoryHotPath bool
	mem             *ledgerPayload
	overflowSeen    map[string]map[string]float64 // day -> sessionID -> max cumulative USD folded into _overflow
	dirty           bool
}

type ledgerPayload struct {
	LastWriteUnix int64                         `json:"lastWriteUnix"`
	Days          map[string]map[string]float64 `json:"days"`
}

// NewCostLedger creates a CostLedger rooted at cacheDir.
func NewCostLedger(cacheDir string) *CostLedger {
	return &CostLedger{
		cacheDir:      cacheDir,
		writeThrottle: ledgerWriteWindow,
	}
}

// SetInMemoryHotPath configures long-lived MCP/Daemon mode where RecordAndSummarize updates
// memory directly with zero file-lock contention and disk persistence is deferred to FlushWithContext.
func (l *CostLedger) SetInMemoryHotPath(enabled bool) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.inMemoryHotPath = enabled
	l.mu.Unlock()
}

// RecordAndSummarize records the session's cumulative USD spend without double-counting
// historical values for the same sessionID and returns today's and 7-day rolling totals.
func (l *CostLedger) RecordAndSummarize(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64, err error) {
	if l == nil || l.cacheDir == "" {
		return sessionUSD, sessionUSD, nil
	}
	if sessionUSD < 0 || math.IsNaN(sessionUSD) || math.IsInf(sessionUSD, 0) {
		sessionUSD = 0
	}
	if sessionID == "" {
		sessionID = "_anonymous"
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	dayKey := now.UTC().Format("2006-01-02")
	ledgerPath := filepath.Join(l.cacheDir, ledgerFileName)

	// Load latest state from disk merged with in-memory buffered updates.
	// In long-lived in-memory hot-path mode, read disk at most once (cold seed) and never acquire locks on hot path.
	var data *ledgerPayload
	if l.inMemoryHotPath {
		if l.mem == nil {
			l.mem = l.loadFromDisk(ledgerPath)
		}
		data = l.mem
	} else {
		data = l.loadUnlocked(ledgerPath)
	}
	if data.Days == nil {
		data.Days = make(map[string]map[string]float64)
	}
	if data.Days[dayKey] == nil {
		data.Days[dayKey] = make(map[string]float64)
	}

	dayMap := data.Days[dayKey]
	prev, existed := dayMap[sessionID]
	changed := false
	isBrandNewSession := !existed

	if !existed && sessionID != overflowSessionKey && countNonOverflowKeys(dayMap) >= maxSessionsPerDay {
		// Day reached max distinct session cardinality; apply ONLY the positive delta over
		// this session's watermark so repeated cumulative reports never double-count.
		isBrandNewSession = false
		delta := l.overflowDeltaUnlocked(dayKey, sessionID, sessionUSD)
		if delta >= 1e-6 {
			dayMap[overflowSessionKey] += delta
			changed = true
		}
	} else {
		newVal := sessionUSD
		if existed && prev > newVal {
			newVal = prev
		}
		dayMap[sessionID] = newVal
		changed = !existed || math.Abs(newVal-prev) >= 1e-6
	}

	l.capAllDaysUnlocked(data.Days, dayKey, sessionID, maxSessionsPerDay)
	pruneOldDays(data.Days, now.UTC(), ledgerRetainDays)
	pruneOldDays(l.overflowSeen, now.UTC(), ledgerRetainDays)

	todayUSD, weekUSD = summarizeDays(data.Days, now.UTC())
	if !l.inMemoryHotPath {
		l.mem = cloneLedger(data)
	}
	if changed {
		l.dirty = true
	}

	if l.inMemoryHotPath {
		return todayUSD, weekUSD, nil
	}

	// Decide whether to flush to disk: always write on brand-new session/file,
	// or when value changed and 30s write throttle window has elapsed.
	elapsed := time.Duration(now.UTC().Unix()-data.LastWriteUnix) * time.Second
	shouldFlush := isBrandNewSession || (changed && (data.LastWriteUnix == 0 || elapsed >= l.writeThrottle))

	if shouldFlush {
		if flushedToday, flushedWeek, pErr := l.persistUnlocked(ledgerPath, now, 100*time.Millisecond, dayKey, sessionID); pErr == nil {
			todayUSD, weekUSD = flushedToday, flushedWeek
		}
	}

	return todayUSD, weekUSD, nil
}

// Flush persists any buffered in-memory ledger updates under file lock.
// Intended to be called before a long-lived companion daemon exits cleanly.
func (l *CostLedger) Flush(now time.Time) error {
	return l.FlushWithContext(context.Background(), now)
}

// FlushWithContext persists buffered in-memory ledger updates with a file-lock budget capped at
// min(150ms, remaining ctx deadline) so EOF shutdown never stalls on external lock contention.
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

	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.dirty || l.mem == nil {
		return nil
	}
	ledgerPath := filepath.Join(l.cacheDir, ledgerFileName)
	_, _, err := l.persistUnlocked(ledgerPath, now, lockWait, "", "")
	return err
}

// FlushContext satisfies port.Flusher by delegating to FlushWithContext using time.Now.
func (l *CostLedger) FlushContext(ctx context.Context) error {
	return l.FlushWithContext(ctx, time.Now())
}

var _ port.Flusher = (*CostLedger)(nil)

// StartPeriodicFlush runs a low-frequency background ticker that flushes dirty in-memory
// ledger updates with FlushWithContext until ctx is canceled. Returns a stop function that
// cancels the ticker and waits for the goroutine to exit cleanly.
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
				_ = l.FlushWithContext(flushCtx, time.Now())
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// PreviewSummary computes today's and 7-day rolling spend including a hypothetical update for
// (sessionID, sessionUSD) without mutating ledger state or performing disk writes.
// In long-lived in-memory hot-path mode it reads only from memory after a single cold seed.
func (l *CostLedger) PreviewSummary(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64) {
	if l == nil || l.cacheDir == "" {
		return sessionUSD, sessionUSD
	}
	if sessionUSD < 0 || math.IsNaN(sessionUSD) || math.IsInf(sessionUSD, 0) {
		sessionUSD = 0
	}
	if sessionID == "" {
		sessionID = "_anonymous"
	}
	if now.IsZero() {
		now = time.Now()
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	ledgerPath := filepath.Join(l.cacheDir, ledgerFileName)
	var data *ledgerPayload
	if l.inMemoryHotPath {
		if l.mem == nil {
			l.mem = l.loadFromDisk(ledgerPath)
		}
		data = l.mem
	} else {
		data = l.loadUnlocked(ledgerPath)
	}

	nowUTC := now.UTC()
	todayUSD, weekUSD = summarizeDays(data.Days, nowUTC)

	dayKey := nowUTC.Format("2006-01-02")
	var prev float64
	if dayMap := data.Days[dayKey]; dayMap != nil {
		if v, ok := dayMap[sessionID]; ok {
			prev = v
		} else if l.overflowSeen != nil && l.overflowSeen[dayKey] != nil {
			prev = l.overflowSeen[dayKey][sessionID]
		}
	}
	if delta := sessionUSD - prev; delta > 0 {
		todayUSD += delta
		weekUSD += delta
	}
	return todayUSD, weekUSD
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
	defer l.mu.Unlock()

	ledgerPath := filepath.Join(l.cacheDir, ledgerFileName)
	var data *ledgerPayload
	if l.inMemoryHotPath {
		if l.mem == nil {
			l.mem = l.loadFromDisk(ledgerPath)
		}
		data = l.mem
	} else {
		data = l.loadUnlocked(ledgerPath)
	}
	nowUTC := now.UTC()
	todayUSD, weekUSD = summarizeDays(data.Days, nowUTC)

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
	return todayUSD, weekUSD, len(uniqueSessions)
}

func (l *CostLedger) persistUnlocked(ledgerPath string, now time.Time, lockWait time.Duration, protectDay, protectKey string) (float64, float64, error) {
	unlock, err := paths.AcquireFileLock(ledgerPath+".lock", ledgerLockStaleAge, lockWait)
	if err != nil {
		return 0, 0, err
	}
	defer unlock()

	disk := l.loadFromDisk(ledgerPath)
	mergeLedgerDays(disk.Days, l.mem.Days)
	l.capAllDaysUnlocked(disk.Days, protectDay, protectKey, maxSessionsPerDay)
	pruneOldDays(disk.Days, now.UTC(), ledgerRetainDays)
	pruneOldDays(l.overflowSeen, now.UTC(), ledgerRetainDays)
	disk.LastWriteUnix = now.UTC().Unix()

	encoded, err := json.Marshal(disk)
	if err != nil {
		return 0, 0, err
	}
	if err := writeAtomic0600(ledgerPath, encoded); err != nil {
		return 0, 0, err
	}
	l.mem = cloneLedger(disk)
	l.dirty = false
	todayUSD, weekUSD := summarizeDays(disk.Days, now.UTC())
	return todayUSD, weekUSD, nil
}

func (l *CostLedger) overflowDeltaUnlocked(dayKey, sessionID string, sessionUSD float64) float64 {
	if l.overflowSeen == nil {
		l.overflowSeen = make(map[string]map[string]float64)
	}
	seenDay := l.overflowSeen[dayKey]
	if seenDay == nil {
		seenDay = make(map[string]float64)
		l.overflowSeen[dayKey] = seenDay
	}
	prev := seenDay[sessionID]
	if sessionUSD <= prev {
		return 0
	}
	if _, existed := seenDay[sessionID]; !existed && len(seenDay) >= maxOverflowTracked {
		// Bound in-memory watermark table against pathological infinite-session-ID callers.
		return 0
	}
	seenDay[sessionID] = sessionUSD
	return sessionUSD - prev
}

func (l *CostLedger) loadUnlocked(path string) *ledgerPayload {
	disk := l.loadFromDisk(path)
	if l.mem != nil {
		mergeLedgerDays(disk.Days, l.mem.Days)
		if l.mem.LastWriteUnix > disk.LastWriteUnix {
			disk.LastWriteUnix = l.mem.LastWriteUnix
		}
	}
	return disk
}

func (l *CostLedger) loadFromDisk(path string) *ledgerPayload {
	p := &ledgerPayload{Days: make(map[string]map[string]float64)}
	raw, err := os.ReadFile(path)
	if err != nil {
		return p
	}
	if err := json.Unmarshal(raw, p); err != nil || p.Days == nil {
		return &ledgerPayload{Days: make(map[string]map[string]float64)}
	}
	return p
}

func mergeLedgerDays(dst, src map[string]map[string]float64) {
	for day, sessions := range src {
		if dst[day] == nil {
			dst[day] = make(map[string]float64, len(sessions))
		}
		for sid, val := range sessions {
			if val > dst[day][sid] {
				dst[day][sid] = val
			}
		}
	}
}

func countNonOverflowKeys(dayMap map[string]float64) int {
	n := len(dayMap)
	if _, has := dayMap[overflowSessionKey]; has {
		n--
	}
	return n
}

func (l *CostLedger) capAllDaysUnlocked(days map[string]map[string]float64, protectDay, protectKey string, limit int) {
	if limit <= 0 {
		return
	}
	for day, dayMap := range days {
		if countNonOverflowKeys(dayMap) <= limit {
			continue
		}
		keys := make([]string, 0, len(dayMap))
		for k := range dayMap {
			if k == overflowSessionKey {
				continue
			}
			if day == protectDay && k == protectKey {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		keepLimit := limit
		if day == protectDay && protectKey != "" && protectKey != overflowSessionKey {
			if _, has := dayMap[protectKey]; has && keepLimit > 0 {
				keepLimit--
			}
		}
		if len(keys) <= keepLimit {
			continue
		}
		for _, k := range keys[keepLimit:] {
			delta := l.overflowDeltaUnlocked(day, k, dayMap[k])
			if delta > 0 {
				dayMap[overflowSessionKey] += delta
			}
			delete(dayMap, k)
		}
	}
}

func pruneOldDays(days map[string]map[string]float64, now time.Time, retain int) {
	if len(days) == 0 {
		return
	}
	cutoff := now.AddDate(0, 0, -retain).Format("2006-01-02")
	for day := range days {
		if day < cutoff {
			delete(days, day)
		}
	}
}

func summarizeDays(days map[string]map[string]float64, now time.Time) (todayUSD, weekUSD float64) {
	todayKey := now.Format("2006-01-02")
	weekCutoff := now.AddDate(0, 0, -6).Format("2006-01-02")
	for day, sessions := range days {
		var sum float64
		for _, v := range sessions {
			sum += v
		}
		if day == todayKey {
			todayUSD += sum
		}
		if day >= weekCutoff && day <= todayKey {
			weekUSD += sum
		}
	}
	return todayUSD, weekUSD
}

func cloneLedger(src *ledgerPayload) *ledgerPayload {
	cp := &ledgerPayload{
		LastWriteUnix: src.LastWriteUnix,
		Days:          make(map[string]map[string]float64, len(src.Days)),
	}
	for day, sessions := range src.Days {
		cp.Days[day] = make(map[string]float64, len(sessions))
		for sid, v := range sessions {
			cp.Days[day][sid] = v
		}
	}
	return cp
}
