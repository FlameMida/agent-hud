package port

import (
	"context"
	"errors"

	"github.com/maverick/agent-hud/internal/domain/config"
)

// ErrForeignStatusLine indicates an existing third-party statusLine configuration
// that requires explicit --replace authorization before overwriting.
var ErrForeignStatusLine = errors.New("existing third-party statusLine detected; re-run with --replace to back up and replace")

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
}

// RenderUseCase renders a normalized HUD statusline for a host.
type RenderUseCase interface {
	Render(ctx context.Context, req RenderRequest) ([]byte, error)
}

// PreviewRequest configures an offline HUD preview render.
type PreviewRequest struct {
	HostID    string
	Width     int
	Preset    string
	Locale    string
	HUDLocale string
	Icons     string
	Format    string // "", "ansi", or "uitree"
	CWD       string
	Env       map[string]string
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
