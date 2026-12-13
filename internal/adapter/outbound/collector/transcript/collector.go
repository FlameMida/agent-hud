package transcript

import (
	"bufio"
	"context"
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

const cacheBucketTranscript = "transcript"

// Option configures a transcript Collector.
type Option func(*Collector)

// WithEnv supplies environment variables (HOME, ANTIGRAVITY_CLI_CONFIG_DIR, AGY_CONFIG_DIR, CODEX_HOME).
func WithEnv(env map[string]string) Option {
	return func(c *Collector) { c.env = env }
}

// WithNowFn injects a controllable clock for subagent liveness and duration calculations.
func WithNowFn(fn func() time.Time) Option {
	return func(c *Collector) {
		if fn != nil {
			c.nowFn = fn
		}
	}
}

// Collector incrementally parses multi-host JSONL transcripts and persisted Codex rollouts
// using SchemaVersion=2 byte-offset cursors.
type Collector struct {
	cache         port.CacheStore
	env           map[string]string
	nowFn         func() time.Time
	lastBytesRead atomic.Int64

	subMu     sync.Mutex
	subCache  map[string]agySubagentCacheEntry
	subParses atomic.Int64

	rolloutMu    sync.Mutex
	rolloutPaths map[string]string
}

// NewCollector constructs a transcript Collector backed by CacheStore with optional configuration.
func NewCollector(cache port.CacheStore, opts ...Option) *Collector {
	c := &Collector{
		cache:        cache,
		nowFn:        time.Now,
		subCache:     make(map[string]agySubagentCacheEntry),
		rolloutPaths: make(map[string]string),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Name returns the collector name.
func (c *Collector) Name() string { return "transcript" }

// RequiredBy returns the segment IDs that rely on transcript telemetry.
func (c *Collector) RequiredBy() []string {
	return []string{"tokens", "speed", "cache", "duration", "tools", "agents", "tasks", "mcp", "session"}
}

// LastBytesRead reports the number of transcript bytes scanned during the most recent Collect call.
func (c *Collector) LastBytesRead() int64 {
	return c.lastBytesRead.Load()
}

// SubagentFileParses reports cumulative disk parses of Agy subagent JSON files (for cache hit tests).
func (c *Collector) SubagentFileParses() int64 {
	return c.subParses.Load()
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

// Collect scans only newly appended bytes of the resolved transcript/rollout file, resetting
// automatically when truncated/rewritten or when upgrading from legacy v1 cursors.
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	_, _ = c.CollectWithStatus(ctx, state)
	return nil
}

// CollectWithStatus executes incremental transcript/rollout scanning and classifies the outcome for SWR.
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

	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.CollectStatusEmptyOrUnsupported, nil
		}
		return port.CollectStatusFailedOrTimeout, err
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	fileSize := fi.Size()
	inode := fileInode(fi)
	prefixSHA, err := computePrefixSHA256(f, fileSize)
	if err != nil {
		return port.CollectStatusFailedOrTimeout, err
	}

	cur := newEmptyCursor(inode, prefixSHA)
	startOffset := int64(0)
	if c.cache != nil {
		if raw, _, hit := c.cache.Read(cacheBucketTranscript, path); hit {
			var cached CursorState
			if json.Unmarshal(raw, &cached) == nil && canResumeCursor(cached, f, fileSize, inode, prefixSHA) {
				cur = cached
				startOffset = cached.Offset
			}
		}
	}

	if startOffset < fileSize {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return port.CollectStatusFailedOrTimeout, err
		}
		reader := bufio.NewReaderSize(f, 64*1024)
		var scanned int64
		for ctx == nil || ctx.Err() == nil {
			line, readErr := reader.ReadBytes('\n')
			if len(line) > 0 {
				scanned += int64(len(line))
				if line[len(line)-1] == '\n' {
					cur.applyLine(line)
					cur.Offset += int64(len(line))
				}
			}
			if readErr != nil {
				break
			}
		}
		c.lastBytesRead.Store(scanned)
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

	cur.SchemaVersion = cursorSchemaVersion
	cur.Inode = inode
	cur.PrefixSHA256 = prefixSHA
	cur.applyToState(state, sub, now)

	if c.cache != nil && (ctx == nil || ctx.Err() == nil) {
		if encoded, mErr := json.Marshal(cur); mErr == nil {
			_ = c.cache.WriteAtomic(cacheBucketTranscript, path, encoded)
		}
	}
	return port.CollectStatusOK, nil
}

var _ port.StatusCollector = (*Collector)(nil)
