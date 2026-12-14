package port

import (
	"context"
	"errors"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// ErrForeignStatusLine indicates an existing third-party statusLine configuration
// that requires explicit --replace authorization before overwriting.
var ErrForeignStatusLine = errors.New("existing third-party statusLine detected; re-run with --replace to back up and replace")

// ErrConfigConflict indicates the target configuration file changed on disk since it was loaded.
var ErrConfigConflict = errors.New("configuration file changed on disk since load")

// ErrConfigRecoveredFromUndo indicates the global config.jsonc failed syntax or semantic
// validation and was transparently recovered using the sibling config.undo.jsonc backup.
var ErrConfigRecoveredFromUndo = errors.New("global configuration invalid; recovered from undo backup")

// ErrWorkspaceConfigInvalid indicates the workspace .agent-hud.jsonc failed syntax or semantic
// validation; callers retain the global display profile while forcing fail-closed offline policy.
var ErrWorkspaceConfigInvalid = errors.New("workspace configuration invalid; keeping global display profile with fail-closed offline policy")

// EditableConfig represents a single-scope sparse configuration document with its content digest.
type EditableConfig struct {
	Scope     string         `json:"scope"`
	Path      string         `json:"path"`
	Exists    bool           `json:"exists"`
	RawSHA256 string         `json:"rawSha256"`
	Profile   config.Profile `json:"profile"`
}

// RenderRequest carries host-provided input for a single HUD render pass.
type RenderRequest struct {
	HostID              string
	RawStdin            []byte
	Env                 map[string]string
	WidthOverride       int
	ConfigPath          string
	IsCLIExplicitConfig bool // When true, ConfigPath originated from CLI --config (never elevated from IPC)
	CWD                 string
	Format              string // "", "ansi", or "uitree" (empty auto-selects "uitree" for codex, "ansi" otherwise)
	SkipSnapshot        bool   // When true (e.g. doctor smoke render), skips persisting SessionSnapshot
	ReadOnly            bool   // When true (e.g. doctor), disables all disk writes, custom segment execs, and background refreshes
	Offline             bool   // When true, enforces fail-closed offline policy for this render pass
	GatewayHost         string // Optional allowlisted gateway hostname override (e.g. from Pi IPC)
}

// RenderUseCase renders a normalized HUD statusline for a host.
type RenderUseCase interface {
	Render(ctx context.Context, req RenderRequest) ([]byte, error)
}

// RenderResult carries rendered output bytes together with render-derived scheduling and session revision metadata.
type RenderResult struct {
	Output                   []byte
	NextActivityExpiryUnixMs int64
	SessionStateRevision     uint64
	SessionSourceGen         uint64
	SessionLeafEntryID       string
	EmitSucceeded            bool
	HudNormalHeight          int
	HudHasNotice             bool
}

// RenderWithMetaUseCase is an optional non-breaking extension of RenderUseCase that returns
// render-derived metadata (such as the next transient activity expiry timestamp for Pi redraws).
type RenderWithMetaUseCase interface {
	RenderWithMeta(ctx context.Context, req RenderRequest) (RenderResult, error)
}

// PreparedRender holds a computed HUD frame and a deferred commit callback.
// Discarding PreparedRender without calling Commit guarantees zero disk writes or ledger updates.
type PreparedRender struct {
	Output                   []byte
	NextActivityExpiryUnixMs int64
	SessionStateRevision     uint64
	SessionSourceGen         uint64
	SessionLeafEntryID       string
	EmitSucceeded            bool
	HudNormalHeight          int
	HudHasNotice             bool
	Commit                   func()
}

// DeferredCommitRenderUseCase is an optional extension of RenderUseCase separating read-only
// frame computation from persistence side effects so hard-deadline servers (e.g., MCP 220ms)
// can abandon slow renders with zero late writes and build instant stdin-only fallback frames.
type DeferredCommitRenderUseCase interface {
	PrepareRender(ctx context.Context, req RenderRequest) (PreparedRender, error)
	RenderFallback(req RenderRequest) ([]byte, error)
}

// PreviewRequest configures an offline HUD preview render.
type PreviewRequest struct {
	HostID        string
	Width         int
	Preset        string
	Theme         string
	Locale        string
	HUDLocale     string
	Icons         string
	Format        string // "", "ansi", or "uitree"
	CWD           string
	Env           map[string]string
	DraftProfile  *config.Profile
	StateOverride *hud.CanonicalState
}

// PreviewUseCase renders a sample HUD preview for visual inspection.
type PreviewUseCase interface {
	Preview(ctx context.Context, req PreviewRequest) ([]byte, error)
}

// ConfigUseCase manages comment-preserving JSONC configuration operations.
type ConfigUseCase interface {
	Get(cwd, dotPath string) (string, error)
	Set(cwd string, project bool, assignments []string) error
	Unset(cwd string, project bool, keys []string) error
	Undo(cwd string, project bool) error
	Reset(cwd string, project bool) error
	Schema() []byte
	LoadEditable(cwd string, project bool) (EditableConfig, error)
	SaveDraft(cwd string, project bool, base, draft config.Profile, expectedSHA256 string, force bool) (string, error)
}

// HostCheck reports binding and health status for a single Agent CLI host.
type HostCheck struct {
	Host          string `json:"host"`
	Detected      bool   `json:"detected"`
	Wired         bool   `json:"wired"`
	SettingsPath  string `json:"settingsPath,omitempty"`
	Command       string `json:"command,omitempty"`
	ForeignOwner  bool   `json:"foreignOwner,omitempty"`
	Ownership     string `json:"ownership,omitempty"`
	HooksWired    bool   `json:"hooksWired,omitempty"`
	HooksPath     string `json:"hooksPath,omitempty"`
	StatusMessage string `json:"statusMessage,omitempty"`
}

// DaemonCheck reports read-only companion IPC daemon diagnostics.
type DaemonCheck struct {
	Running           bool   `json:"running"`
	SocketPath        string `json:"socketPath"`
	Version           string `json:"version,omitempty"`
	PID               int    `json:"pid,omitempty"`
	ActiveConnections int    `json:"activeConnections,omitempty"`
	StaleSocket       bool   `json:"staleSocket,omitempty"`
	VersionMismatch   bool   `json:"versionMismatch,omitempty"`
	Warning           string `json:"warning,omitempty"`
}

// DoctorReport summarizes environment, configuration, security, daemon, and smoke-render diagnostics.
type DoctorReport struct {
	OK               bool                     `json:"ok"`
	BinaryVersion    string                   `json:"binaryVersion"`
	Hosts            []HostCheck              `json:"hosts"`
	Daemon           *DaemonCheck             `json:"daemon,omitempty"`
	ConfigValid      bool                     `json:"configValid"`
	ConfigError      string                   `json:"configError,omitempty"`
	SecurityWarnings []config.SecurityWarning `json:"securityWarnings,omitempty"`
	SmokeRenderOK    bool                     `json:"smokeRenderOk"`
}

// DoctorUseCase diagnoses runtime wiring, config validity, security warnings, and smoke rendering.
type DoctorUseCase interface {
	Diagnose(ctx context.Context, hostFilter string, cwd string) (DoctorReport, error)
}

// RepairAction records one idempotent self-heal step performed by doctor --fix.
type RepairAction struct {
	ID      string `json:"id"`
	Target  string `json:"target,omitempty"`
	Status  string `json:"status"` // "fixed" | "skipped" | "failed"
	Message string `json:"message,omitempty"`
}

// RepairReport summarizes doctor --fix actions and post-repair verification.
type RepairReport struct {
	OK         bool           `json:"ok"`
	Actions    []RepairAction `json:"actions"`
	PostReport DoctorReport   `json:"postReport"`
}

// RepairUseCase runs safe, idempotent runtime repairs with per-action post-condition verification.
type RepairUseCase interface {
	Repair(ctx context.Context, hostFilter string, cwd string) (RepairReport, error)
}

// WireResult describes the outcome of wiring a host statusLine configuration.
type WireResult struct {
	Host         string `json:"host"`
	SettingsPath string `json:"settingsPath"`
	Command      string `json:"command"`
	BackupPath   string `json:"backupPath,omitempty"`
	Replaced     bool   `json:"replaced,omitempty"`
}

// UnwireResult describes the outcome of unwiring or restoring a host statusLine configuration.
type UnwireResult struct {
	Host            string `json:"host"`
	SettingsPath    string `json:"settingsPath"`
	RestoredBackup  bool   `json:"restoredBackup"`
	RestoredCommand string `json:"restoredCommand,omitempty"`
}

// WireOptions configures host-specific wiring options.
type WireOptions struct {
	Replace    bool
	PackageDir string
	CWD        string
}

// WireUseCase safely wires and unwires agent-hud into host settings files.
type WireUseCase interface {
	Wire(ctx context.Context, host string, replace bool) (WireResult, error)
	WireWithOptions(ctx context.Context, host string, opts WireOptions) (WireResult, error)
	Unwire(ctx context.Context, host string) (UnwireResult, error)
}

// InspectRequest selects a target session snapshot for inspection.
type InspectRequest struct {
	HostID    string
	SessionID string
	CWD       string
	Env       map[string]string
}

// SessionSummary summarizes one cached session snapshot for selection lists.
type SessionSummary struct {
	HostID         string `json:"hostId"`
	SessionID      string `json:"sessionId"`
	CWD            string `json:"cwd,omitempty"`
	Model          string `json:"model,omitempty"`
	CapturedAtUnix int64  `json:"capturedAtUnix"`
	AgeSec         int64  `json:"ageSec"`
}

// CostLedgerSummary summarizes local cross-session daily and weekly spend.
type CostLedgerSummary struct {
	TodayUSD     float64 `json:"todayUsd"`
	WeekUSD      float64 `json:"weekUsd"`
	SessionCount int     `json:"sessionCount"`
}

// InspectReport is the complete unclipped detail view returned by InspectUseCase.
type InspectReport struct {
	FallbackEmpty  bool                  `json:"fallbackEmpty"`
	CapturedAtUnix int64                 `json:"capturedAtUnix,omitempty"`
	AgeSec         int64                 `json:"ageSec,omitempty"`
	HostID         string                `json:"hostId,omitempty"`
	SessionID      string                `json:"sessionId,omitempty"`
	CWD            string                `json:"cwd,omitempty"`
	State          hud.CanonicalState    `json:"state"`
	Quotas         []ScopedQuotaSnapshot `json:"quotas,omitempty"`
	Ledger          CostLedgerSummary     `json:"ledger"`
	Sessions        []SessionSummary      `json:"sessions,omitempty"`
	EffectiveLocale string                `json:"effectiveLocale,omitempty"`
}

// InspectUseCase inspects full unclipped session details and recent cached sessions.
type InspectUseCase interface {
	Inspect(ctx context.Context, req InspectRequest) (InspectReport, error)
	ListSessions(ctx context.Context) ([]SessionSummary, error)
}

// SyncRequest configures a one-shot background/CLI sync for pricing catalog and/or Agy quota.
type SyncRequest struct {
	Target              string // "all" | "quota" | "pricing"
	Scope               string
	ConfigPath          string
	IsCLIExplicitConfig bool
	CWD                 string
	HostID              string
	Env                 map[string]string
	Force               bool
	Background          bool
	Offline             bool
}

// SyncPricingReport describes the outcome of the pricing catalog sync target.
type SyncPricingReport struct {
	Status        string `json:"status"`
	Source        string `json:"source"`
	Models        int    `json:"models"`
	UpdatedAtUnix int64  `json:"updatedAtUnix"`
	Reason        string `json:"reason,omitempty"`
	Error         string `json:"error,omitempty"`
}

// SyncQuotaReport describes the outcome of the Agy quota sync target.
type SyncQuotaReport struct {
	Status         string `json:"status"`
	Host           string `json:"host"`
	ScopeLabel     string `json:"scopeLabel"`
	Buckets        int    `json:"buckets"`
	ObservedAtUnix int64  `json:"observedAtUnix"`
	Reason         string `json:"reason,omitempty"`
	Error          string `json:"error,omitempty"`
}

// SyncReport is the fixed redacted JSON contract emitted by agent-hud sync.
type SyncReport struct {
	OK      bool              `json:"ok"`
	Offline bool              `json:"offline"`
	Pricing SyncPricingReport `json:"pricing"`
	Quota   SyncQuotaReport   `json:"quota"`
}

// SyncUseCase executes deterministic, flock-guarded pricing and Agy quota synchronization.
type SyncUseCase interface {
	Sync(ctx context.Context, req SyncRequest) (SyncReport, int, error)
}
