package hud

// AgentStatus represents normalized agent execution status.
type AgentStatus struct {
	State          string // "ready", "working", "confirm", ""
	PendingCount   int
	CycleMode      string
	VimMode        string
	OutputStyle    string
	ActiveThinking bool
}

// ModelInfo holds normalized model metadata.
type ModelInfo struct {
	ID          string
	DisplayName string
	Provider    string
	Effort      string
	Thinking    string
	FastMode    bool
	RouteTag    string
}

// MetricRatio represents a ratio or capacity metric (context, quota, cache, memory).
type MetricRatio struct {
	Used     int64
	Limit    int64
	HasLimit bool
	UsedPct  float64 // 0..100
	HasPct   bool
	LeftText string
	Unit     string
}

// WorkspaceInfo holds normalized workspace/session file paths.
type WorkspaceInfo struct {
	CWD            string
	ProjectName    string
	ProjectDir     string
	ExtraDirCount  int
	TranscriptPath string
	SessionID      string
}

// QuotaBucket represents a single rate-limit or quota window.
type QuotaBucket struct {
	ID         string
	Label      string
	Ratio      MetricRatio
	ResetInSec int64
	ResetText  string
}

// GitInfo holds read-only repository status and diff stats.
type GitInfo struct {
	Branch     string
	Tag        string
	Staged     int
	Modified   int
	Deleted    int
	Untracked  int
	Ahead      int
	Behind     int
	Stashed    int
	AddedLines int
	DelLines   int
	IsWorktree bool
	PRNumber   int
	Dirty      bool
}

// TokenStats holds cumulative and turn token metrics.
type TokenStats struct {
	Total       int64
	Input       int64
	Output      int64
	CacheRead   int64
	CacheWrite  int64
	TurnDelta   int64
	SpeedTokSec float64
	CacheHot    bool
	CacheRatio  *MetricRatio
}

// CostInfo holds session and aggregated ledger spend.
type CostInfo struct {
	SessionUSD float64
	HasSession bool
	TodayUSD   float64
	HasToday   bool
	WeekUSD    float64
	HasWeek    bool
}

// ToolChip represents an active or recently completed tool call.
type ToolChip struct {
	Name       string
	Target     string
	Running    bool
	DurationMs int64
	Count      int
	HasError   bool
}

// AgentCounts summarizes subagent activity.
type AgentCounts struct {
	Running int
	Total   int
	Roles   []string
}

// TaskCounts summarizes task/todo/artifact progress.
type TaskCounts struct {
	Done          int
	Total         int
	Background    int
	ArtifactCount int
}

// MCPInfo summarizes MCP servers and errors.
type MCPInfo struct {
	ServerCount int
	ErrorCount  int
}

// EnvInfo summarizes workspace sandbox, rules, and hooks.
type EnvInfo struct {
	SandboxKnown bool
	SandboxOn    bool
	RuleFiles    int
	HookCount    int
}

// SessionMeta summarizes session title, version, plan, and compactions.
type SessionMeta struct {
	Title       string
	HostVersion string
	PlanTier    string
	Compactions int
}

// CanonicalState is the host-agnostic session snapshot aggregate.
type CanonicalState struct {
	HostID      string
	WidthBudget int
	Status      AgentStatus
	Model       ModelInfo
	Context     MetricRatio
	Workspace   WorkspaceInfo
	Quotas      []QuotaBucket
	Git         *GitInfo
	Tokens      *TokenStats
	Cost        *CostInfo
	DurationSec int64
	Tools       []ToolChip
	Agents      *AgentCounts
	Tasks       *TaskCounts
	MCP         *MCPInfo
	Env         *EnvInfo
	Memory      *MetricRatio
	Session     *SessionMeta
	Custom      map[string]string
}
