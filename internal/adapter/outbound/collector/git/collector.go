package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	defaultCmdTimeout = 200 * time.Millisecond
	defaultCacheTTL   = 2 * time.Second
	cacheBucketGit    = "git"
)

// Option configures a Git Collector.
type Option func(*Collector)

// WithGitBinary overrides the git executable path.
func WithGitBinary(path string) Option {
	return func(c *Collector) {
		if path != "" {
			c.gitBin = path
		}
	}
}

// WithTTL overrides the cache TTL (defaults to 2s).
func WithTTL(d time.Duration) Option {
	return func(c *Collector) {
		if d > 0 {
			c.ttl = d
		}
	}
}

// WithExecHook registers an observer invoked before each git command execution.
func WithExecHook(fn func(args []string)) Option {
	return func(c *Collector) { c.onExec = fn }
}

type gitFlight struct {
	done   chan struct{}
	info   *hud.GitInfo
	status port.CollectStatus
	err    error
}

type gitFlightGroup struct {
	mu      sync.Mutex
	flights map[string]*gitFlight
}

// Collector gathers read-only Git status and diff stats with hard timeouts, cache invalidation,
// and per-repository in-flight singleflight deduplication for concurrent multi-window renders.
type Collector struct {
	cache   port.CacheStore
	timeout time.Duration
	ttl     time.Duration
	gitBin  string
	onExec  func(args []string)
	group   *gitFlightGroup
}

// NewCollector constructs a read-only Git Collector.
func NewCollector(cache port.CacheStore, cmdTimeout time.Duration, opts ...Option) *Collector {
	if cmdTimeout <= 0 {
		cmdTimeout = defaultCmdTimeout
	}
	c := &Collector{
		cache:   cache,
		timeout: cmdTimeout,
		ttl:     defaultCacheTTL,
		gitBin:  "git",
		group:   &gitFlightGroup{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// WithCacheStore returns a lightweight Git Collector view backed by store while sharing singleflight dedup.
func (c *Collector) WithCacheStore(store port.CacheStore) port.Collector {
	return &Collector{
		cache:   store,
		timeout: c.timeout,
		ttl:     c.ttl,
		gitBin:  c.gitBin,
		onExec:  c.onExec,
		group:   c.group,
	}
}

// Name returns the collector name.
func (c *Collector) Name() string { return "git" }

// RequiredBy returns the segment IDs that depend on this collector.
func (c *Collector) RequiredBy() []string { return []string{"git"} }

type cachedGitEntry struct {
	Fingerprint string      `json:"fingerprint"`
	Info        hud.GitInfo `json:"info"`
}

// Collect populates state.Git safely without holding index locks or exceeding cmdTimeout.
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	_, _ = c.CollectWithStatus(ctx, state)
	return nil
}

// CollectWithStatus executes a read-only Git status/diff probe and classifies the outcome
// for SWR circuit breaking (non-git directories return CollectStatusEmptyOrUnsupported).
func (c *Collector) CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (port.CollectStatus, error) {
	if state == nil {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	if strings.TrimSpace(state.Workspace.CWD) == "" {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	cwd := state.Workspace.CWD
	if !filepath.IsAbs(cwd) {
		if abs, err := filepath.Abs(cwd); err == nil {
			cwd = abs
		}
	} else {
		cwd = filepath.Clean(cwd)
	}
	if ctx != nil && ctx.Err() != nil {
		return port.CollectStatusCanceled, nil
	}

	gitDir, isWorktree, ok := findGitDir(cwd)
	if !ok {
		return port.CollectStatusEmptyOrUnsupported, nil
	}

	fp := repoFingerprint(gitDir)

	// 1. Check 2s TTL + (.git/HEAD + .git/index) fingerprint cache.
	if c.cache != nil {
		if raw, modTime, hit := c.cache.Read(cacheBucketGit, cwd); hit && time.Since(modTime) < c.ttl {
			var entry cachedGitEntry
			if err := json.Unmarshal(raw, &entry); err == nil && entry.Fingerprint == fp {
				info := entry.Info
				state.Git = &info
				return port.CollectStatusOK, nil
			}
		}
	}

	// 2. Deduplicate concurrent probes for the same repository (singleflight).
	flightKey := filepath.Clean(gitDir) + "|" + fp
	c.group.mu.Lock()
	if c.group.flights == nil {
		c.group.flights = make(map[string]*gitFlight)
	}
	if existing, ok := c.group.flights[flightKey]; ok {
		c.group.mu.Unlock()
		select {
		case <-existing.done:
			if existing.info != nil {
				cp := *existing.info
				state.Git = &cp
			}
			return existing.status, existing.err
		case <-ctx.Done():
			return port.CollectStatusCanceled, nil
		}
	}
	flight := &gitFlight{done: make(chan struct{}), status: port.CollectStatusOK}
	c.group.flights[flightKey] = flight
	c.group.mu.Unlock()

	// Run git probe under its own bounded timeout so one caller canceling early
	// does not poison peer waiters sharing this singleflight probe.
	var probeResult *hud.GitInfo
	probeStatus := port.CollectStatusOK
	var probeErr error
	defer func() {
		flight.info = probeResult
		flight.status = probeStatus
		flight.err = probeErr
		close(flight.done)
		c.group.mu.Lock()
		delete(c.group.flights, flightKey)
		c.group.mu.Unlock()
	}()

	deadlineCtx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	statusArgs := []string{
		"-c", "core.fsmonitor=false",
		"-c", "protocol.allow=never",
		"-c", "filter.lfs.smudge=",
		"-c", "filter.lfs.process=",
		"--no-optional-locks",
		"status", "--porcelain=v2", "--branch", "--show-stash",
	}
	diffArgs := []string{
		"-c", "core.fsmonitor=false",
		"-c", "protocol.allow=never",
		"--no-optional-locks",
		"diff-index", "--numstat", "HEAD",
	}

	// Run read-only status and diff-index concurrently so cold git latency is max(status, diff)
	// instead of status + diff. If status fails or sees a clean tracked tree, diffCtx is canceled
	// immediately without waiting for diff-index to finish.
	diffCtx, cancelDiff := context.WithCancel(deadlineCtx)
	defer cancelDiff()

	type diffResult struct {
		out []byte
		err error
	}
	diffCh := make(chan diffResult, 1)
	go func() {
		out, dErr := c.runGit(diffCtx, cwd, diffArgs)
		diffCh <- diffResult{out: out, err: dErr}
	}()

	statusOut, err := c.runGit(deadlineCtx, cwd, statusArgs)
	if err != nil {
		cancelDiff()
		// Timeout or failure: gracefully degrade by reading .git/HEAD directly while signaling FailedOrTimeout.
		if branch := readHeadBranch(gitDir); branch != "" {
			probeResult = &hud.GitInfo{
				Branch:     branch,
				IsWorktree: isWorktree,
			}
			cp := *probeResult
			state.Git = &cp
		}
		if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
			probeStatus = port.CollectStatusCanceled
			return probeStatus, nil
		}
		probeStatus = port.CollectStatusFailedOrTimeout
		probeErr = err
		return probeStatus, probeErr
	}

	info := parsePorcelainV2(string(statusOut))
	info.IsWorktree = isWorktree
	if info.Branch == "" {
		info.Branch = readHeadBranch(gitDir)
	}

	// 3. Collect line stats only when tracked files are staged/modified/deleted;
	// on clean trees (or untracked-only), cancel diff-index immediately and return.
	if info.Staged == 0 && info.Modified == 0 && info.Deleted == 0 {
		cancelDiff()
	} else {
		select {
		case res := <-diffCh:
			if res.err == nil {
				added, deleted := parseNumstat(string(res.out))
				info.AddedLines = added
				info.DelLines = deleted
			} else {
				probeStatus = port.CollectStatusDegraded
			}
		case <-deadlineCtx.Done():
			cancelDiff()
			probeStatus = port.CollectStatusDegraded
		}
	}

	probeResult = &info
	cp := info
	state.Git = &cp

	// 4. Persist to atomic file cache only if caller context has not been abandoned/canceled.
	if c.cache != nil && (ctx == nil || ctx.Err() == nil) {
		if encoded, mErr := json.Marshal(cachedGitEntry{
			Fingerprint: fp,
			Info:        info,
		}); mErr == nil {
			_ = c.cache.WriteAtomic(cacheBucketGit, cwd, encoded)
		}
	}
	return probeStatus, nil
}

var _ port.StatusCollector = (*Collector)(nil)

func (c *Collector) runGit(ctx context.Context, dir string, args []string) ([]byte, error) {
	if c.onExec != nil {
		c.onExec(args)
	}
	cmd := exec.CommandContext(ctx, c.gitBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	configureProcessGroup(cmd)
	return cmd.Output()
}

func findGitDir(start string) (gitDir string, isWorktree bool, ok bool) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", false, false
	}
	for {
		cand := filepath.Join(dir, ".git")
		fi, sErr := os.Stat(cand)
		if sErr == nil {
			if fi.IsDir() {
				return cand, false, true
			}
			// Worktree or submodule: .git is a text file containing "gitdir: <path>".
			raw, rErr := os.ReadFile(cand)
			if rErr == nil {
				line := strings.TrimSpace(string(raw))
				if strings.HasPrefix(line, "gitdir:") {
					target := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
					if !filepath.IsAbs(target) {
						target = filepath.Join(dir, target)
					}
					return filepath.Clean(target), true, true
				}
			}
			return "", false, false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false, false
		}
		dir = parent
	}
}

func repoFingerprint(gitDir string) string {
	headBytes, _ := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	var idxMtime, idxSize int64
	if fi, err := os.Stat(filepath.Join(gitDir, "index")); err == nil {
		idxMtime = fi.ModTime().UnixNano()
		idxSize = fi.Size()
	}
	return fmt.Sprintf("%s|%d|%d", strings.TrimSpace(string(headBytes)), idxMtime, idxSize)
}

func readHeadBranch(gitDir string) string {
	raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(raw))
	const refPrefix = "ref: refs/heads/"
	if strings.HasPrefix(s, refPrefix) {
		return strings.TrimPrefix(s, refPrefix)
	}
	if strings.HasPrefix(s, "ref: ") {
		return filepath.Base(strings.TrimPrefix(s, "ref: "))
	}
	if len(s) >= 7 {
		return s[:7]
	}
	return s
}

func parsePorcelainV2(out string) hud.GitInfo {
	var info hud.GitInfo
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			head := strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
			if head != "(detached)" {
				info.Branch = head
			}
		case strings.HasPrefix(line, "# branch.oid "):
			if info.Branch == "" {
				oid := strings.TrimSpace(strings.TrimPrefix(line, "# branch.oid "))
				if oid != "(initial)" && len(oid) >= 7 {
					info.Branch = oid[:7]
				}
			}
		case strings.HasPrefix(line, "# branch.ab "):
			fields := strings.Fields(strings.TrimPrefix(line, "# branch.ab "))
			for _, f := range fields {
				if strings.HasPrefix(f, "+") {
					info.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f, "+"))
				} else if strings.HasPrefix(f, "-") {
					info.Behind, _ = strconv.Atoi(strings.TrimPrefix(f, "-"))
				}
			}
		case strings.HasPrefix(line, "# stash "):
			info.Stashed, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "# stash ")))
		case strings.HasPrefix(line, "1 ") || strings.HasPrefix(line, "2 "):
			fields := strings.Fields(line)
			if len(fields) >= 2 && len(fields[1]) == 2 {
				x, y := fields[1][0], fields[1][1]
				if x != '.' {
					info.Staged++
					info.Dirty = true
				}
				if y == 'D' {
					info.Deleted++
					info.Dirty = true
				} else if y != '.' {
					info.Modified++
					info.Dirty = true
				}
			}
		case strings.HasPrefix(line, "u "):
			info.Modified++
			info.Dirty = true
		case strings.HasPrefix(line, "? "):
			info.Untracked++
			info.Dirty = true
		}
	}
	return info
}

func parseNumstat(out string) (added, deleted int) {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		if a, err := strconv.Atoi(strings.TrimSpace(fields[0])); err == nil {
			added += a
		}
		if d, err := strconv.Atoi(strings.TrimSpace(fields[1])); err == nil {
			deleted += d
		}
	}
	return added, deleted
}
