package hud

// AgentStatus represents normalized agent execution status.
type AgentStatus struct {
	State          string `json:"state,omitempty"` // "ready", "working", "confirm", ""
	PendingCount   int    `json:"pendingCount,omitempty"`
	CycleMode      string `json:"cycleMode,omitempty"`
	VimMode        string `json:"vimMode,omitempty"`
	OutputStyle    string `json:"outputStyle,omitempty"`
	ActiveThinking bool   `json:"activeThinking,omitempty"`
}

// ModelInfo holds normalized model metadata.
type ModelInfo struct {
	ID                     string `json:"id,omitempty"`
	DisplayName            string `json:"displayName,omitempty"`
	Provider               string `json:"provider,omitempty"`
	Effort                 string `json:"effort,omitempty"`
	Thinking               string `json:"thinking,omitempty"`
	FastMode               bool   `json:"fastMode,omitempty"`
	RouteTag               string `json:"routeTag,omitempty"`
	ExplicitEffortDisabled bool   `json:"-"` // internal marker preventing lower-tier/transcript effort fallback
	EffortSource           string `json:"-"` // internal provenance: "stdin" | "transcript" | "fallback" | ""
}

// MetricRatio represents a ratio or capacity metric (context, quota, cache, memory).
type MetricRatio struct {
	Used                  int64   `json:"used,omitempty"`
	Limit                 int64   `json:"limit,omitempty"`
	HasLimit              bool    `json:"hasLimit,omitempty"`
	UsedPct               float64 `json:"usedPct,omitempty"` // 0..100
	HasPct                bool    `json:"hasPct,omitempty"`
	UsedUnknown           bool    `json:"usedUnknown,omitempty"` // true when host omitted/nulled used tokens (e.g. post-compaction or Agy pct-only stdin)
	Estimated             bool    `json:"estimated,omitempty"`   // orthogonal to BudgetMode; renders "~" whenever numerator is estimated
	LeftText              string  `json:"leftText,omitempty"`
	Unit                  string  `json:"unit,omitempty"`
	LimitSource           string  `json:"limitSource,omitempty"` // "override" | "host" | "host_usable" | "provisional" | "model_tag" | "catalog" | "builtin" | ""
	PctSource             string  `json:"pctSource,omitempty"`   // "host" | "derived" | ""
	HostUsedPct           float64 `json:"-"`
	HasHostUsedPct        bool    `json:"-"`
	HasHostUsed           bool    `json:"-"`
	UsedSource            string  `json:"-"` // internal provenance: "host" | "transcript" | "legacy_unverified" | ""
	TranscriptModelFamily string  `json:"-"` // internal normalized Agy transcript model family
}

// WorkspaceInfo holds normalized workspace/session file paths.
type WorkspaceInfo struct {
	CWD            string `json:"cwd,omitempty"`
	ProjectName    string `json:"projectName,omitempty"`
	ProjectDir     string `json:"projectDir,omitempty"`
	ExtraDirCount  int    `json:"extraDirCount,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	ConversationID string `json:"conversationId,omitempty"` // Agy conversation_id (preserved alongside SessionID)
	HomeDir        string `json:"-"`
}

// QuotaBucket represents a single rate-limit or quota window.
type QuotaBucket struct {
	ID            string      `json:"id,omitempty"`
	Label         string      `json:"label,omitempty"`
	Ratio         MetricRatio `json:"ratio"`
	ResetInSec    int64       `json:"resetInSec,omitempty"`
	ResetAtUnix   int64       `json:"resetAtUnix,omitempty"`
	ResetText     string      `json:"resetText,omitempty"`
	Authoritative bool        `json:"-"`
	ResetSource   string      `json:"resetSource,omitempty"` // "absolute" | "relative" | ""
}

// GitInfo holds read-only repository status and diff stats.
type GitInfo struct {
	Branch     string `json:"branch,omitempty"`
	Tag        string `json:"tag,omitempty"`
	Staged     int    `json:"staged,omitempty"`
	Modified   int    `json:"modified,omitempty"`
	Deleted    int    `json:"deleted,omitempty"`
	Untracked  int    `json:"untracked,omitempty"`
	Ahead      int    `json:"ahead,omitempty"`
	Behind     int    `json:"behind,omitempty"`
	Stashed    int    `json:"stashed,omitempty"`
	AddedLines int    `json:"addedLines,omitempty"`
	DelLines   int    `json:"delLines,omitempty"`
	IsWorktree bool   `json:"isWorktree,omitempty"`
	PRNumber   int    `json:"prNumber,omitempty"`
	Dirty      bool   `json:"dirty,omitempty"`
}

// TokenStats holds cumulative and turn token metrics (Layer 1 unified coherent API dimensions).
type TokenStats struct {
	Total            int64        `json:"total,omitempty"`
	UncachedInput    int64        `json:"uncachedInput,omitempty"`
	HasUncachedInput bool         `json:"hasUncachedInput,omitempty"` // distinguishes genuine 0 uncached (cache-only) from legacy snapshots
	Input            int64        `json:"input,omitempty"`
	Output           int64        `json:"output,omitempty"`
	CacheRead        int64        `json:"cacheRead,omitempty"`
	CacheWrite       int64        `json:"cacheWrite,omitempty"`
	Reasoning        int64        `json:"reasoning,omitempty"` // subset of Output, never added into Total
	TurnDelta        int64        `json:"turnDelta,omitempty"`
	SpeedTokSec      float64      `json:"speedTokSec,omitempty"`
	CacheHot         bool         `json:"cacheHot,omitempty"`
	CacheRatio       *MetricRatio `json:"cacheRatio,omitempty"`
}

// PiPaidPrefixResolution carries the exact branch-prefix match for a partially covered
// Pi v0->v2 model returned on demand in response to SessionMigrationPrefixTargets.
type PiPaidPrefixResolution struct {
	TargetLegacyV0Hash string
	Matched            bool
	PaidV2             ModelTokenUsage
}

// PiMigrationEntry stores compact per-model Pi v0->v2 historical accounting evidence.
type PiMigrationEntry struct {
	V2Base              ModelTokenUsage
	LegacyV0            ModelTokenUsage
	HasExplicitLegacyV0 bool
	PaidPrefix          *PiPaidPrefixResolution
}

// PiMigrationEvidence holds compact key-hash-indexed Pi v0->v2 historical evidence decoded from
// the wire pi_migration object.
type PiMigrationEvidence struct {
	BaseLeafSameAsCurrent bool
	Incomplete            bool
	BudgetExceeded        bool
	EntriesByKeyHash      map[string]PiMigrationEntry
}

// ClonePiMigrationEvidence returns a deep copy of PiMigrationEvidence, or nil if in is nil.
func ClonePiMigrationEvidence(in *PiMigrationEvidence) *PiMigrationEvidence {
	if in == nil {
		return nil
	}
	cp := *in
	if in.EntriesByKeyHash != nil {
		cp.EntriesByKeyHash = make(map[string]PiMigrationEntry, len(in.EntriesByKeyHash))
		for k, v := range in.EntriesByKeyHash {
			ev := v
			if v.PaidPrefix != nil {
				pp := *v.PaidPrefix
				ev.PaidPrefix = &pp
			}
			cp.EntriesByKeyHash[k] = ev
		}
	}
	return &cp
}

// CostInfo holds session and aggregated ledger spend.
type CostInfo struct {
	SessionUSD float64 `json:"sessionUsd,omitempty"`
	HasSession bool    `json:"hasSession,omitempty"`
	Estimated  bool    `json:"estimated,omitempty"`
	TodayUSD   float64 `json:"todayUsd,omitempty"`
	HasToday   bool    `json:"hasToday,omitempty"`
	WeekUSD    float64 `json:"weekUsd,omitempty"`
	HasWeek    bool    `json:"hasWeek,omitempty"`
	Source     string  `json:"source,omitempty"`
	TrustTier  int     `json:"-"`
}

// ToolChip represents an active or recently completed tool, MCP, or subagent execution chip.
type ToolChip struct {
	ID                string `json:"id,omitempty"`
	Name              string `json:"name"`
	Target            string `json:"target,omitempty"`
	Running           bool   `json:"running,omitempty"`
	DurationMs        int64  `json:"durationMs,omitempty"`
	StartedAtUnixMs   int64  `json:"startedAtUnixMs,omitempty"`
	CompletedAtUnixMs int64  `json:"completedAtUnixMs,omitempty"`
	Count             int    `json:"count,omitempty"`
	HasError          bool   `json:"hasError,omitempty"`
	IsMCP             bool   `json:"isMcp,omitempty"`
	Category          string `json:"category,omitempty"` // "tool" | "mcp" | "agent"
}

// ActivitySummary holds mutually-exclusive cumulative session activity counts.
type ActivitySummary struct {
	ToolsCompleted     int      `json:"toolsCompleted,omitempty"`
	MCPCompleted       int      `json:"mcpCompleted,omitempty"`
	MCPErrors          int      `json:"mcpErrors,omitempty"`
	AgentsCompleted    int      `json:"agentsCompleted,omitempty"`
	TranscriptLastTsMs int64    `json:"-"` // internal watermark for Hook event deduplication
	TranscriptSeenIDs  []string `json:"-"` // internal bounded 256 completed IDs for Hook deduplication
}

// AgentItem represents a single subagent execution entry for unclipped inspect details.
type AgentItem struct {
	Role    string `json:"role"`
	Running bool   `json:"running"`
}

// AgentCounts summarizes subagent activity.
type AgentCounts struct {
	Running int         `json:"running,omitempty"`
	Total   int         `json:"total,omitempty"`
	Roles   []string    `json:"roles,omitempty"`
	Items   []AgentItem `json:"items,omitempty"`
}

// TaskItem represents a single task/todo item for unclipped inspect details.
type TaskItem struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// TaskCounts summarizes task/todo/artifact progress.
type TaskCounts struct {
	Done          int        `json:"done,omitempty"`
	Total         int        `json:"total,omitempty"`
	Background    int        `json:"background,omitempty"`
	ArtifactCount int        `json:"artifactCount,omitempty"`
	Items         []TaskItem `json:"items,omitempty"`
}

// MCPInfo summarizes MCP servers and errors.
type MCPInfo struct {
	ServerCount       int      `json:"serverCount,omitempty"`
	ErrorCount        int      `json:"errorCount,omitempty"`
	UsedServers       []string `json:"usedServers,omitempty"`
	ConfiguredServers []string `json:"configuredServers,omitempty"`
}

// CloneMCPInfo returns a deep copy of m, or nil if m is nil.
func CloneMCPInfo(m *MCPInfo) *MCPInfo {
	if m == nil {
		return nil
	}
	cp := *m
	if m.UsedServers != nil {
		cp.UsedServers = append([]string(nil), m.UsedServers...)
	}
	if m.ConfiguredServers != nil {
		cp.ConfiguredServers = append([]string(nil), m.ConfiguredServers...)
	}
	return &cp
}

// EnvInfo summarizes workspace sandbox, rules, and hooks.
type EnvInfo struct {
	SandboxKnown bool `json:"sandboxKnown,omitempty"`
	SandboxOn    bool `json:"sandboxOn,omitempty"`
	RuleFiles    int  `json:"ruleFiles,omitempty"`
	HookCount    int  `json:"hookCount,omitempty"`
}

// SessionMeta summarizes session title, version, plan, and compactions.
type SessionMeta struct {
	Title            string `json:"title,omitempty"`
	HostVersion      string `json:"hostVersion,omitempty"`
	PlanTier         string `json:"planTier,omitempty"`
	Compactions      int    `json:"compactions,omitempty"`
	AccountEmailHash string `json:"-"` // internal-only SHA-256 hex digest for account quota scoping; never serialized
}

// CanonicalState is the host-agnostic session snapshot aggregate.
type CanonicalState struct {
	HostID                     string                     `json:"hostId,omitempty"`
	WidthBudget                int                        `json:"widthBudget,omitempty"`
	BillingMode                string                     `json:"billingMode,omitempty"` // "" | "subscription" | "api"
	NowUnixMs                  int64                      `json:"-"`                     // render-time clock anchor (ms), never persisted
	QuotaObservedAtUnix        int64                      `json:"quotaObservedAtUnix,omitempty"`
	GatewayHost                string                     `json:"-"` // internal normalized gateway hostname for pricing/channel lookup
	TranscriptComplete         bool                       `json:"-"` // internal proof that scan covered all complete lines on disk
	SourceGen                  uint64                     `json:"-"` // internal transcript/session source generation for CostResolver
	CostEnabled                bool                       `json:"-"` // internal read-only cost.enabled hint for collectors
	PersistedSourceGen         uint64                     `json:"-"` // internal persisted SourceGen hint for evicted-cursor continuity
	SourceGenUnanchored        bool                       `json:"-"` // internal return marker when transcript rebuilt while cost.enabled=false
	ModelUsageIncomplete       bool                       `json:"modelUsageIncomplete,omitempty"`
	BranchProof                *PiBranchProof             `json:"-"` // internal Pi session-tree ancestry proof for CostResolver
	Surface                    string                     `json:"-"` // internal host surface slot (e.g. "footer" | "below" | "above")
	HeightBudget               int                        `json:"-"` // internal terminal height in rows (0 = unknown)
	NoColor                    bool                       `json:"-"` // internal NO_COLOR / TERM=dumb indicator
	HasExtensionStatus         bool                       `json:"-"` // internal visible third-party extension status row indicator
	Status                     AgentStatus                `json:"status"`
	Model                      ModelInfo                  `json:"model"`
	Context                    MetricRatio                `json:"context"`
	ContextDiagnostics         *ContextDiagnostics        `json:"contextDiagnostics,omitempty"`
	HostContextHints           *HostContextHints          `json:"-"`
	AgyDB                      *AgyDBTelemetry            `json:"-"`
	TranscriptContextUsed      int64                      `json:"-"`
	TranscriptContextModel     string                     `json:"-"`
	TranscriptContextEstimated bool                       `json:"-"`
	RolloutContextUsed         int64                      `json:"-"`
	RolloutContextLimit        int64                      `json:"-"`
	RolloutContextEstimated    bool                       `json:"-"`
	RolloutContextModel        string                     `json:"-"`
	RolloutContextCompactions  int                        `json:"-"`
	RolloutContextOffset       int64                      `json:"-"`
	RolloutPrefixFullSHA256    string                     `json:"-"`
	HasRolloutContext          bool                       `json:"-"`
	PiUsageAccountingVersion   int                        `json:"-"`
	PiMigration                *PiMigrationEvidence       `json:"-"`
	Workspace                  WorkspaceInfo              `json:"workspace"`
	Quotas                     []QuotaBucket              `json:"quotas,omitempty"`
	Git                        *GitInfo                   `json:"git,omitempty"`
	Tokens                     *TokenStats                `json:"tokens,omitempty"`
	Speed                      *SpeedInfo                 `json:"speed,omitempty"`
	ModelUsage                 map[string]ModelTokenUsage `json:"modelUsage,omitempty"`
	Cost                       *CostInfo                  `json:"cost,omitempty"`
	DurationSec                int64                      `json:"durationSec,omitempty"`
	Tools                      []ToolChip                 `json:"tools,omitempty"`
	Activity                   *ActivitySummary           `json:"activity,omitempty"`
	Agents                     *AgentCounts               `json:"agents,omitempty"`
	Tasks                      *TaskCounts                `json:"tasks,omitempty"`
	MCP                        *MCPInfo                   `json:"mcp,omitempty"`
	Env                        *EnvInfo                   `json:"env,omitempty"`
	Memory                     *MetricRatio               `json:"memory,omitempty"`
	Session                    *SessionMeta               `json:"session,omitempty"`
	Custom                     map[string]string          `json:"custom,omitempty"`
}
