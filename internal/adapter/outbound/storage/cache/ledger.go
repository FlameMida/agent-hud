package cache

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	ledgerFileName     = "daily-cost.json"
	ledgerLockStaleAge = 2 * time.Second
	ledgerWriteWindow  = 30 * time.Second
	ledgerRetainDays   = 14
)

// CostLedger maintains cross-session daily and weekly spend totals with O_EXCL file locking
// and 30-second write throttling for unchanged/minor updates.
type CostLedger struct {
	cacheDir      string
	writeThrottle time.Duration
	mu            sync.Mutex
	mem           *ledgerPayload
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

	// Load latest state from disk or in-memory snapshot.
	data := l.loadUnlocked(ledgerPath)
	if data.Days == nil {
		data.Days = make(map[string]map[string]float64)
	}
	if data.Days[dayKey] == nil {
		data.Days[dayKey] = make(map[string]float64)
	}

	prev, existed := data.Days[dayKey][sessionID]
	newVal := sessionUSD
	if existed && prev > newVal {
		newVal = prev
	}
	data.Days[dayKey][sessionID] = newVal
	pruneOldDays(data.Days, now.UTC(), ledgerRetainDays)

	todayUSD, weekUSD = summarizeDays(data.Days, now.UTC())
	l.mem = cloneLedger(data)

	// Decide whether to flush to disk: always write on brand-new session/file,
	// or when value changed and 30s write throttle window has elapsed.
	changed := !existed || math.Abs(newVal-prev) >= 1e-6
	elapsed := time.Duration(now.UTC().Unix()-data.LastWriteUnix) * time.Second
	shouldFlush := !existed || (changed && (data.LastWriteUnix == 0 || elapsed >= l.writeThrottle))

	if shouldFlush {
		if unlock, lErr := acquireExclusiveLock(ledgerPath + ".lock"); lErr == nil {
			defer unlock()
			// Re-read under lock to avoid clobbering concurrent processes.
			disk := l.loadFromDisk(ledgerPath)
			mergeLedgerDays(disk.Days, data.Days)
			pruneOldDays(disk.Days, now.UTC(), ledgerRetainDays)
			disk.LastWriteUnix = now.UTC().Unix()
			if encoded, mErr := json.Marshal(disk); mErr == nil {
				_ = writeAtomic0600(ledgerPath, encoded)
			}
			todayUSD, weekUSD = summarizeDays(disk.Days, now.UTC())
			l.mem = cloneLedger(disk)
		}
	}

	return todayUSD, weekUSD, nil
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

func pruneOldDays(days map[string]map[string]float64, now time.Time, retain int) {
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

func acquireExclusiveLock(lockPath string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		// Break stale lock files older than 2s.
		if fi, sErr := os.Stat(lockPath); sErr == nil && time.Since(fi.ModTime()) > ledgerLockStaleAge {
			_ = os.Remove(lockPath)
			continue
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}
