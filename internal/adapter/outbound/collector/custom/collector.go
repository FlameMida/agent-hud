package custom

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	cacheBucketCustom = "custom"
	defaultTimeoutMs  = 500
	maxTimeoutMs      = 5000
	defaultCacheTTLMs = 5000
)

// Collector executes ONLY globally configured customSegments commands under strict timeouts and TTL cache.
type Collector struct {
	cache port.CacheStore
	specs map[string]config.CustomSegmentSpec
}

// NewCollector constructs a custom segment Collector for user-global CustomSegmentSpecs.
func NewCollector(cache port.CacheStore, specs map[string]config.CustomSegmentSpec) *Collector {
	copied := make(map[string]config.CustomSegmentSpec, len(specs))
	for k, v := range specs {
		copied[k] = v
	}
	return &Collector{
		cache: cache,
		specs: copied,
	}
}

// Runner dynamically runs active global custom segments per render pass.
type Runner struct {
	cache port.CacheStore
}

// NewRunner constructs a dynamic custom segment runner implementing port.CustomSegmentRunner.
func NewRunner(cache port.CacheStore) *Runner {
	return &Runner{cache: cache}
}

func resolveCustomAbsCWD(cwd string) (string, bool) {
	if strings.TrimSpace(cwd) == "" {
		return "", false
	}
	if !filepath.IsAbs(cwd) {
		if abs, err := filepath.Abs(cwd); err == nil {
			return abs, true
		}
		return filepath.Clean(cwd), true
	}
	return filepath.Clean(cwd), true
}

// Run executes only globally configured customSegments present in activeSet.
func (r *Runner) Run(ctx context.Context, cwd string, specs map[string]config.CustomSegmentSpec, activeSet map[string]struct{}) map[string]string {
	absCWD, ok := resolveCustomAbsCWD(cwd)
	if !ok || len(specs) == 0 || len(activeSet) == 0 {
		return nil
	}
	activeSpecs := make(map[string]config.CustomSegmentSpec)
	for id, spec := range specs {
		if _, ok := activeSet["custom:"+id]; ok {
			activeSpecs[id] = spec
		}
	}
	if len(activeSpecs) == 0 {
		return nil
	}
	state := hud.CanonicalState{
		Workspace: hud.WorkspaceInfo{CWD: absCWD},
	}
	col := NewCollector(r.cache, activeSpecs)
	_ = col.Collect(ctx, &state)
	if len(state.Custom) == 0 {
		return nil
	}
	return state.Custom
}

// RunCacheOnly reads fresh cached outputs for active global custom segments from store without
// executing ANY shell command, returning cached results plus the list of cache-missed segment IDs.
func (r *Runner) RunCacheOnly(
	cwd string,
	specs map[string]config.CustomSegmentSpec,
	activeSet map[string]struct{},
	store port.CacheStore,
) (results map[string]string, missed []string) {
	absCWD, ok := resolveCustomAbsCWD(cwd)
	if !ok || len(specs) == 0 || len(activeSet) == 0 {
		return nil, nil
	}
	readStore := store
	if readStore == nil {
		readStore = r.cache
	}
	keys := make([]string, 0, len(specs))
	for id := range specs {
		if _, ok := activeSet["custom:"+id]; ok {
			keys = append(keys, id)
		}
	}
	sort.Strings(keys)
	for _, id := range keys {
		spec := specs[id]
		if strings.TrimSpace(spec.Command) == "" {
			continue
		}
		ttlMs := spec.CacheTTLMs
		if ttlMs <= 0 {
			ttlMs = defaultCacheTTLMs
		}
		cacheKey := id + "|" + absCWD + "|" + spec.Command
		if readStore != nil {
			if raw, modTime, hit := readStore.Read(cacheBucketCustom, cacheKey); hit &&
				time.Since(modTime) < time.Duration(ttlMs)*time.Millisecond {
				if val := layout.RedactText(firstLine(string(raw))); val != "" {
					if results == nil {
						results = make(map[string]string)
					}
					results[id] = val
				}
				continue
			}
		}
		missed = append(missed, id)
	}
	return results, missed
}

func (c *Collector) Name() string { return "custom" }

func (c *Collector) RequiredBy() []string {
	if len(c.specs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(c.specs))
	for k := range c.specs {
		keys = append(keys, "custom:"+k)
	}
	sort.Strings(keys)
	return keys
}

// Collect runs configured global custom segment commands with per-command timeout and cache TTL.
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	if state == nil || len(c.specs) == 0 {
		return nil
	}
	absCWD, ok := resolveCustomAbsCWD(state.Workspace.CWD)
	if !ok {
		return nil
	}
	if state.Custom == nil {
		state.Custom = make(map[string]string, len(c.specs))
	}

	keys := make([]string, 0, len(c.specs))
	for k := range c.specs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, id := range keys {
		spec := c.specs[id]
		if strings.TrimSpace(spec.Command) == "" {
			continue
		}
		ttlMs := spec.CacheTTLMs
		if ttlMs <= 0 {
			ttlMs = defaultCacheTTLMs
		}
		cacheKey := id + "|" + absCWD + "|" + spec.Command
		if c.cache != nil {
			if raw, modTime, hit := c.cache.Read(cacheBucketCustom, cacheKey); hit &&
				time.Since(modTime) < time.Duration(ttlMs)*time.Millisecond {
				if val := layout.RedactText(firstLine(string(raw))); val != "" {
					state.Custom[id] = val
				}
				continue
			}
		}

		timeoutMs := spec.TimeoutMs
		if timeoutMs <= 0 {
			timeoutMs = defaultTimeoutMs
		}
		if timeoutMs > maxTimeoutMs {
			timeoutMs = maxTimeoutMs
		}
		tctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
		out, err := runShellCommand(tctx, absCWD, spec.Command)
		cancel()
		if err != nil {
			continue
		}
		val := layout.RedactText(firstLine(string(out)))
		if val == "" {
			continue
		}
		state.Custom[id] = val
		if c.cache != nil {
			_ = c.cache.WriteAtomic(cacheBucketCustom, cacheKey, []byte(val))
		}
	}
	return nil
}

func runShellCommand(ctx context.Context, cwd, command string) ([]byte, error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	if cwd != "" {
		cmd.Dir = cwd
	}
	configureProcessGroup(cmd)
	return cmd.Output()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}
