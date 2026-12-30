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

// ErrNoUndoBackup indicates no undo backup exists for the targeted configuration scope.
var ErrNoUndoBackup = errors.New("no undo backup found")

// ErrUninstallInProgress indicates an active uninstall holds an exclusive lifecycle domain lock.
var ErrUninstallInProgress = errors.New("uninstall is already in progress")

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
	Output                        []byte
	NextActivityExpiryUnixMs      int64
	SessionStateRevision          uint64
	SessionSourceGen              uint64
	SessionLeafEntryID            string
	SessionRevisionResyncNeeded   bool
	SessionMigrationPrefixTargets map[string][10]int64
	SessionAccountingVersion      int
	EmitSucceeded                 bool
	HudNormalHeight               int
	HudHasNotice                  bool
	HudLineRoles                  []string
}

// RenderWithMetaUseCase is an optional non-breaking extension of RenderUseCase that returns
// render-derived metadata (such as the next transient activity expiry timestamp for Pi redraws).
type RenderWithMetaUseCase interface {
	RenderWithMeta(ctx context.Context, req RenderRequest) (RenderResult, error)
}

// PreparedRender holds a computed HUD frame and a deferred commit callback.
// Discarding PreparedRender without calling Commit guarantees zero disk writes or ledger updates.
type PreparedRender struct {
	Output                        []byte
	NextActivityExpiryUnixMs      int64
	SessionStateRevision          uint64
	SessionSourceGen              uint64
	SessionLeafEntryID            string
	SessionRevisionResyncNeeded   bool
	SessionMigrationPrefixTargets map[string][10]int64
	SessionAccountingVersion      int
	EmitSucceeded                 bool
	HudNormalHeight               int
	HudHasNotice                  bool
	HudLineRoles                  []string
	Commit                        func()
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
	HeightBudget  int // Optional vertical HUD line capacity (0 = unbounded)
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
	Host             string `json:"host"`
	Detected         bool   `json:"detected"`
	Wired            bool   `json:"wired"`
	SettingsPath     string `json:"settingsPath,omitempty"`
	Command          string `json:"command,omitempty"`
	ForeignOwner     bool   `json:"foreignOwner"`
	Ownership        string `json:"ownership,omitempty"`
	HooksWired       bool   `json:"hooksWired"`
	HooksPath        string `json:"hooksPath,omitempty"`
	SkillPath        string `json:"skillPath,omitempty"`
	SkillStatus      string `json:"skillStatus,omitempty"`
	SkillError       string `json:"skillError,omitempty"`
	WireStatePresent bool   `json:"wireStatePresent"`
	WireStateDrift   bool   `json:"wireStateDrift"`
	StatusMessage    string `json:"statusMessage,omitempty"`
}

// DaemonCheck reports read-only companion IPC daemon diagnostics.
type DaemonCheck struct {
	Running           bool   `json:"running"`
	SocketPath        string `json:"socketPath"`
	Version           string `json:"version,omitempty"`
	PID               int    `json:"pid,omitempty"`
	ActiveConnections int    `json:"activeConnections,omitempty"`
	StaleSocket       bool   `json:"staleSocket"`
	VersionMismatch   bool   `json:"versionMismatch"`
	Warning           string `json:"warning,omitempty"`
	CacheDirHash      string `json:"-"`
}

// DoctorReport summarizes environment, configuration, security, daemon, and smoke-render diagnostics.
type DoctorReport struct {
	OK               bool                     `json:"ok"`
	BinaryVersion    string                   `json:"binaryVersion"`
	Binary           *BinaryStatus            `json:"binary,omitempty"`
	Update           *UpdateCheck             `json:"update,omitempty"`
	Hosts            []HostCheck              `json:"hosts"`
	Daemon           *DaemonCheck             `json:"daemon,omitempty"`
	ConfigValid      bool                     `json:"configValid"`
	ConfigError      string                   `json:"configError,omitempty"`
	SecurityWarnings []config.SecurityWarning `json:"securityWarnings"`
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
	Replaced     bool   `json:"replaced"`
	SkillPath    string `json:"skillPath,omitempty"`
	SkillStatus  string `json:"skillStatus,omitempty"`
	SkillError   string `json:"skillError,omitempty"`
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
	Replace                    bool
	PackageDir                 string
	CWD                        string
	SkipSkill                  bool
	ExpectedConflictDigest     string
	RequireConflictDigestMatch bool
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
	FallbackEmpty   bool                  `json:"fallbackEmpty"`
	CostEnabled     bool                  `json:"costEnabled"`
	CapturedAtUnix  int64                 `json:"capturedAtUnix,omitempty"`
	AgeSec          int64                 `json:"ageSec,omitempty"`
	HostID          string                `json:"hostId,omitempty"`
	SessionID       string                `json:"sessionId,omitempty"`
	CWD             string                `json:"cwd,omitempty"`
	State           hud.CanonicalState    `json:"state"`
	Quotas          []ScopedQuotaSnapshot `json:"quotas,omitempty"`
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

// ExpectedBinaryIdentity binds a post-apply or managed-asset reconciliation check to an exact version and digest.
type ExpectedBinaryIdentity struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// FrozenFileIdentity captures cross-platform OS file identity as defense-in-depth for uninstall --resume.
type FrozenFileIdentity struct {
	Captured        bool   `json:"captured"`
	Dev             uint64 `json:"dev,omitempty"`
	Ino             uint64 `json:"ino,omitempty"`
	VolumeSerial    uint32 `json:"volumeSerial,omitempty"`
	FileIndexHigh   uint32 `json:"fileIndexHigh,omitempty"`
	FileIndexLow    uint32 `json:"fileIndexLow,omitempty"`
	Size            int64  `json:"size,omitempty"`
	ModTimeUnixNano int64  `json:"modTimeUnixNano,omitempty"`
}

// FrozenRCEntry freezes one managed shell rc block written by PathManager.
type FrozenRCEntry struct {
	Path                string `json:"path"`
	Shell               string `json:"shell"`
	DirEntry            string `json:"dirEntry"`
	DedicatedFile       bool   `json:"dedicatedFile"`
	BlockSHA256         string `json:"blockSha256"`
	AddedLeadingNewline bool   `json:"addedLeadingNewline"`
}

// FrozenWindowsPath freezes one managed Windows HKCU\Environment\Path entry.
type FrozenWindowsPath struct {
	Entry           string `json:"entry"`
	AddedByAgentHUD bool   `json:"addedByAgentHUD"`
}

// FrozenPathManifest freezes the managed PATH ownership state for safe generation-checked uninstall.
type FrozenPathManifest struct {
	InstallGenID       string             `json:"installGenId"`
	BinarySHA256       string             `json:"binarySha256"`
	BinaryPublishGenID string             `json:"binaryPublishGenId,omitempty"`
	GOOS               string             `json:"goos"`
	SymlinkPath        string             `json:"symlinkPath,omitempty"`
	SymlinkTarget      string             `json:"symlinkTarget,omitempty"`
	RCFiles            []FrozenRCEntry    `json:"rcFiles"`
	WindowsUserPath    *FrozenWindowsPath `json:"windowsUserPath,omitempty"`
}

// PathConfigReport describes the redacted outcome of agent-hud path status|install|uninstall.
type PathConfigReport struct {
	OK                bool     `json:"ok"`
	Operation         string   `json:"operation"` // "status"|"install"|"uninstall"
	Action            string   `json:"action"`    // "configured"|"missing"|"installed"|"up_to_date"|"already_in_path"|"removed"|"skipped"|"manual_required"|"partial_failure"|"failed"
	Reason            string   `json:"reason,omitempty"`
	Error             string   `json:"error,omitempty"`
	GOOS              string   `json:"goos"`
	Shell             string   `json:"shell"`
	StablePath        string   `json:"stablePath"`
	SymlinkPath       string   `json:"symlinkPath,omitempty"`
	SymlinkAction     string   `json:"symlinkAction,omitempty"`
	RCAction          string   `json:"rcAction,omitempty"`
	RCFiles           []string `json:"rcFiles"`
	WindowsPathAction string   `json:"windowsPathAction,omitempty"`
	WindowsUserPath   string   `json:"windowsUserPath,omitempty"`
	BroadcastSent     bool     `json:"broadcastSent"`
	ReloadRequired    bool     `json:"reloadRequired"`
	PathGuidance      string   `json:"pathGuidance,omitempty"`
	PreservedPaths    []string `json:"preservedPaths"`
	ManualFollowups   []string `json:"manualFollowups"`
	MetadataWarning   string   `json:"-"`
}

// PathUseCase exposes cross-platform managed PATH status, installation, and reversible removal.
type PathUseCase interface {
	Status(ctx context.Context, env map[string]string) (PathConfigReport, error)
	Install(ctx context.Context, env map[string]string, opts PathInstallOptions) (PathConfigReport, int, error)
	Uninstall(ctx context.Context, env map[string]string) (PathConfigReport, int, error)
}

// BinaryStatus describes read-only current/stable binary location, PATH shadowing, and shell guidance.
type BinaryStatus struct {
	Version              string   `json:"version"`
	CurrentPath          string   `json:"currentPath,omitempty"`
	StablePath           string   `json:"stablePath"`
	StableExists         bool     `json:"stableExists"`
	CurrentIsStable      bool     `json:"currentIsStable"`
	NeedsInstall         bool     `json:"needsInstall"`
	InPath               bool     `json:"inPath"`
	PathResolved         string   `json:"pathResolved,omitempty"`
	StableDirInPath      bool     `json:"stableDirInPath"`
	PathShadowed         bool     `json:"pathShadowed"`
	PathEffective        bool     `json:"pathEffective"`
	ManagedSymlinkPath   string   `json:"managedSymlinkPath,omitempty"`
	ManagedSymlinkStatus string   `json:"managedSymlinkStatus,omitempty"`
	PathConfigManaged    bool     `json:"pathConfigManaged"`
	PathConfigStatus     string   `json:"pathConfigStatus,omitempty"`
	PathConfigTargets    []string `json:"pathConfigTargets"`
	PublishLockWarning   string   `json:"publishLockWarning,omitempty"`
	MetadataWarning      string   `json:"-"`
	Shell                string   `json:"shell"`
	PathGuidance         string   `json:"pathGuidance,omitempty"`
}

// BinaryInstallResult reports the outcome of installing/updating the managed stable binary.
type BinaryInstallResult struct {
	Action          string            `json:"action"` // "installed"|"updated"|"up_to_date"|"skipped"|"failed"
	Reason          string            `json:"reason,omitempty"`
	SourcePath      string            `json:"sourcePath,omitempty"`
	TargetPath      string            `json:"targetPath,omitempty"`
	WiredBinaryPath string            `json:"wiredBinaryPath,omitempty"`
	PathResult      *PathConfigReport `json:"pathResult,omitempty"`
	BinaryStatus
}

// InitDetectRequest configures read-only initialization detection.
type InitDetectRequest struct {
	HostFilter string
	CWD        string
	Env        map[string]string
}

// InitConfigStatus summarizes global configuration presence, validity, and digest.
type InitConfigStatus struct {
	GlobalPath      string `json:"globalPath"`
	GlobalExists    bool   `json:"globalExists"`
	GlobalValid     bool   `json:"globalValid"`
	GlobalError     string `json:"globalError,omitempty"`
	RawSHA256       string `json:"rawSha256"`
	EffectiveLocale string `json:"effectiveLocale,omitempty"`
	EffectivePreset string `json:"effectivePreset,omitempty"`
	EffectiveTheme  string `json:"effectiveTheme,omitempty"`
}

// InitHostCheck augments HostCheck with initialization selection recommendation and backup state.
type InitHostCheck struct {
	HostCheck
	RecommendedSelect bool `json:"recommendedSelect"`
	BackupExists      bool `json:"backupExists"`
}

// InitDetectReport is the read-only headless initialization discovery contract.
type InitDetectReport struct {
	OK         bool             `json:"ok"`
	Binary     BinaryStatus     `json:"binary"`
	Config     InitConfigStatus `json:"config"`
	Hosts      []InitHostCheck  `json:"hosts"`
	Themes     []string         `json:"themes"`
	Presets    []string         `json:"presets"`
	Locales    []string         `json:"locales"`
	PathStyles []string         `json:"pathStyles"`
}

// InitApplyRequest configures idempotent headless initialization application.
type InitApplyRequest struct {
	Hosts               []string
	HostSelector        string
	ReplaceHosts        []string
	Preset              string
	Theme               string
	PathStyle           string
	Locale              string
	HUDLocale           string
	Icons               string
	ValueFormat         string
	BarStyle            string
	Currency            string
	PackageDir          string
	NoInstallBinary     bool
	NoModifyPath        bool
	NoSkill             bool
	CheckSHA256         bool
	ExpectedSHA256      string
	CWD                 string
	Env                 map[string]string
	ExplicitConfigFlags bool
}

// InitHostResult records per-host wiring outcome during init --apply.
type InitHostResult struct {
	Host         string `json:"host"`
	Status       string `json:"status"` // "wired"|"skipped_foreign"|"skipped_not_detected"|"conflict"|"failed"|"not_executed"
	SettingsPath string `json:"settingsPath,omitempty"`
	Command      string `json:"command,omitempty"`
	BackupPath   string `json:"backupPath,omitempty"`
	SkillPath    string `json:"skillPath,omitempty"`
	SkillStatus  string `json:"skillStatus,omitempty"`
	SkillError   string `json:"skillError,omitempty"`
	Message      string `json:"message,omitempty"`
	Replaced     bool   `json:"replaced"`
}

// InitPostCheck captures read-only post-init configuration and smoke-render verification.
type InitPostCheck struct {
	OK            bool `json:"ok"`
	ConfigValid   bool `json:"configValid"`
	SmokeRenderOK bool `json:"smokeRenderOk"`
}

// InitApplyReport is the headless initialization execution contract.
type InitApplyReport struct {
	OK            bool                `json:"ok"`
	ErrorCode     string              `json:"errorCode,omitempty"`
	Error         string              `json:"error,omitempty"`
	ConflictHosts []string            `json:"conflictHosts"`
	Binary        BinaryInstallResult `json:"binary"`
	ConfigAction  string              `json:"configAction"` // "created"|"updated"|"unchanged"|"skipped"|"failed"
	ConfigPath    string              `json:"configPath"`
	NewSHA256     string              `json:"newSha256,omitempty"`
	Hosts         []InitHostResult    `json:"hosts"`
	PostCheck     *InitPostCheck      `json:"postCheck,omitempty"`
}

// InitUseCase implements headless initialization detection and idempotent application.
type InitUseCase interface {
	Detect(ctx context.Context, req InitDetectRequest) (InitDetectReport, error)
	Apply(ctx context.Context, req InitApplyRequest) (InitApplyReport, int, error)
}

// ConfigInspectReport reports sparse editable and merged effective config state for a scope.
type ConfigInspectReport struct {
	OK               bool                     `json:"ok"`
	Scope            string                   `json:"scope"`
	Path             string                   `json:"path"`
	Exists           bool                     `json:"exists"`
	Valid            bool                     `json:"valid"`
	ErrorCode        string                   `json:"errorCode,omitempty"`
	Error            string                   `json:"error,omitempty"`
	RawSHA256        string                   `json:"rawSha256"`
	HasUndo          bool                     `json:"hasUndo"`
	EditableRaw      map[string]any           `json:"editableRaw,omitempty"`
	EditableProfile  config.Profile           `json:"editableProfile"`
	EffectiveProfile config.Profile           `json:"effectiveProfile"`
	HostOverrideKeys []string                 `json:"hostOverrideKeys"`
	SecurityWarnings []config.SecurityWarning `json:"securityWarnings"`
}

// ConfigPatchRequest configures an atomic combined set+unset JSONC configuration patch.
type ConfigPatchRequest struct {
	Project        bool
	CWD            string
	Set            map[string]string
	Unset          []string
	CheckSHA256    bool
	ExpectedSHA256 string
	DryRun         bool
}

// ConfigPatchResult reports the outcome of applying or dry-running a ConfigPatchRequest.
type ConfigPatchResult struct {
	OK               bool                     `json:"ok"`
	DryRun           bool                     `json:"dryRun"`
	Changed          bool                     `json:"changed"`
	Scope            string                   `json:"scope"`
	Path             string                   `json:"path"`
	PreviousSHA256   string                   `json:"previousSha256"`
	NewSHA256        string                   `json:"newSha256"`
	ChangedKeys      []string                 `json:"changedKeys"`
	RemovedKeys      []string                 `json:"removedKeys"`
	UndoAvailable    bool                     `json:"undoAvailable"`
	EffectiveProfile *config.Profile          `json:"effectiveProfile,omitempty"`
	SecurityWarnings []config.SecurityWarning `json:"securityWarnings"`
}

// ConfigMutationReport is the structured JSON contract for config undo --json and config reset --json.
type ConfigMutationReport struct {
	OK            bool   `json:"ok"`
	Action        string `json:"action"` // "undo"|"reset"
	Scope         string `json:"scope"`  // "global"|"project"
	Path          string `json:"path"`
	NewSHA256     string `json:"newSha256"`
	UndoAvailable bool   `json:"undoAvailable"`
}

// ThemeCatalogItem describes one built-in HUD theme preset.
type ThemeCatalogItem struct {
	Name      string              `json:"name"`
	Separator string              `json:"separator"`
	Capsule   bool                `json:"capsule"`
	Colors    config.ColorPalette `json:"colors"`
}

// ThemeCatalogReport enumerates built-in themes and configuration option catalogs.
type ThemeCatalogReport struct {
	OK           bool               `json:"ok"`
	Themes       []ThemeCatalogItem `json:"themes"`
	Presets      []string           `json:"presets"`
	PathStyles   []string           `json:"pathStyles"`
	Locales      []string           `json:"locales"`
	ValueFormats []string           `json:"valueFormats"`
	BarStyles    []string           `json:"barStyles"`
	Icons        []string           `json:"icons"`
	AlignModes   []string           `json:"alignModes"`
}

// ConfigPreviewRequest configures a zero-write draft preview render.
type ConfigPreviewRequest struct {
	HostID        string
	Width         int
	Format        string
	Preset        string
	Theme         string
	PathStyle     string
	Locale        string
	HUDLocale     string
	Icons         string
	Set           map[string]string
	Unset         []string
	Project       bool
	CWD           string
	Env           map[string]string
	StateOverride *hud.CanonicalState
}

// ConfigPreviewReport carries redacted preview output and readable plain lines.
type ConfigPreviewReport struct {
	OK         bool     `json:"ok"`
	Host       string   `json:"host"`
	Width      int      `json:"width"`
	Format     string   `json:"format"`
	Output     string   `json:"output"`
	Lines      []string `json:"lines"`
	PlainLines []string `json:"plainLines"`
}

// ConfigLifecycleUseCase implements headless config inspection, atomic patch, themes, and preview.
type ConfigLifecycleUseCase interface {
	Inspect(cwd string, project bool) (ConfigInspectReport, error)
	Apply(req ConfigPatchRequest) (ConfigPatchResult, error)
	Themes() ThemeCatalogReport
	PreviewDraft(ctx context.Context, req ConfigPreviewRequest) (ConfigPreviewReport, error)
}

// HostDependencySnapshot reports structured read-only host artifact and binary dependencies for uninstall pre-checks.
type HostDependencySnapshot struct {
	Host                       string   `json:"host"`
	ProbeComplete              bool     `json:"probeComplete"`
	ProbeError                 string   `json:"probeError,omitempty"`
	SettingsPath               string   `json:"settingsPath,omitempty"`
	ResolvedSettingsTarget     string   `json:"resolvedSettingsTarget,omitempty"`
	HooksPath                  string   `json:"hooksPath,omitempty"`
	ResolvedHooksTarget        string   `json:"resolvedHooksTarget,omitempty"`
	SkillPath                  string   `json:"skillPath,omitempty"`
	PrimarySlotOwnership       string   `json:"primarySlotOwnership"` // "none"|"owned"|"foreign"|"unknown"
	PrimarySlotCommand         string   `json:"primarySlotCommand,omitempty"`
	HooksOwned                 bool     `json:"hooksOwned"`
	MCPOwned                   bool     `json:"mcpOwned"`
	PluginEnabled              bool     `json:"pluginEnabled"`
	SkillStatus                string   `json:"skillStatus,omitempty"`
	BackupAvailable            bool     `json:"backupAvailable"`
	PiRestoreAction            string   `json:"piRestoreAction,omitempty"`
	ReferencesManagedBinary    bool     `json:"referencesManagedBinary"`
	ReferencesCurrentBinary    bool     `json:"referencesCurrentBinary"`
	ReferencesManagedPiPackage bool     `json:"referencesManagedPiPackage"`
	BoundBinaryPaths           []string `json:"boundBinaryPaths"`
	ActiveArtifacts            []string `json:"activeArtifacts"`
	PendingRestoreDigests      []string `json:"pendingRestoreDigests"`
	ObservedPackageDigests     []string `json:"observedPackageDigests"`
}

// UninstallRequest configures headless uninstall planning or execution.
type UninstallRequest struct {
	Hosts          []string
	HostsExplicit  bool
	PurgeCache     bool
	PurgeConfig    bool
	PurgePiPackage bool
	PurgeBinary    bool
	PurgeAll       bool
	PurgeExplicit  bool
	ConfirmPurge   bool
	Resume         bool
	ExpectedRunID  string
	CWD            string
	Env            map[string]string
}

// UninstallStepPlan describes one planned step in an uninstall execution plan.
type UninstallStepPlan struct {
	ID              string   `json:"id"`
	Phase           string   `json:"phase"` // "phase_a"|"phase_b"
	Target          string   `json:"target"`
	Action          string   `json:"action"`
	Reversible      bool     `json:"reversible"`
	BackupAvailable bool     `json:"backupAvailable"`
	AffectedPaths   []string `json:"affectedPaths"`
	ForeignWarning  string   `json:"foreignWarning,omitempty"`
	ManualNote      string   `json:"manualNote,omitempty"`
}

// UninstallStepResult records the outcome of one executed uninstall step.
type UninstallStepResult struct {
	ID             string   `json:"id"`
	Phase          string   `json:"phase"`
	Target         string   `json:"target"`
	Status         string   `json:"status"` // "done"|"skipped"|"partial_foreign_preserved"|"blocked_by_prior_failure"|"manual_required"|"failed"
	Message        string   `json:"message,omitempty"`
	RestoredBackup bool     `json:"restoredBackup"`
	AffectedPaths  []string `json:"affectedPaths"`
	PreservedPaths []string `json:"preservedPaths"`
}

// UninstallJournalTargets freezes canonical directories and host targets for safe resume verification.
type UninstallJournalTargets struct {
	ConfigDir                   string              `json:"configDir"`
	CacheDir                    string              `json:"cacheDir"`
	DataDir                     string              `json:"dataDir"`
	StableBinaryPath            string              `json:"stableBinaryPath"`
	SocketPath                  string              `json:"socketPath"`
	SocketPathError             string              `json:"-"`
	PiPackageDir                string              `json:"piPackageDir"`
	HostSettings                map[string]string   `json:"hostSettings"`
	ResolvedHostSettingsTargets map[string]string   `json:"resolvedHostSettingsTargets"`
	HostHooks                   map[string]string   `json:"hostHooks"`
	ResolvedHostHooksTargets    map[string]string   `json:"resolvedHostHooksTargets"`
	HostSkills                  map[string]string   `json:"hostSkills"`
	BinaryFrozen                bool                `json:"binaryFrozen,omitempty"`
	FrozenBinarySHA256          string              `json:"frozenBinarySha256,omitempty"`
	FrozenBinaryPublishGenID    string              `json:"frozenBinaryPublishGenId,omitempty"`
	FrozenBinaryFileIdentity    *FrozenFileIdentity `json:"frozenBinaryFileIdentity,omitempty"`
	FrozenPath                  *FrozenPathManifest `json:"frozenPath,omitempty"`
	UpdateStageDir              string              `json:"updateStageDir,omitempty"`
}

// UninstallJournalRequest freezes the effective uninstall request in the persisted journal.
type UninstallJournalRequest struct {
	Hosts           []string                `json:"hosts"`
	PurgeCache      bool                    `json:"purgeCache"`
	PurgeConfig     bool                    `json:"purgeConfig"`
	PurgePiPackage  bool                    `json:"purgePiPackage"`
	PurgeBinary     bool                    `json:"purgeBinary"`
	PurgeAll        bool                    `json:"purgeAll"`
	ResolvedTargets UninstallJournalTargets `json:"resolvedTargets"`
}

// UninstallJournalStep persists checkpoint state for one step inside UninstallJournal.
type UninstallJournalStep struct {
	ID                      string   `json:"id"`
	Phase                   string   `json:"phase"`
	Target                  string   `json:"target"`
	Status                  string   `json:"status"` // "pending"|"in_progress"|"done"|"skipped"|"partial_foreign_preserved"|"blocked_by_prior_failure"|"manual_required"|"failed"
	Message                 string   `json:"message,omitempty"`
	RestoredBackup          bool     `json:"restoredBackup"`
	AffectedPaths           []string `json:"affectedPaths"`
	PreservedPaths          []string `json:"preservedPaths,omitempty"`
	BinaryDeleteAttempted   bool     `json:"binaryDeleteAttempted,omitempty"`
	BinaryRemoved           bool     `json:"binaryRemoved,omitempty"`
	PiRestoreAction         string   `json:"piRestoreAction,omitempty"`
	ExpectedRestoredSources []string `json:"expectedRestoredSources"`
	ShutdownRequestID       string   `json:"shutdownRequestId,omitempty"`
	DaemonInstanceID        string   `json:"daemonInstanceId,omitempty"`
	DaemonInstancePID       int      `json:"daemonInstancePid,omitempty"`
	UnresolvedFlushFailure  bool     `json:"unresolvedFlushFailure"`
	UpdatedAtUnix           int64    `json:"updatedAtUnix"`
}

// UninstallJournal is the persisted resumable checkpoint file under <DataDir>/uninstall-journal.json.
type UninstallJournal struct {
	SchemaVersion int                     `json:"schemaVersion"`
	RunID         string                  `json:"runId"`
	StartedAtUnix int64                   `json:"startedAtUnix"`
	UpdatedAtUnix int64                   `json:"updatedAtUnix"`
	Request       UninstallJournalRequest `json:"request"`
	Steps         []UninstallJournalStep  `json:"steps"`
}

// UninstallPlan is the read-only uninstall preview contract.
type UninstallPlan struct {
	OK                   bool                     `json:"ok"`
	HasUnfinishedJournal bool                     `json:"hasUnfinishedJournal"`
	RequiresConfirmPurge bool                     `json:"requiresConfirmPurge"`
	JournalSummary       *UninstallJournal        `json:"journalSummary,omitempty"`
	BlockingReasons      []string                 `json:"blockingReasons"`
	Dependencies         []HostDependencySnapshot `json:"dependencies"`
	Steps                []UninstallStepPlan      `json:"steps"`
	ManualFollowups      []string                 `json:"manualFollowups"`
}

// UninstallReport is the headless uninstall execution contract.
type UninstallReport struct {
	OK                   bool                  `json:"ok"`
	ErrorCode            string                `json:"errorCode,omitempty"`
	Error                string                `json:"error,omitempty"`
	RunID                string                `json:"runId"`
	Resumed              bool                  `json:"resumed"`
	JournalPath          string                `json:"journalPath,omitempty"`
	ManualActionRequired bool                  `json:"manualActionRequired"`
	Steps                []UninstallStepResult `json:"steps"`
	ManualFollowups      []string              `json:"manualFollowups"`
}

// UpdateCheck summarizes read-only cached update status exposed by agent-hud doctor.
type UpdateCheck struct {
	Mode            string `json:"mode"`
	Offline         bool   `json:"offline"`
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	LastCheckUnix   int64  `json:"lastCheckUnix"`
	NextAllowedUnix int64  `json:"nextAllowedUnix"`
	LastAction      string `json:"lastAction,omitempty"`
	LastReason      string `json:"lastReason,omitempty"`
	LastError       string `json:"lastError,omitempty"`
}

// PostApplyAction records one conservative post-apply reconciliation step executed by the new binary.
type PostApplyAction struct {
	ID      string `json:"id"` // "windows.old_cleanup"|"path.symlink"|"pi.package"|"host.<h>.skill"|"daemon.recycle"|"post_apply.exec"
	Target  string `json:"target,omitempty"`
	Status  string `json:"status"` // "fixed"|"skipped"|"failed"
	Message string `json:"message,omitempty"`
}

// UpdateRequest configures one invocation of agent-hud update.
type UpdateRequest struct {
	Check               bool
	Force               bool
	Background          bool
	PostApply           bool
	FromVersion         string
	ExpectedVersion     string
	ExpectedSHA256      string
	HostID              string
	Offline             bool
	ConfigPath          string
	IsCLIExplicitConfig bool
	CWD                 string
	Env                 map[string]string
}

// UpdateReport is the redacted structured contract emitted by agent-hud update --json.
type UpdateReport struct {
	OK                 bool              `json:"ok"`
	Offline            bool              `json:"offline"`
	Mode               string            `json:"mode"`
	Action             string            `json:"action"` // "updated"|"up_to_date"|"update_available"|"post_applied"|"skipped"|"failed"
	Reason             string            `json:"reason,omitempty"`
	ErrorCode          string            `json:"errorCode,omitempty"`
	Error              string            `json:"error,omitempty"`
	CurrentVersion     string            `json:"currentVersion"`
	PreviousVersion    string            `json:"previousVersion,omitempty"`
	LatestVersion      string            `json:"latestVersion,omitempty"`
	UpdateAvailable    bool              `json:"updateAvailable"`
	BinaryPath         string            `json:"binaryPath,omitempty"`
	DownloadSource     string            `json:"downloadSource,omitempty"` // "official"|"mirror"
	NextAllowedUnix    int64             `json:"nextAllowedUnix"`
	PostApplyActions   []PostApplyAction `json:"postApplyActions"`
	PostCommitWarnings []string          `json:"-"`
}

// UpdateUseCase orchestrates official-anchored self-update checks, verified downloads, atomic commits, and post-apply reconciliation.
type UpdateUseCase interface {
	Update(ctx context.Context, req UpdateRequest) (UpdateReport, int, error)
}

// UninstallUseCase implements read-only uninstall planning and recoverable two-phase uninstall execution.
type UninstallUseCase interface {
	Plan(ctx context.Context, req UninstallRequest) (UninstallPlan, error)
	Apply(ctx context.Context, req UninstallRequest) (UninstallReport, int, error)
}
