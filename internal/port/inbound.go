package port

import (
	"context"
	"errors"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// ErrForeignStatusLine indicates a statusLine configuration that agent-hud does not manage (a
// third-party command, a host preset, an explicit off) and that requires explicit --replace
// authorization before it is backed up and overwritten.
var ErrForeignStatusLine = errors.New("existing statusLine that agent-hud does not manage; re-run with --replace to back it up and replace it")

// ErrConfigConflict indicates the target configuration file changed on disk since it was loaded.
var ErrConfigConflict = errors.New("configuration file changed on disk since load")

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
	HostID        string
	RawStdin      []byte
	Env           map[string]string
	WidthOverride int
	ConfigPath    string
	CWD           string
	Format        string // "", "ansi", or "uitree" (empty auto-selects "uitree" for codex, "ansi" otherwise)
	SkipSnapshot  bool   // When true (e.g. doctor smoke render), skips persisting SessionSnapshot
}

// RenderUseCase renders a normalized HUD statusline for a host.
type RenderUseCase interface {
	Render(ctx context.Context, req RenderRequest) ([]byte, error)
}

// PreviewRequest configures an offline HUD preview render.
type PreviewRequest struct {
	HostID        string
	Width         int
	Preset        string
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
	// SkippedBackupReason says why an existing backup was NOT restored (it is unusable for this
	// host) and where it was kept. It is empty unless a backup existed and could not be used;
	// agent-hud's entry was still removed, so this is a warning for the user, not a failure.
	SkippedBackupReason string `json:"skippedBackupReason,omitempty"`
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
	Ledger         CostLedgerSummary     `json:"ledger"`
	Sessions       []SessionSummary      `json:"sessions,omitempty"`
}

// InspectUseCase inspects full unclipped session details and recent cached sessions.
type InspectUseCase interface {
	Inspect(ctx context.Context, req InspectRequest) (InspectReport, error)
	ListSessions(ctx context.Context) ([]SessionSummary, error)
}
