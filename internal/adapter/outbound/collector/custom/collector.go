package custom

import (
	"context"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/port"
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
		cacheKey := id + "|" + state.Workspace.CWD + "|" + spec.Command
		if c.cache != nil {
			if raw, modTime, hit := c.cache.Read(cacheBucketCustom, cacheKey); hit &&
				time.Since(modTime) < time.Duration(ttlMs)*time.Millisecond {
				if val := firstLine(string(raw)); val != "" {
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
		out, err := runShellCommand(tctx, state.Workspace.CWD, spec.Command)
		cancel()
		if err != nil {
			continue
		}
		val := firstLine(string(out))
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
	cmd.WaitDelay = 50 * time.Millisecond
	return cmd.Output()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}
