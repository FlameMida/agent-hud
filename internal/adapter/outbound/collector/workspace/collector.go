package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	cacheBucketWorkspace   = "workspace"
	defaultTTL             = 2 * time.Second
	maxWorkspaceMCPServers = 16
)

// Collector inspects workspace rule files, hooks, and MCP configs using lightweight stat/reads.
type Collector struct {
	cache port.CacheStore
	ttl   time.Duration
}

// NewCollector constructs a workspace Collector backed by CacheStore.
func NewCollector(cache port.CacheStore) *Collector {
	return &Collector{
		cache: cache,
		ttl:   defaultTTL,
	}
}

// WithCacheStore returns a lightweight workspace Collector view backed by store.
func (c *Collector) WithCacheStore(store port.CacheStore) port.Collector {
	return &Collector{
		cache: store,
		ttl:   c.ttl,
	}
}

func (c *Collector) Name() string         { return "workspace" }
func (c *Collector) RequiredBy() []string { return []string{"environment", "mcp"} }

type cachedWorkspaceInfo struct {
	RuleFiles      int      `json:"ruleFiles"`
	HookCount      int      `json:"hookCount"`
	MCPServers     int      `json:"mcpServers"`
	MCPServerNames []string `json:"mcpServerNames,omitempty"`
}

// Collect populates workspace rule file counts, hooks, and MCP server counts (2s cached).
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	_, _ = c.CollectWithStatus(ctx, state)
	return nil
}

// CollectWithStatus executes lightweight workspace inspection and classifies status for SWR.
func (c *Collector) CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (port.CollectStatus, error) {
	if state == nil {
		return port.CollectStatusEmptyOrUnsupported, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return port.CollectStatusCanceled, nil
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
	if _, err := os.Stat(cwd); err != nil {
		return port.CollectStatusEmptyOrUnsupported, nil
	}

	var info cachedWorkspaceInfo
	hit := false
	if c.cache != nil {
		if raw, modTime, ok := c.cache.Read(cacheBucketWorkspace, cwd); ok && time.Since(modTime) < c.ttl {
			if json.Unmarshal(raw, &info) == nil {
				hit = true
			}
		}
	}

	if !hit {
		info = scanWorkspace(cwd)
		if c.cache != nil && (ctx == nil || ctx.Err() == nil) {
			if encoded, err := json.Marshal(info); err == nil {
				_ = c.cache.WriteAtomic(cacheBucketWorkspace, cwd, encoded)
			}
		}
	}

	if info.RuleFiles > 0 || info.HookCount > 0 {
		if state.Env == nil {
			state.Env = &hud.EnvInfo{}
		}
		state.Env.RuleFiles = info.RuleFiles
		state.Env.HookCount = info.HookCount
	}
	if info.MCPServers > 0 || len(info.MCPServerNames) > 0 {
		if state.MCP == nil {
			state.MCP = &hud.MCPInfo{}
		}
		names := sanitizeWorkspaceMCPNames(info.MCPServerNames)
		state.MCP.ServerCount = info.MCPServers
		if len(names) > 0 {
			state.MCP.ConfiguredServers = names
			if state.MCP.ServerCount == 0 {
				state.MCP.ServerCount = len(names)
			}
		}
	}
	return port.CollectStatusOK, nil
}

var _ port.StatusCollector = (*Collector)(nil)

func sanitizeWorkspaceMCPNames(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, k := range raw {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" || strings.EqualFold(trimmed, "agent-hud") {
			continue
		}
		safe := layout.RedactMCPServerName(trimmed)
		if safe == "" || strings.EqualFold(safe, "agent-hud") {
			continue
		}
		if _, dup := seen[safe]; dup {
			continue
		}
		seen[safe] = struct{}{}
		out = append(out, safe)
		if len(out) >= maxWorkspaceMCPServers {
			break
		}
	}
	return out
}

func scanWorkspace(cwd string) cachedWorkspaceInfo {
	var info cachedWorkspaceInfo
	ruleCandidates := []string{
		"CLAUDE.md",
		"GEMINI.md",
		"AGENTS.md",
		filepath.Join(".claude", "CLAUDE.md"),
	}
	for _, rel := range ruleCandidates {
		if fi, err := os.Stat(filepath.Join(cwd, rel)); err == nil && !fi.IsDir() {
			info.RuleFiles++
		}
	}

	// Inspect .mcp.json if present for sorted, redacted MCP server names (excluding self agent-hud).
	if raw, err := paths.ReadBoundedRegularFile(filepath.Join(cwd, ".mcp.json"), paths.BoundedReadOptions{
		MaxBytes: paths.MaxConfigFileBytes,
	}); err == nil {
		var doc struct {
			MCPServers map[string]any `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &doc) == nil && len(doc.MCPServers) > 0 {
			keys := make([]string, 0, len(doc.MCPServers))
			for k := range doc.MCPServers {
				trimmed := strings.TrimSpace(k)
				if trimmed == "" || strings.EqualFold(trimmed, "agent-hud") {
					continue
				}
				keys = append(keys, trimmed)
			}
			sort.Strings(keys)
			info.MCPServers = len(keys)
			info.MCPServerNames = sanitizeWorkspaceMCPNames(keys)
		}
	}

	// Inspect .claude/settings.json for project hooks.
	if raw, err := paths.ReadBoundedRegularFile(filepath.Join(cwd, ".claude", "settings.json"), paths.BoundedReadOptions{
		MaxBytes: paths.MaxConfigFileBytes,
	}); err == nil {
		var doc struct {
			Hooks map[string]any `json:"hooks"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			info.HookCount += len(doc.Hooks)
		}
	}
	return info
}
