package port

import (
	"context"
	"errors"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
)

// ErrStagedCommitConflict reports that a conditional staged cache commit lost a race under the entry lock.
var ErrStagedCommitConflict = errors.New("cache: staged commit conflict")

// Translator is the outbound localization port shared cleanly with the layout domain.
type Translator = layout.Translator

// HostNormalizer translates host-specific stdin JSON and terminal width into CanonicalState.
type HostNormalizer interface {
	ID() string
	DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int
	Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error)
}

// DisklessNormalizer is an optional non-breaking extension of HostNormalizer that normalizes
// strictly from in-memory stdin/env without performing any disk reads.
type DisklessNormalizer interface {
	HostNormalizer
	NormalizeDiskless(rawStdin []byte, env map[string]string) (hud.CanonicalState, error)
}

// MemoryOnlyTranslator is an optional non-breaking extension of Translator returning a lock-free
// in-memory Translator view safe for latency-sensitive fallback rendering.
type MemoryOnlyTranslator interface {
	MemoryOnlyView() Translator
}

// SnapshotCWDVerifier is an optional non-breaking extension of SessionSnapshotStore that verifies
// a caller's absolute working directory against a snapshot's HMAC-SHA256 CWDDigest in constant time.
type SnapshotCWDVerifier interface {
	VerifyCWDDigest(absCWD, digest string) bool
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

// ConfigSnapshotLoader is an optional non-breaking extension of ConfigStore that computes both
// effective Profile and pure-disk config domain digest from the exact same file snapshot.
type ConfigSnapshotLoader interface {
	LoadEffectiveWithDigest(cwd, overridePath string) (prof config.Profile, warnings []config.SecurityWarning, domainKey string, fileHash string, digestValid bool, err error)
}

// CacheStore provides atomic local file caching with permission hygiene and pruning.
type CacheStore interface {
	Read(bucket, key string) ([]byte, time.Time, bool)
	WriteAtomic(bucket, key string, data []byte) error
	PruneOlderThan(maxAge time.Duration) error
}

// LockedCacheStore is an optional non-breaking extension of CacheStore providing
// cross-instance/cross-process per-entry mutual exclusion with a scoped entry handle.
type LockedCacheStore interface {
	CacheStore
	WithEntryLock(bucket, key string, fn func(locked CacheStore) error) error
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

// CacheScopedCollector is an optional extension of Collector allowing callers (such as
// PrepareRender staging or read-only Inspect) to inject a request-scoped CacheStore view.
type CacheScopedCollector interface {
	Collector
	WithCacheStore(store CacheStore) Collector
}

// ChangeSignatureStatus classifies the outcome of a fast collector change probe.
type ChangeSignatureStatus int

const (
	ChangeSigAbsent ChangeSignatureStatus = iota
	ChangeSigValid
	ChangeSigInvalidate
	ChangeSigUncacheable
)

// ChangeSignatureResult carries a fast probe's invalidation status and opaque signature token.
type ChangeSignatureResult struct {
	Status    ChangeSignatureStatus
	Signature string
}

// ChangeSignatureCollector is an optional extension of Collector providing a fast change probe
// that can bypass stale SWR windows or force mandatory invalidation (e.g. non-empty -journal).
type ChangeSignatureCollector interface {
	ChangeSignature(ctx context.Context, state *hud.CanonicalState) ChangeSignatureResult
}

// DomainKeyCollector is an optional extension of Collector supplying a domain-specific SWR cache
// key (e.g. Agy conversation DB scoped by convRoot + convID rather than workspace CWD).
type DomainKeyCollector interface {
	SWRDomainKey(state *hud.CanonicalState) string
}

// BoundedReadResult reports the outcome and exact IO/allocation accounting of a bounded cache read.
type BoundedReadResult struct {
	Data       []byte
	ModTime    time.Time
	BytesRead  int64
	AllocBytes int64
	Found      bool
	Oversized  bool
}

// BoundedCacheStore is an optional extension of CacheStore enforcing a pre-allocation hard byte
// limit with exact BytesRead and AllocBytes accounting.
type BoundedCacheStore interface {
	CacheStore
	ReadBounded(bucket, key string, maxBytes int64) BoundedReadResult
}

// ScopedBudgetCollector is an optional extension of Collector binding a shared request-level
// OperationBudget to ctx so ChangeSignature probes and subsequent Collect calls share one budget.
type ScopedBudgetCollector interface {
	WithOperationBudget(ctx context.Context) context.Context
}

// AgyConvRootResolver resolves the canonical Antigravity CLI conversations directory from env.
type AgyConvRootResolver func(env map[string]string) (canonicalConvRoot string, ok bool)

// SnapshotAgyConvRootVerifier verifies a snapshot's domain-separated HMAC AgyConvRootDigest
// in strictly read-only mode (never creating .hmac.key).
type SnapshotAgyConvRootVerifier interface {
	VerifyAgyConvRootDigest(canonicalConvRoot, digest string) bool
}

// RolloutContinuityCheck carries a snapshot's exact full-prefix SHA-256 continuity anchor.
type RolloutContinuityCheck struct {
	ExpectedOffset        int64
	ExpectedFullPrefixSHA string
}

// RolloutContinuityVerifier verifies full-prefix SHA-256 continuity and reads the live rollout
// measurement from the exact same open file descriptor to eliminate TOCTOU races.
type RolloutContinuityVerifier interface {
	CollectWithContinuityCheck(ctx context.Context, state *hud.CanonicalState, check RolloutContinuityCheck) (CollectStatus, bool, error)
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

// SnapshotPrivacyPolicy persists explicit v1 privacy/config provenance on SessionSnapshot.
// Inner fields intentionally omit `omitempty` so false booleans are always written explicitly
// and included in 5s dedupe content hashing.
type SnapshotPrivacyPolicy struct {
	Version                 int    `json:"version"`
	AgyLocalDbDenied        *bool  `json:"agyLocalDbDenied"`
	ExplicitConfigUsed      *bool  `json:"explicitConfigUsed"`
	WorkspaceConfigMayApply *bool  `json:"workspaceConfigMayApply"`
	AgyConvRootDigest       string `json:"agyConvRootDigest"`
}

// IsCompleteV1 reports whether p is a structurally complete v1 policy with all three required boolean flags present.
func (p *SnapshotPrivacyPolicy) IsCompleteV1() bool {
	return p != nil &&
		p.Version == 1 &&
		p.AgyLocalDbDenied != nil &&
		p.ExplicitConfigUsed != nil &&
		p.WorkspaceConfigMayApply != nil
}

// SessionSnapshot stores a persisted render snapshot for agent-hud inspect.
type SessionSnapshot struct {
	SchemaVersion          int                    `json:"schemaVersion"`
	CapturedAtUnix         int64                  `json:"capturedAtUnix"`
	HostID                 string                 `json:"hostId"`
	SessionID              string                 `json:"sessionId"`
	CWD                    string                 `json:"cwd,omitempty"`
	CWDDigest              string                 `json:"cwdDigest,omitempty"`
	CWDWasRedacted         bool                   `json:"cwdWasRedacted,omitempty"`
	TranscriptPathRedacted bool                   `json:"transcriptPathRedacted,omitempty"`
	NoWorkspace            bool                   `json:"noWorkspace,omitempty"`
	PrivacyPolicy          *SnapshotPrivacyPolicy `json:"privacyPolicy,omitempty"`
	AgyConvRoot            string                 `json:"-"` // ephemeral in-memory canonical convRoot; HMAC-signed ONLY inside SaveIfChanged under L2
	State                  hud.CanonicalState     `json:"state"`
}

// SessionSnapshotStore persists and retrieves recent render snapshots.
type SessionSnapshotStore interface {
	SaveIfChanged(snap SessionSnapshot, now time.Time) error
	LoadLatest(hostFilter, sessionID string) (SessionSnapshot, bool)
	List(now time.Time) []SessionSnapshot
}

// HostWireStatus summarizes the current statusLine wiring state of a host settings file.
type HostWireStatus struct {
	Host             string `json:"host"`
	Detected         bool   `json:"detected"`
	SettingsPath     string `json:"settingsPath"`
	Wired            bool   `json:"wired"`
	ForeignOwner     bool   `json:"foreignOwner"`
	Ownership        string `json:"ownership,omitempty"`
	HooksWired       bool   `json:"hooksWired"`
	HooksPath        string `json:"hooksPath,omitempty"`
	SkillPath        string `json:"skillPath,omitempty"`
	SkillStatus      string `json:"skillStatus,omitempty"`
	SkillError       string `json:"skillError,omitempty"`
	WireStatePresent bool   `json:"wireStatePresent"`
	WireStateDrift   bool   `json:"wireStateDrift"`
	WireStateError   string `json:"-"`
	Command          string `json:"command,omitempty"`
	BackupExists     bool   `json:"backupExists"`
	StatusMessage    string `json:"statusMessage,omitempty"`
	ConflictDigest   string `json:"-"`
}

// DaemonProber performs read-only companion daemon health probes without starting a daemon.
type DaemonProber interface {
	Probe(ctx context.Context) (DaemonCheck, error)
}

// DaemonShutdownResult describes the outcome of a daemon shutdown check or unconditional uninstall shutdown.
type DaemonShutdownResult struct {
	Action        string `json:"action"` // "shutdown" | "removed_stale_socket" | "not_running" | "skipped" | "failed"
	RunningBefore bool   `json:"runningBefore"`
	DaemonVersion string `json:"daemonVersion,omitempty"`
	PID           int    `json:"pid,omitempty"`
	Method        string `json:"method,omitempty"` // "ipc_shutdown" | "verified_pid" | "stale_socket" | ""
	Reason        string `json:"reason,omitempty"`
	RequestID     string `json:"requestId,omitempty"`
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
	HostID               string `json:"hostId"`
	SessionID            string `json:"sessionId"`
	Event                string `json:"event"`
	TimestampUnixMs      int64  `json:"timestampUnixMs"`
	IdentifiersSanitized bool   `json:"-"`
	ToolID               string `json:"toolId,omitempty"`
	ToolName             string `json:"toolName,omitempty"`
	Target               string `json:"target,omitempty"`
	Category             string `json:"category,omitempty"` // "tool" | "mcp" | "agent"
	IsMCP                bool   `json:"isMcp,omitempty"`
	HasError             bool   `json:"hasError,omitempty"`
	AgentID              string `json:"agentId,omitempty"`
	AgentRole            string `json:"agentRole,omitempty"`
	FullyIdle            *bool  `json:"fullyIdle,omitempty"`
	CWD                  string `json:"cwd,omitempty"`
	TranscriptPath       string `json:"transcriptPath,omitempty"`
	ModelName            string `json:"modelName,omitempty"`
	InvocationNum        *int   `json:"invocationNum,omitempty"`
	InitialNumSteps      *int   `json:"initialNumSteps,omitempty"`
	StepIdx              *int   `json:"stepIdx,omitempty"`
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
	SchemaVersion        int                    `json:"schemaVersion"`
	SanitizationVersion  int                    `json:"sanitizationVersion,omitempty"`
	HostID               string                 `json:"hostId"`
	SessionID            string                 `json:"sessionId"`
	UpdatedAtUnixMs      int64                  `json:"updatedAtUnixMs"`
	ActiveTools          []hud.ToolChip         `json:"activeTools,omitempty"`
	ActiveAgents         []HookActiveAgent      `json:"activeAgents,omitempty"`
	CompletedEvents      []HookCompletedRecord  `json:"completedEvents,omitempty"`
	Tombstones           map[string]int64       `json:"tombstones,omitempty"`
	PendingConfirm       bool                   `json:"pendingConfirm,omitempty"`
	PendingConfirmAt     int64                  `json:"pendingConfirmAtUnixMs,omitempty"`
	ToolsCompleted       int                    `json:"toolsCompleted,omitempty"`
	MCPCompleted         int                    `json:"mcpCompleted,omitempty"`
	MCPErrors            int                    `json:"mcpErrors,omitempty"`
	AgentsCompleted      int                    `json:"agentsCompleted,omitempty"`
	Invocations          []HookInvocationWindow `json:"invocations,omitempty"`
	MatchedHighWatermark int                    `json:"matchedHighWatermark"`
	HasMatchedWatermark  bool                   `json:"hasMatchedWatermark,omitempty"`
	MatchedOutOfOrder    []int                  `json:"matchedOutOfOrder,omitempty"`
	MatchedOutTokens     int64                  `json:"matchedOutTokens,omitempty"`
	MatchedGenMs         int64                  `json:"matchedGenMs,omitempty"`
	MatchedCount         int                    `json:"matchedCount,omitempty"`
}

// HookInvocationWindow tracks an Agy PreInvocation/PostInvocation time & step window.
type HookInvocationWindow struct {
	InvocationNum   int   `json:"invocationNum"`
	InitialNumSteps int   `json:"initialNumSteps"`
	StartedAtMs     int64 `json:"startedAtMs,omitempty"`
	EndedAtMs       int64 `json:"endedAtMs,omitempty"`
	HasError        bool  `json:"hasError,omitempty"`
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

// PricingCatalogStore persists and loads the local compact pricing catalog.
type PricingCatalogStore interface {
	Load() (pricing.Catalog, bool)
	Save(cat pricing.Catalog) error
	IsStale(now time.Time, refreshHours int) bool
}

// PricingCatalogFetcher fetches the merged public pricing catalog over HTTPS.
type PricingCatalogFetcher interface {
	Fetch(ctx context.Context) (pricing.Catalog, error)
}

// LedgerOutboxEntry is a persisted causal FIFO outbox commit record inside CostState.
type LedgerOutboxEntry struct {
	CommitID                   string                         `json:"commitId"`
	PrevCommitID               string                         `json:"prevCommitId,omitempty"`
	SessionID                  string                         `json:"sessionId"`
	UTCDay                     string                         `json:"utcDay"`
	TotalNano                  int64                          `json:"totalNano"`
	TrustTier                  int                            `json:"trustTier"`
	SourceGen                  uint64                         `json:"sourceGen"`
	ConfigDomainKey            string                         `json:"configDomainKey,omitempty"`
	ConfigFileHash             string                         `json:"configFileHash,omitempty"`
	PrevConfigFileHash         string                         `json:"prevConfigFileHash,omitempty"`
	ConfigSeq                  uint64                         `json:"configSeq,omitempty"`
	BoundChannelHost           string                         `json:"boundChannelHost,omitempty"`
	RecoveryBaselineVersion    int                            `json:"recoveryBaselineVersion,omitempty"`
	LockedUsage                map[string]hud.ModelTokenUsage `json:"lockedUsage,omitempty"`
	HasAuthoritativeModelUsage bool                           `json:"hasAuthoritativeModelUsage,omitempty"`
	HasLockedBaselineNano      bool                           `json:"hasLockedBaselineNano,omitempty"`
	LockedBaselineNano         int64                          `json:"lockedBaselineNano,omitempty"`
	PricingPolicyHash          string                         `json:"pricingPolicyHash,omitempty"`
	StateRevision              uint64                         `json:"stateRevision,omitempty"`
	LastLeafEntryID            string                         `json:"lastLeafEntryId,omitempty"`
	LastBranchDepth            int                            `json:"lastBranchDepth,omitempty"`
	LastBranchPathHash         string                         `json:"lastBranchPathHash,omitempty"`
	PiUsageAccountingVersion   int                            `json:"piUsageAccountingVersion,omitempty"`
	CreatedAtUnix              int64                          `json:"createdAtUnix"`
	ForceFlush                 bool                           `json:"forceFlush,omitempty"`
}

// CostState persists per-session 10-dimensional pricing watermarks, source generation,
// Pi branch ancestry revision, bound gateway channel, and causal ledger outbox.
type CostState struct {
	SchemaVersion              int                            `json:"schemaVersion"`
	SanitizationVersion        int                            `json:"sanitizationVersion,omitempty"`
	CausalProtocolVersion      int                            `json:"causalProtocolVersion,omitempty"`
	HostID                     string                         `json:"hostId"`
	SessionID                  string                         `json:"sessionId"`
	SourceGen                  uint64                         `json:"sourceGen"`
	StateRevision              uint64                         `json:"stateRevision,omitempty"`
	LastLeafEntryID            string                         `json:"lastLeafEntryId,omitempty"`
	LastBranchDepth            int                            `json:"lastBranchDepth,omitempty"`
	LastBranchPathHash         string                         `json:"lastBranchPathHash,omitempty"`
	BoundChannelHost           string                         `json:"boundChannelHost,omitempty"`
	ConfigDomainKey            string                         `json:"configDomainKey,omitempty"`
	ConfigFileHash             string                         `json:"configFileHash,omitempty"`
	PricingPolicyHash          string                         `json:"pricingPolicyHash,omitempty"`
	ConfigSeq                  uint64                         `json:"configSeq,omitempty"`
	LockedUsage                map[string]hud.ModelTokenUsage `json:"lockedUsage,omitempty"`
	HasAuthoritativeModelUsage bool                           `json:"hasAuthoritativeModelUsage,omitempty"`
	HasLockedBaselineNano      bool                           `json:"hasLockedBaselineNano,omitempty"`
	LockedBaselineNano         int64                          `json:"lockedBaselineNano,omitempty"`
	LegacyFloorPending         bool                           `json:"legacyFloorPending,omitempty"`
	AccumulatedNano            int64                          `json:"accumulatedNano"`
	HasUnknownModel            bool                           `json:"hasUnknownModel,omitempty"`
	LastPricingSource          string                         `json:"lastPricingSource,omitempty"`
	LastTrustTier              int                            `json:"lastTrustTier,omitempty"`
	LastOutboxCommitID         string                         `json:"lastOutboxCommitId,omitempty"`
	PendingLedgerCommits       []LedgerOutboxEntry            `json:"pendingLedgerCommits,omitempty"`
	PiUsageAccountingVersion   int                            `json:"piUsageAccountingVersion,omitempty"`
	UpdatedAtUnix              int64                          `json:"updatedAtUnix"`
}

// CostStateBaseline captures the fixed 6-field optimistic CAS baseline plus ABA ledger guard.
type CostStateBaseline struct {
	HasDisk                bool
	StateRevision          uint64
	SourceGen              uint64
	LastLeafEntryID        string
	LastOutboxCommitID     string
	ConfigSeq              uint64
	ExpectedLedgerCommitID string
}

// CostStateStore persists and maintains per-session CostState files with outbox protection.
type CostStateStore interface {
	Load(hostID, sessionID string) (CostState, bool)
	Save(state CostState, now time.Time) error
	AppendOutbox(hostID, sessionID string, entry LedgerOutboxEntry, now time.Time) error
	AckOutbox(hostID, sessionID string, ackedCommitIDs []string, now time.Time) error
	Prune(now time.Time) error
}

// ConditionalCostStateStore is an optional non-breaking extension of CostStateStore supporting
// in-lock baseline CAS writes and ABA ledger watermark validation.
type ConditionalCostStateStore interface {
	CostStateStore
	SaveIfBaselineMatches(expected CostStateBaseline, next CostState, now time.Time) (saved bool, conflict bool, latest CostState, err error)
}

// PricingPolicyVerifier re-verifies the current on-disk configuration digest under the ledger lock.
type PricingPolicyVerifier interface {
	VerifyCurrentFileHash(configDomainKey string) (fileHash string, valid bool)
}

// SyncState tracks per-target/per-scope sync cooldown, backoff, and last status metadata.
type SyncState struct {
	SchemaVersion    int    `json:"schemaVersion"`
	Target           string `json:"target"`
	ScopeKey         string `json:"scopeKey,omitempty"`
	LastSuccessUnix  int64  `json:"lastSuccessUnix,omitempty"`
	LastAttemptUnix  int64  `json:"lastAttemptUnix,omitempty"`
	NextAllowedUnix  int64  `json:"nextAllowedUnix,omitempty"`
	FailureCount     int    `json:"failureCount,omitempty"`
	LastStatus       string `json:"lastStatus,omitempty"`
	LastReason       string `json:"lastReason,omitempty"`
	LastError        string `json:"lastError,omitempty"`
	LastModels       int    `json:"lastModels,omitempty"`
	LastBuckets      int    `json:"lastBuckets,omitempty"`
	LastSource       string `json:"lastSource,omitempty"`
	LastObservedUnix int64  `json:"lastObservedUnix,omitempty"`
}

// SyncStateStore manages kernel-flock singleflight locks and sync cooldown/backoff state files.
type SyncStateStore interface {
	TryLock(lockName string) (unlock func(), acquired bool, err error)
	LoadState(stateKey string) (SyncState, bool)
	LoadStateChecked(stateKey string) (SyncState, bool, error)
	SaveState(stateKey string, state SyncState) error
}

// QuotaFetchResult carries the redacted result of an authoritative Agy quota fetch.
type QuotaFetchResult struct {
	ScopeKey       string
	ScopeLabel     string
	Buckets        []hud.QuotaBucket
	ObservedAtUnix int64
	Reason         string
}

// QuotaUsageFetcher queries the host CLI for authoritative subscription quota usage.
type QuotaUsageFetcher interface {
	IsInstalled() bool
	FetchAgyQuota(ctx context.Context, expectedScope string, now time.Time) (QuotaFetchResult, error)
}

// BackgroundSyncRequest describes a non-blocking detached sync invocation.
type BackgroundSyncRequest struct {
	Target              string // "quota" | "pricing" (never "all")
	Scope               string // opaque token like "agy-<12hex>" or ""
	ConfigPath          string
	IsCLIExplicitConfig bool
	CWD                 string
	NoWorkspace         bool
	HostID              string
}

// BackgroundSyncTrigger spawns a detached one-shot agent-hud sync process without blocking render.
type BackgroundSyncTrigger interface {
	Trigger(req BackgroundSyncRequest) error
}

// AsyncCommitQueue serializes non-blocking post-render persistence work under service lifecycle ctx.
type AsyncCommitQueue interface {
	Enqueue(key string, fn func(ctx context.Context)) bool
	FlushContext(ctx context.Context) error
}

// StagingCacheStore isolates read-through writes in memory until explicitly committed.
type StagingCacheStore interface {
	CacheStore
	Commit(ctx context.Context) error
	StagedCount() int
}

// ConditionalStagingCacheStore is an optional non-breaking extension of StagingCacheStore
// that preserves read-your-writes in memory while deferring final verification and atomic
// persistence to Commit time.
type ConditionalStagingCacheStore interface {
	StagingCacheStore
	StageConditional(bucket, key string, previewBytes []byte, commitFn func(ctx context.Context) error)
}

// ReadOnlyCacheStore wraps a CacheStore with strict zero-disk-write guarantees.
type ReadOnlyCacheStore interface {
	CacheStore
	IsReadOnly() bool
}

// ArbitratedQuotaSnapshotStore is an optional non-breaking extension of QuotaSnapshotStore
// providing lossless set-union arbitration and v2 state inspection.
type ArbitratedQuotaSnapshotStore interface {
	QuotaSnapshotStore
	SaveArbitrated(scopeKey string, obs []hud.QuotaObservation, now time.Time) ([]hud.QuotaBucket, error)
	LoadArbitratedState(scopeKey string, now time.Time) (map[string]hud.QuotaBucketState, bool)
}

// LedgerOutboxCommit is a single causal fixed-point nanoUSD ledger mutation.
type LedgerOutboxCommit struct {
	CommitID                   string
	PrevCommitID               string
	SessionID                  string
	UTCDay                     string
	TotalNano                  int64
	TrustTier                  int
	SourceGen                  uint64
	ConfigDomainKey            string
	ConfigFileHash             string
	PrevConfigFileHash         string
	ConfigSeq                  uint64
	BoundChannelHost           string
	RecoveryBaselineVersion    int
	LockedUsage                map[string]hud.ModelTokenUsage
	HasAuthoritativeModelUsage bool
	HasLockedBaselineNano      bool
	LockedBaselineNano         int64
	PricingPolicyHash          string
	StateRevision              uint64
	LastLeafEntryID            string
	LastBranchDepth            int
	LastBranchPathHash         string
	PiUsageAccountingVersion   int
	ForceFlush                 bool
}

// LedgerSessionWatermark exposes a read-only active or archived session recovery baseline from CostLedger.
type LedgerSessionWatermark struct {
	Exists                     bool
	Archived                   bool
	TotalNano                  int64
	TrustTier                  int
	SourceGen                  uint64
	ConfigDomainKey            string
	ConfigSeq                  uint64
	LastAppliedConfigHash      string
	BoundChannelHost           string
	LastAppliedCommitID        string
	RecoveryBaselineVersion    int
	LockedUsage                map[string]hud.ModelTokenUsage
	HasAuthoritativeModelUsage bool
	HasLockedBaselineNano      bool
	LockedBaselineNano         int64
	PricingPolicyHash          string
	StateRevision              uint64
	LastLeafEntryID            string
	LastBranchDepth            int
	LastBranchPathHash         string
	PiUsageAccountingVersion   int
}

// LedgerSessionReader is an optional non-breaking read-only extension of LedgerStore returning
// per-session active/archived watermarks and explicit read errors without modifying disk.
type LedgerSessionReader interface {
	LookupSessionWatermark(ledgerSessionID string) (LedgerSessionWatermark, bool, error)
}

// VersionedLedgerStore is an optional non-breaking extension of LedgerStore supporting
// fixed-point nanoUSD reversible v2 accounting, causal outbox batches, and lock-free flushes.
type VersionedLedgerStore interface {
	LedgerStore
	SetPolicyVerifier(v PricingPolicyVerifier)
	ApplyOutboxBatch(commits []LedgerOutboxCommit, now time.Time) (ackedIDs []string, todayUSD, weekUSD float64, err error)
	RecordSessionCost(commit LedgerOutboxCommit, now time.Time) (todayUSD, weekUSD float64, err error)
	PreviewSessionCost(commit LedgerOutboxCommit, now time.Time) (todayUSD, weekUSD float64)
	FlushWithContext(ctx context.Context, now time.Time) error
}

// InvocationMatchCandidate represents a single unambiguously matched Agy invocation speed sample.
type InvocationMatchCandidate struct {
	InvocationNum  int
	OutputTokens   int64
	EffectiveGenMs int64
	SpanMs         int64
	CompletedAtMs  int64
}

// InvocationMatchHookStore is an optional non-breaking extension of HookEventStore providing
// lock-guarded ordered Agy invocation matching with permanent-gap sealing.
type InvocationMatchHookStore interface {
	HookEventStore
	CommitMatchedInvocations(hostID, sessionID string, candidates []InvocationMatchCandidate, latestObservedInvNum int, now time.Time) (HookSessionState, error)
}

// PathInstallOptions configures managed PATH installation.
type PathInstallOptions struct {
	NoModifyPath bool
}

// PathUninstallOptions passes caller-held exclusive locks and frozen PATH metadata during uninstall.
type PathUninstallOptions struct {
	DataLease              DataExclusiveLease
	FrozenPath             *FrozenPathManifest
	FrozenStableBinaryPath string
}

// PathConfigurator manages cross-platform user-level PATH integration, symlink repair, and reversible cleanup.
type PathConfigurator interface {
	InspectPath(env map[string]string) PathConfigReport
	InstallPath(ctx context.Context, env map[string]string, opts PathInstallOptions) (PathConfigReport, error)
	RepairManagedSymlinkIfOwned(ctx context.Context, env map[string]string) (PathConfigReport, error)
	RepairManagedSymlinkForUpdate(ctx context.Context, env map[string]string, expected ExpectedBinaryIdentity) (PathConfigReport, error)
	UninstallPath(ctx context.Context, env map[string]string) (PathConfigReport, error)
	UninstallPathForUninstall(env map[string]string, opts PathUninstallOptions) (PathConfigReport, error)
	SnapshotManagedPath(env map[string]string) (*FrozenPathManifest, bool, error)
}

// BinaryInspector inspects current/stable binary location, PATH shadowing, and shell guidance without writing to disk.
type BinaryInspector interface {
	InspectBinary(version string, env map[string]string) BinaryStatus
}

// BinaryCommitRequest configures a 5-lock atomic commit of a verified staged update binary.
type BinaryCommitRequest struct {
	AttemptID         string
	StagedArchivePath string
	StagedPath        string
	ExpectedSHA256    string
	TargetVersion     string
	Env               map[string]string
	AcquireUpdateLock func() (unlock func(), acquired bool, err error)
	VerifyAttempt     func() (bool, error)
	OnCommitted       func() error
}

// BinaryCommitResult reports the outcome of CommitStagedBinary.
type BinaryCommitResult struct {
	Action          string // "updated"|"up_to_date"|"skipped"|"failed"
	Reason          string
	PreviousVersion string
	StablePath      string
	CommittedSHA256 string
	CleanupErr      error
	StateSaveErr    error
}

// BinaryInstaller installs/updates the managed stable binary and manages data-domain shared lifecycle leases.
type BinaryInstaller interface {
	BinaryInspector
	InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error)
	AcquireDataSharedLock(env map[string]string) (func(), error)
	CleanupStaleOldBinaries(env map[string]string) ([]string, error)
	CheckUpdateEligibility(env map[string]string) (reason string, ok bool)
	CommitStagedBinary(ctx context.Context, req BinaryCommitRequest) (BinaryCommitResult, error)
}

// DataExclusiveLease represents an active OS-kernel exclusive lock over <DataDir>/lifecycle-data.flock.
type DataExclusiveLease interface {
	Release()
	DataDir() string
}

// CacheLeaseAcquirer acquires a non-blocking shared lifecycle lock over <CacheDir>/lifecycle-cache.flock.
type CacheLeaseAcquirer interface {
	TryAcquireCacheSharedLease() (unlock func(), acquired bool, err error)
}

// PersistenceErrorRecorder tracks bounded service-lifetime persistence failures for daemon shutdown verification.
type PersistenceErrorRecorder interface {
	RecordPersistenceError(stage string, err error)
	SnapshotErrors() []string
	HasErrors() bool
}

// ConfigPatchStore is an optional non-breaking extension of ConfigStore supporting atomic combined patches.
type ConfigPatchStore interface {
	ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)
	HasUndo(targetProject bool, cwd string) bool
	LoadRawSparse(targetProject bool, cwd string) (map[string]any, error)
}

// WireStateInfo summarizes persisted host wiring ownership, skill state, and drift diagnostics.
type WireStateInfo struct {
	Present         bool   `json:"present"`
	Drift           bool   `json:"drift"`
	HooksInstalled  bool   `json:"hooksInstalled"`
	SkillManaged    bool   `json:"skillManaged"`
	SkillOptOut     bool   `json:"skillOptOut"`
	BinaryPath      string `json:"binaryPath,omitempty"`
	SettingsPath    string `json:"settingsPath,omitempty"`
	StatusLineCmd   string `json:"statusLineCmd,omitempty"`
	HooksPath       string `json:"hooksPath,omitempty"`
	PiPackageSource string `json:"piPackageSource,omitempty"`
	SkillPath       string `json:"skillPath,omitempty"`
	SkillSHA256     string `json:"skillSha256,omitempty"`
	SkillLastStatus string `json:"skillLastStatus,omitempty"`
	SkillLastError  string `json:"skillLastError,omitempty"`
	WiredAtUnix     int64  `json:"wiredAtUnix,omitempty"`
}

// SkillSyncResult describes the outcome of synchronizing a host's managed SKILL.md copy.
type SkillSyncResult struct {
	Host    string `json:"host"`
	Path    string `json:"path,omitempty"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
	Updated bool   `json:"updated"`
}

// HostUninstallOptions passes caller-held exclusive data lease and frozen targets into host unwiring.
type HostUninstallOptions struct {
	DataLease               DataExclusiveLease
	FrozenTargets           *UninstallJournalTargets
	PiRestoreAction         string
	ExpectedRestoredDigests []string
	DeferBackupRemoval      bool
}

// HostUninstallResult records the outcome of uninstall-mode host unwiring.
type HostUninstallResult struct {
	Host                  string   `json:"host"`
	Status                string   `json:"status"` // "done"|"skipped"|"partial_foreign_preserved"|"failed"
	SettingsPath          string   `json:"settingsPath,omitempty"`
	Message               string   `json:"message,omitempty"`
	RestoredBackup        bool     `json:"restoredBackup"`
	PreservedForeignSlots []string `json:"preservedForeignSlots"`
	RemovedArtifacts      []string `json:"removedArtifacts"`
	RemainingBackups      []string `json:"remainingBackups"`
	AffectedPaths         []string `json:"affectedPaths"`
}

// UninstallHostStore extends host settings inspection and unwiring for recoverable uninstall and skill repair.
type UninstallHostStore interface {
	InspectHostDependencies(host string) (HostDependencySnapshot, error)
	InspectWireState(host string) (WireStateInfo, error)
	UnwireForUninstall(host string, opts HostUninstallOptions) (HostUninstallResult, error)
	FinalizeHostUninstall(host string, lease DataExclusiveLease) error
	EnsureManagedSkillOnly(host string) (SkillSyncResult, error)
}

// DaemonTargetInfo identifies a probed daemon instance before sending an uninstall shutdown IPC request.
type DaemonTargetInfo struct {
	Running        bool   `json:"running"`
	Stale          bool   `json:"stale"`
	PID            int    `json:"pid,omitempty"`
	InstanceID     string `json:"instanceId,omitempty"`
	Version        string `json:"version,omitempty"`
	HasShutdownCap bool   `json:"hasShutdownCap"`
	CacheDirHash   string `json:"-"`
}

// DaemonShutdownReceipt is the atomic per-request flush receipt written by daemon.Server before releasing locks.
type DaemonShutdownReceipt struct {
	InstanceID        string   `json:"instanceId"`
	PID               int      `json:"pid"`
	RequestID         string   `json:"requestId"`
	OK                bool     `json:"ok"`
	TimedOut          bool     `json:"timedOut"`
	Panicked          bool     `json:"panicked"`
	ConnDrainTimedOut bool     `json:"connDrainTimedOut"`
	CleanupSockErr    string   `json:"cleanupSockErr,omitempty"`
	StageErrors       []string `json:"stageErrors"`
	PersistenceErrors []string `json:"persistenceErrors"`
	CompletedAtUnixMs int64    `json:"completedAtUnixMs"`
}

// DaemonShutdownController implements unconditional flush-verified daemon shutdown for explicit uninstall.
type DaemonShutdownController interface {
	Shutdown(ctx context.Context, requestID string, onBeforeIPC func(DaemonTargetInfo) error) (DaemonShutdownResult, error)
	InspectLastShutdownReceipt(requestID string, expectedInstanceID string) (DaemonShutdownReceipt, bool, error)
	RemoveShutdownReceipt(requestID string) error
	IsPIDDead(pid int) bool
}

// PurgeTargetInventory summarizes read-only purge candidate directories and preserved custom files.
type PurgeTargetInventory struct {
	CacheDir                 string   `json:"cacheDir"`
	ConfigDir                string   `json:"configDir"`
	DataDir                  string   `json:"dataDir"`
	PiPackageDir             string   `json:"piPackageDir"`
	StableBinaryPath         string   `json:"stableBinaryPath"`
	WorkspaceConfigPath      string   `json:"workspaceConfigPath,omitempty"`
	CacheExists              bool     `json:"cacheExists"`
	ConfigExists             bool     `json:"configExists"`
	PiPackageExists          bool     `json:"piPackageExists"`
	StableBinaryExists       bool     `json:"stableBinaryExists"`
	WorkspaceConfigExists    bool     `json:"workspaceConfigExists"`
	HasCustomLocales         bool     `json:"hasCustomLocales"`
	HasUnrelatedConfigCopies bool     `json:"hasUnrelatedConfigCopies"`
	DirsOverlap              bool     `json:"dirsOverlap"`
	ExternalPathBinaries     []string `json:"externalPathBinaries"`
	CustomConfigFiles        []string `json:"customConfigFiles"`
}

// PurgeOptions configures one Phase B whitelisted purge operation.
type PurgeOptions struct {
	DataLease                       DataExclusiveLease
	FrozenTargets                   *UninstallJournalTargets
	PreserveBackups                 bool
	PreserveWireState               bool
	ProtectedPaths                  []string
	IsResume                        bool
	BinaryDeleteAttempted           bool
	BinaryRemoved                   bool
	CheckpointBinaryDeleteAttempted func() error
	CheckpointBinaryRemoved         func(removedPath string) error
}

// PurgeStepResult records the outcome of one Phase B whitelisted purge target.
type PurgeStepResult struct {
	Target          string   `json:"target"`
	Status          string   `json:"status"` // "done"|"skipped"|"manual_required"|"failed"
	Message         string   `json:"message,omitempty"`
	RemovedPaths    []string `json:"removedPaths"`
	PreservedPaths  []string `json:"preservedPaths"`
	ManualFollowups []string `json:"manualFollowups"`
}

// UninstallFileCleaner manages exclusive four-lock lifecycle barriers, uninstall journals, and whitelisted purges.
type UninstallFileCleaner interface {
	AcquireDataExclusiveLock() (DataExclusiveLease, error)
	AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive bool) (func(), error)
	ResolveBaseTargets() UninstallJournalTargets
	SnapshotManagedBinaryAndPath() (binarySHA string, binaryPublishGenID string, fileID *FrozenFileIdentity, pathMeta *FrozenPathManifest, err error)
	LoadJournal() (UninstallJournal, bool, error)
	SaveJournal(UninstallJournal) error
	RemoveJournal() error
	InspectPurgeTargets(cwd string) PurgeTargetInventory
	PurgeTarget(target string, opts PurgeOptions) PurgeStepResult
}

// PendingUpdateAttempt tracks an in-flight Stage 1->2 self-update attempt inside update.json.
type PendingUpdateAttempt struct {
	AttemptID         string `json:"attemptId"`
	PID               int    `json:"pid"`
	TargetVersion     string `json:"targetVersion"`
	StagedArchivePath string `json:"stagedArchivePath,omitempty"`
	StagedBinPath     string `json:"stagedBinPath"`
	ExpectedBinSHA256 string `json:"expectedBinSha256"`
	CreatedAtUnix     int64  `json:"createdAtUnix"`
}

// UpdateState persists self-update cooldown, backoff, latest observed release, and in-flight attempt state.
type UpdateState struct {
	SchemaVersion        int                   `json:"schemaVersion"`
	LastCheckUnix        int64                 `json:"lastCheckUnix"`
	LastAttemptUnix      int64                 `json:"lastAttemptUnix"`
	LastSuccessUnix      int64                 `json:"lastSuccessUnix"`
	NextAllowedUnix      int64                 `json:"nextAllowedUnix"`
	FailureCount         int                   `json:"failureCount"`
	CurrentVersion       string                `json:"currentVersion"`
	LatestVersion        string                `json:"latestVersion,omitempty"`
	LastInstalledVersion string                `json:"lastInstalledVersion,omitempty"`
	LastAction           string                `json:"lastAction,omitempty"`
	LastReason           string                `json:"lastReason,omitempty"`
	LastError            string                `json:"lastError,omitempty"`
	PendingAttempt       *PendingUpdateAttempt `json:"pendingAttempt,omitempty"`
	PostApplyWarnings    []string              `json:"postApplyWarnings,omitempty"`
}

// ArchiveDownloadRequest configures one verified archive download with optional mirrors and lease-renewal hook.
type ArchiveDownloadRequest struct {
	Tag             string
	Version         string
	GOOS            string
	GOARCH          string
	AssetName       string
	ExpectedSHA256  string
	Mirrors         []string
	MirrorFirst     bool
	DstPath         string
	OnMirrorAttempt func() error
}

// ReleaseFetcher resolves official stable tags, fetches official checksums.txt, and downloads verified release archives.
type ReleaseFetcher interface {
	ResolveLatestTag(ctx context.Context) (string, error)
	FetchChecksums(ctx context.Context, tag string) (map[string]string, error)
	DownloadArchive(ctx context.Context, req ArchiveDownloadRequest) (downloadSource string, sha256Hex string, err error)
}

// ArchiveVerifyRequest configures safe extraction and multi-gate binary verification of a downloaded release archive.
type ArchiveVerifyRequest struct {
	ArchivePath       string
	GOOS              string
	ExpectedBinSHA256 string
	ExpectedVersion   string
	StageDir          string
}

// ArchiveVerifier safely extracts, verifies SHA-256, and probes --version of a downloaded release archive.
type ArchiveVerifier interface {
	ExtractAndVerify(ctx context.Context, req ArchiveVerifyRequest) (stagedBinPath string, err error)
}

// PostApplyRunRequest configures invoking the newly installed stable binary's --post-apply reconciliation stage.
type PostApplyRunRequest struct {
	BinaryPath      string
	FromVersion     string
	ExpectedVersion string
	ExpectedSHA256  string
	Env             map[string]string
}

// PostApplyRunner verifies target binary identity and invokes Stage 3 --post-apply reconciliation.
type PostApplyRunner interface {
	RunPostApply(ctx context.Context, req PostApplyRunRequest) ([]PostApplyAction, error)
}

// UpdateStateStore manages <CacheDir>/sync-state/update.flock singleflight locking, update.json state, and update-stage/.
type UpdateStateStore interface {
	TryLock() (unlock func(), acquired bool, err error)
	AcquireLockWithWait(ctx context.Context, maxWait time.Duration) (unlock func(), acquired bool, err error)
	LoadState() (UpdateState, bool)
	LoadStateChecked() (UpdateState, bool, error)
	SaveState(state UpdateState) error
	IsPendingAttemptActive(att *PendingUpdateAttempt, nowUnix int64) bool
	StageDir() string
}

// BackgroundUpdateRequest describes a non-blocking detached background update invocation.
type BackgroundUpdateRequest struct {
	ConfigPath          string
	IsCLIExplicitConfig bool
	CWD                 string
	NoWorkspace         bool
	HostID              string
}

// BackgroundUpdateTrigger spawns a detached one-shot verified update --background process without blocking render.
type BackgroundUpdateTrigger interface {
	TriggerUpdate(req BackgroundUpdateRequest) error
}

// ManagedAssetReconciler reconciles managed Pi package and host SKILL.md assets under generation-checked write locks.
type ManagedAssetReconciler interface {
	EnsureManagedPiPackageForUpdate(expected ExpectedBinaryIdentity) (PostApplyAction, error)
	EnsureManagedSkillForUpdate(host string, expected ExpectedBinaryIdentity) (PostApplyAction, error)
}
