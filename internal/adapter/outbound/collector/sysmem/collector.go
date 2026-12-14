package sysmem

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	cacheBucketSysmem = "sysmem"
	defaultTTL        = 2 * time.Second
	cmdTimeout        = 150 * time.Millisecond
)

// Collector gathers local memory usage ratio on macOS and Linux with 2s caching.
type Collector struct {
	cache port.CacheStore
	ttl   time.Duration
}

// NewCollector constructs a system memory Collector.
func NewCollector(cache port.CacheStore) *Collector {
	return &Collector{
		cache: cache,
		ttl:   defaultTTL,
	}
}

// WithCacheStore returns a lightweight sysmem Collector view backed by store.
func (c *Collector) WithCacheStore(store port.CacheStore) port.Collector {
	return &Collector{
		cache: store,
		ttl:   c.ttl,
	}
}

func (c *Collector) Name() string         { return "sysmem" }
func (c *Collector) RequiredBy() []string { return []string{"memory"} }

// Collect populates state.Memory with used/total memory ratio, silently omitting on failure.
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	_, _ = c.CollectWithStatus(ctx, state)
	return nil
}

// CollectWithStatus probes host memory usage and classifies the outcome for SWR.
func (c *Collector) CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (port.CollectStatus, error) {
	if state == nil {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return port.CollectStatusCanceled, nil
	}

	if c.cache != nil {
		if raw, modTime, hit := c.cache.Read(cacheBucketSysmem, "host"); hit && time.Since(modTime) < c.ttl {
			var ratio hud.MetricRatio
			if json.Unmarshal(raw, &ratio) == nil && ratio.HasPct {
				state.Memory = &ratio
				return port.CollectStatusOK, nil
			}
		}
	}

	ratio, ok := probeMemory(ctx)
	if !ok {
		if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
			return port.CollectStatusCanceled, nil
		}
		return port.CollectStatusFailedOrTimeout, nil
	}
	state.Memory = &ratio
	if c.cache != nil && (ctx == nil || ctx.Err() == nil) {
		if encoded, err := json.Marshal(ratio); err == nil {
			_ = c.cache.WriteAtomic(cacheBucketSysmem, "host", encoded)
		}
	}
	return port.CollectStatusOK, nil
}

var _ port.StatusCollector = (*Collector)(nil)

func probeMemory(ctx context.Context) (hud.MetricRatio, bool) {
	switch runtime.GOOS {
	case "linux":
		return probeLinuxProcMeminfo()
	case "darwin":
		return probeDarwinVMStat(ctx)
	default:
		return hud.MetricRatio{}, false
	}
}

func probeLinuxProcMeminfo() (hud.MetricRatio, bool) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return hud.MetricRatio{}, false
	}
	var totalKB, availKB int64
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, pErr := strconv.ParseInt(fields[1], 10, 64)
		if pErr != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB = v
		case "MemAvailable:":
			availKB = v
		}
	}
	if totalKB <= 0 {
		return hud.MetricRatio{}, false
	}
	usedKB := totalKB - availKB
	if usedKB < 0 {
		usedKB = 0
	}
	pct := float64(usedKB) * 100.0 / float64(totalKB)
	return hud.MetricRatio{
		Used:     usedKB * 1024,
		Limit:    totalKB * 1024,
		HasLimit: true,
		UsedPct:  pct,
		HasPct:   true,
		Unit:     "bytes",
	}, true
}

func probeDarwinVMStat(ctx context.Context) (hud.MetricRatio, bool) {
	tctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	defer cancel()

	totalOut, err := exec.CommandContext(tctx, "sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		return hud.MetricRatio{}, false
	}
	totalBytes, err := strconv.ParseInt(strings.TrimSpace(string(totalOut)), 10, 64)
	if err != nil || totalBytes <= 0 {
		return hud.MetricRatio{}, false
	}

	vmOut, err := exec.CommandContext(tctx, "vm_stat").Output()
	if err != nil {
		return hud.MetricRatio{}, false
	}
	pageSize := int64(4096)
	var active, wired, compressed int64
	for _, line := range strings.Split(string(vmOut), "\n") {
		if strings.Contains(line, "page size of ") {
			parts := strings.Split(line, "page size of ")
			if len(parts) == 2 {
				if f := strings.Fields(parts[1]); len(f) > 0 {
					if ps, pErr := strconv.ParseInt(f[0], 10, 64); pErr == nil && ps > 0 {
						pageSize = ps
					}
				}
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		valStr := strings.TrimSuffix(strings.TrimSpace(v), ".")
		pages, pErr := strconv.ParseInt(valStr, 10, 64)
		if pErr != nil {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Pages active":
			active = pages
		case "Pages wired down":
			wired = pages
		case "Pages occupied by compressor":
			compressed = pages
		}
	}
	usedBytes := (active + wired + compressed) * pageSize
	if usedBytes > totalBytes {
		usedBytes = totalBytes
	}
	pct := float64(usedBytes) * 100.0 / float64(totalBytes)
	return hud.MetricRatio{
		Used:     usedBytes,
		Limit:    totalBytes,
		HasLimit: true,
		UsedPct:  pct,
		HasPct:   true,
		Unit:     "bytes",
	}, true
}
