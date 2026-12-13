package port

import (
	"context"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

// Translator is the outbound localization port shared cleanly with the layout domain.
type Translator = layout.Translator

// HostNormalizer translates host-specific stdin JSON and terminal width into CanonicalState.
type HostNormalizer interface {
	ID() string
	DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int
	Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error)
}

// TargetEmitter serializes a LayoutIR into target-specific output (e.g., ANSI text).
type TargetEmitter interface {
	Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error)
}

// ConfigStore reads and losslessly edits JSONC configuration files.
type ConfigStore interface {
	LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error)
	Set(targetProject bool, cwd string, kvs map[string]string) error
	Unset(targetProject bool, cwd string, keys []string) error
	Undo(targetProject bool, cwd string) error
	Reset(targetProject bool, cwd string) error
	SchemaJSON() []byte
	LoadEditable(targetProject bool, cwd string) (EditableConfig, error)
	SaveDraft(targetProject bool, cwd string, base, draft config.Profile, expectedSHA256 string, force bool) (string, error)
}

// CacheStore provides atomic local file caching with permission hygiene and pruning.
type CacheStore interface {
	Read(bucket, key string) ([]byte, time.Time, bool)
	WriteAtomic(bucket, key string, data []byte) error
	PruneOlderThan(maxAge time.Duration) error
}

// Collector populates one or more segments of CanonicalState on demand.
type Collector interface {
	Name() string
	RequiredBy() []string
	Collect(ctx context.Context, state *hud.CanonicalState) error
}

// CollectStatus classifies the outcome of an optional StatusCollector probe for SWR/circuit breaking.
type CollectStatus string

const (
	CollectStatusOK                 CollectStatus = "ok"
	CollectStatusEmptyOrUnsupported CollectStatus = "empty_or_unsupported"
	CollectStatusDegraded           CollectStatus = "degraded"
	CollectStatusFailedOrTimeout    CollectStatus = "failed_or_timeout"
	CollectStatusCanceled           CollectStatus = "canceled"
)

// StatusCollector is an optional extension of Collector distinguishing real errors/timeouts
// from benign empty/degraded results so SWR circuit breakers never trip on non-git workspaces.
type StatusCollector interface {
	Collector
	CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (CollectStatus, error)
}

// CustomSegmentRunner dynamically executes globally configured customSegments
// matching the current viewport's active segment set.
type CustomSegmentRunner interface {
	Run(ctx context.Context, cwd string, specs map[string]config.CustomSegmentSpec, activeSet map[string]struct{}) map[string]string
}

// LedgerStore tracks cross-session daily and weekly spend totals.
type LedgerStore interface {
	RecordAndSummarize(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64, err error)
	Flush(now time.Time) error
	Summarize(now time.Time) (todayUSD, weekUSD float64, sessionCount int)
}

// ScopedQuotaSnapshot represents a cached local quota snapshot for a host or provider scope.
type ScopedQuotaSnapshot struct {
	ScopeKey       string            `json:"scopeKey"`
	SavedAtUnix    int64             `json:"savedAtUnix"`
	ObservedAtUnix int64             `json:"observedAtUnix,omitempty"`
	Stale          bool              `json:"stale"`
	Quotas         []hud.QuotaBucket `json:"quotas"`
}

// QuotaSnapshotStore persists and retrieves recent local quota snapshots by scope key (provider or host).
type QuotaSnapshotStore interface {
	Save(scopeKey string, quotas []hud.QuotaBucket, now time.Time) error
	LoadFresh(scopeKey string, now time.Time) ([]hud.QuotaBucket, bool)
	ListAll(now time.Time) []ScopedQuotaSnapshot
}

// SessionSnapshot stores a persisted render snapshot for agent-hud inspect.
type SessionSnapshot struct {
	SchemaVersion  int                `json:"schemaVersion"`
	CapturedAtUnix int64              `json:"capturedAtUnix"`
	HostID         string             `json:"hostId"`
	SessionID      string             `json:"sessionId"`
	CWD            string             `json:"cwd,omitempty"`
	State          hud.CanonicalState `json:"state"`
}

// SessionSnapshotStore persists and retrieves recent render snapshots.
type SessionSnapshotStore interface {
	SaveIfChanged(snap SessionSnapshot, now time.Time) error
	LoadLatest(hostFilter, sessionID string) (SessionSnapshot, bool)
	List(now time.Time) []SessionSnapshot
}

// HostWireStatus summarizes the current statusLine wiring state of a host settings file.
type HostWireStatus struct {
	Host          string `json:"host"`
	Detected      bool   `json:"detected"`
	SettingsPath  string `json:"settingsPath"`
	Wired         bool   `json:"wired"`
	ForeignOwner  bool   `json:"foreignOwner"`
	Ownership     string `json:"ownership,omitempty"`
	HooksWired    bool   `json:"hooksWired,omitempty"`
	HooksPath     string `json:"hooksPath,omitempty"`
	Command       string `json:"command,omitempty"`
	BackupExists  bool   `json:"backupExists"`
	StatusMessage string `json:"statusMessage,omitempty"`
}

// DaemonProber performs read-only companion daemon health probes without starting a daemon.
type DaemonProber interface {
	Probe(ctx context.Context) (DaemonCheck, error)
}

// DaemonShutdownResult describes the outcome of a version-arbitrated, OS-peer-verified daemon shutdown check.
type DaemonShutdownResult struct {
	Action        string `json:"action"` // "shutdown" | "removed_stale_socket" | "skipped" | "failed"
	RunningBefore bool   `json:"runningBefore"`
	DaemonVersion string `json:"daemonVersion,omitempty"`
	PID           int    `json:"pid,omitempty"`
	Method        string `json:"method,omitempty"` // "ipc_shutdown" | "verified_pid" | "stale_socket" | ""
	Message       string `json:"message,omitempty"`
}

// DaemonController performs safe, version-arbitrated and OS-peer-verified companion daemon shutdowns.
type DaemonController interface {
	ShutdownIfOutdated(ctx context.Context, expectedVersion string) (DaemonShutdownResult, error)
}

// Flusher drains buffered asynchronous persistence within the caller's context deadline.
type Flusher interface {
	FlushContext(ctx context.Context) error
}

// HookEvent represents a single allowlisted, redacted host hook lifecycle event.
type HookEvent struct {
	HostID          string `json:"hostId"`
	SessionID       string `json:"sessionId"`
	Event           string `json:"event"`
	TimestampUnixMs int64  `json:"timestampUnixMs"`
	ToolID          string `json:"toolId,omitempty"`
	ToolName        string `json:"toolName,omitempty"`
	Target          string `json:"target,omitempty"`
	Category        string `json:"category,omitempty"` // "tool" | "mcp" | "agent"
	IsMCP           bool   `json:"isMcp,omitempty"`
	HasError        bool   `json:"hasError,omitempty"`
	AgentID         string `json:"agentId,omitempty"`
	AgentRole       string `json:"agentRole,omitempty"`
	FullyIdle       *bool  `json:"fullyIdle,omitempty"`
	CWD             string `json:"cwd,omitempty"`
	TranscriptPath  string `json:"transcriptPath,omitempty"`
	ModelName       string `json:"modelName,omitempty"`
}

// HookCompletedRecord records one completed tool/MCP/agent event for watermark deduplication.
type HookCompletedRecord struct {
	ID              string `json:"id"`
	Name            string `json:"name,omitempty"`
	Target          string `json:"target,omitempty"`
	Category        string `json:"category"` // "tool" | "mcp" | "agent"
	IsMCP           bool   `json:"isMcp,omitempty"`
	HasError        bool   `json:"hasError,omitempty"`
	StartedAtUnixMs int64  `json:"startedAtUnixMs,omitempty"`
	CompletedAtMs   int64  `json:"completedAtUnixMs"`
}

// HookActiveAgent tracks one currently running subagent reported via hooks.
type HookActiveAgent struct {
	ID              string `json:"id"`
	Role            string `json:"role,omitempty"`
	StartedAtUnixMs int64  `json:"startedAtUnixMs,omitempty"`
}

// HookSessionState is the per-session atomic sidecar persisted under <cacheDir>/hooks/.
type HookSessionState struct {
	SchemaVersion    int                   `json:"schemaVersion"`
	HostID           string                `json:"hostId"`
	SessionID        string                `json:"sessionId"`
	UpdatedAtUnixMs  int64                 `json:"updatedAtUnixMs"`
	ActiveTools      []hud.ToolChip        `json:"activeTools,omitempty"`
	ActiveAgents     []HookActiveAgent     `json:"activeAgents,omitempty"`
	CompletedEvents  []HookCompletedRecord `json:"completedEvents,omitempty"`
	Tombstones       map[string]int64      `json:"tombstones,omitempty"`
	PendingConfirm   bool                  `json:"pendingConfirm,omitempty"`
	PendingConfirmAt int64                 `json:"pendingConfirmAtUnixMs,omitempty"`
	ToolsCompleted   int                   `json:"toolsCompleted,omitempty"`
	MCPCompleted     int                   `json:"mcpCompleted,omitempty"`
	MCPErrors        int                   `json:"mcpErrors,omitempty"`
	AgentsCompleted  int                   `json:"agentsCompleted,omitempty"`
}

// HookEventStore persists and reads per-session lightweight hook sidecar files.
type HookEventStore interface {
	Apply(event HookEvent, now time.Time) error
	LoadFresh(hostID, sessionID string, now time.Time) (HookSessionState, bool)
}

// HostSettingsStore safely reads, backs up, and updates host settings.json files.
type HostSettingsStore interface {
	Wire(host string, binaryPath string, replace bool) (WireResult, error)
	WireWithOptions(host string, binaryPath string, opts WireOptions) (WireResult, error)
	Unwire(host string) (UnwireResult, error)
	Inspect(host string) (HostWireStatus, error)
}
