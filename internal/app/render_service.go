package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	collectorBudget       = 700 * time.Millisecond
	maxLastKnownProfiles  = 32
	updateTriggerDebounce = 60 * time.Second
)

type profileScopeKey struct {
	HostID     string
	HasCWD     bool
	CleanCWD   string
	ConfigPath string
}

type profileCacheEntry struct {
	key     profileScopeKey
	profile config.Profile
	seq     uint64
}

type profileSnapshot struct {
	entries map[profileScopeKey]profileCacheEntry
}

type observedQuotaSnapshotStore interface {
	SaveObserved(scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) error
}

type quotaSnapshotTTLProvider interface {
	TTL() time.Duration
}

type sequencedSessionSnapshotStore interface {
	NextSeq() uint64
	SaveWithSeq(seq uint64, snap port.SessionSnapshot, now time.Time) error
}

type ledgerSummaryPreviewer interface {
	PreviewSummary(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64)
}

type cacheOnlyCustomRunner interface {
	RunCacheOnly(cwd string, specs map[string]config.CustomSegmentSpec, activeSet map[string]struct{}, store port.CacheStore) (results map[string]string, missed []string)
}

type agyStepProvider interface {
	LoadAgySteps(path string) []hud.AgyStepObservation
}

type agyCompleteNonBYOMVerifier interface {
	VerifyAgyCompleteNonBYOM(ctx context.Context, state *hud.CanonicalState) (verifiedNonBYOM bool, sawBYOM bool)
}

type configDomainDigester interface {
	ConfigDomainDigest(cwd, overridePath string) (domainKey, fileHash string, valid bool)
}

type updateStatePathProvider interface {
	StatePath() string
}

// RenderService orchestrates host normalization, lazy collector scheduling, layout building, and emission.
type RenderService struct {
	hosts                map[string]port.HostNormalizer
	cfgStore             port.ConfigStore
	collectors           []port.Collector
	customRunner         port.CustomSegmentRunner
	ledger               port.LedgerStore
	quotaSnap            port.QuotaSnapshotStore
	sessionSnap          port.SessionSnapshotStore
	hookStore            port.HookEventStore
	swr                  *SWRCoordinator
	costResolver         *CostResolver
	syncTrigger          port.BackgroundSyncTrigger
	binaryVersion        string
	updateState          port.UpdateStateStore
	updateTrigger        port.BackgroundUpdateTrigger
	updateCacheMu        sync.Mutex
	updateCacheLoaded    bool
	updateCacheInfo      os.FileInfo
	updateCacheMtime     int64
	updateCacheSize      int64
	updateCacheValid     bool
	updateCacheState     port.UpdateState
	updateTriggerMu      sync.Mutex
	lastUpdateTriggerAt  time.Time
	commitQueue          port.AsyncCommitQueue
	stagingFactory       func() port.StagingCacheStore
	agyConvRootResolver  port.AgyConvRootResolver
	persistenceErrors    port.PersistenceErrorRecorder
	builder              *layout.Builder
	emitter              port.TargetEmitter
	namedEmitters        map[string]port.TargetEmitter
	tr                   port.Translator
	nowFn                func() time.Time
	profileWriteMu       sync.Mutex
	profileWriteSeq      uint64
	lastKnownProfiles    atomic.Pointer[profileSnapshot]
	testHookMu           sync.RWMutex
	testAfterCollectHook func()
}

// SetTestAfterCollectHook installs an optional test hook invoked after Step 5 collector execution
// and before the Step 6 bounded config reload check.
func (s *RenderService) SetTestAfterCollectHook(fn func()) {
	if s == nil {
		return
	}
	s.testHookMu.Lock()
	s.testAfterCollectHook = fn
	s.testHookMu.Unlock()
}

func (s *RenderService) runTestAfterCollectHook() {
	if s == nil {
		return
	}
	s.testHookMu.RLock()
	fn := s.testAfterCollectHook
	s.testHookMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// NewRenderService constructs a RenderService with explicit port dependencies.
func NewRenderService(
	hosts map[string]port.HostNormalizer,
	cfgStore port.ConfigStore,
	collectors []port.Collector,
	ledger port.LedgerStore,
	quotaSnap port.QuotaSnapshotStore,
	builder *layout.Builder,
	emitter port.TargetEmitter,
	tr port.Translator,
) *RenderService {
	if builder == nil {
		builder = layout.NewBuilder(tr)
	}
	return &RenderService{
		hosts:      hosts,
		cfgStore:   cfgStore,
		collectors: collectors,
		ledger:     ledger,
		quotaSnap:  quotaSnap,
		builder:    builder,
		emitter:    emitter,
		tr:         tr,
		nowFn:      time.Now,
	}
}

// SetPersistenceErrorRecorder attaches a service-lifetime persistence error tracker.
func (s *RenderService) SetPersistenceErrorRecorder(r port.PersistenceErrorRecorder) {
	if s != nil {
		s.persistenceErrors = r
	}
}

func (s *RenderService) recordPersistenceError(stage string, err error) {
	if s != nil && s.persistenceErrors != nil && err != nil {
		s.persistenceErrors.RecordPersistenceError(stage, err)
	}
}

// SetCustomSegmentRunner configures a dynamic global custom segment runner.
func (s *RenderService) SetCustomSegmentRunner(r port.CustomSegmentRunner) {
	s.customRunner = r
}

// SetSessionSnapshotStore configures optional lightweight render snapshot persistence.
func (s *RenderService) SetSessionSnapshotStore(store port.SessionSnapshotStore) {
	s.sessionSnap = store
}

// SetHookEventStore configures optional lightweight per-session CC/Agy hook sidecar reads.
func (s *RenderService) SetHookEventStore(store port.HookEventStore) {
	s.hookStore = store
}

// SetSWRCoordinator enables domain-scoped SWR caching and circuit breaking for long-lived processes.
func (s *RenderService) SetSWRCoordinator(swr *SWRCoordinator) {
	s.swr = swr
}

// SetCostResolver injects the tiered pricing, decoupled context window, and causal Outbox resolver.
func (s *RenderService) SetCostResolver(r *CostResolver) {
	s.costResolver = r
	if r != nil && s.cfgStore != nil {
		if pv, ok := s.cfgStore.(port.PricingPolicyVerifier); ok {
			r.SetPolicyVerifier(pv)
		}
	}
}

// SetSyncTrigger injects the non-blocking detached background sync launcher.
func (s *RenderService) SetSyncTrigger(t port.BackgroundSyncTrigger) {
	s.syncTrigger = t
}

// SetUpdateSupport injects the binary version, lock-free update state reader, and detached update launcher.
func (s *RenderService) SetUpdateSupport(version string, store port.UpdateStateStore, trigger port.BackgroundUpdateTrigger) {
	if s == nil {
		return
	}
	s.binaryVersion = strings.TrimSpace(version)
	s.updateState = store
	s.updateTrigger = trigger
}

func (s *RenderService) loadUpdateStateCached() (port.UpdateState, bool) {
	if s == nil || s.updateState == nil {
		return port.UpdateState{}, false
	}
	if pp, ok := s.updateState.(updateStatePathProvider); ok && strings.TrimSpace(pp.StatePath()) != "" {
		stPath := pp.StatePath()
		fi, err := os.Lstat(stPath)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			s.updateCacheMu.Lock()
			s.updateCacheLoaded = false
			s.updateCacheInfo = nil
			s.updateCacheValid = false
			s.updateCacheState = port.UpdateState{}
			s.updateCacheMu.Unlock()
			return port.UpdateState{}, false
		}
		mtime := fi.ModTime().UnixNano()
		size := fi.Size()

		s.updateCacheMu.Lock()
		if s.updateCacheLoaded &&
			s.updateCacheInfo != nil &&
			os.SameFile(s.updateCacheInfo, fi) &&
			s.updateCacheMtime == mtime &&
			s.updateCacheSize == size {
			st, valid := s.updateCacheState, s.updateCacheValid
			s.updateCacheMu.Unlock()
			return st, valid
		}
		s.updateCacheMu.Unlock()

		st, valid := s.updateState.LoadState()
		s.updateCacheMu.Lock()
		s.updateCacheLoaded = true
		s.updateCacheInfo = fi
		s.updateCacheMtime = mtime
		s.updateCacheSize = size
		s.updateCacheState = st
		s.updateCacheValid = valid
		s.updateCacheMu.Unlock()
		return st, valid
	}
	return s.updateState.LoadState()
}

func (s *RenderService) isUpdateTriggerDebounced(now time.Time) bool {
	s.updateTriggerMu.Lock()
	defer s.updateTriggerMu.Unlock()
	return !s.lastUpdateTriggerAt.IsZero() && now.Sub(s.lastUpdateTriggerAt) < updateTriggerDebounce
}

func (s *RenderService) claimUpdateTriggerDebounce(now time.Time) bool {
	s.updateTriggerMu.Lock()
	defer s.updateTriggerMu.Unlock()
	if !s.lastUpdateTriggerAt.IsZero() && now.Sub(s.lastUpdateTriggerAt) < updateTriggerDebounce {
		return false
	}
	s.lastUpdateTriggerAt = now
	return true
}

// SetCommitQueue injects the serialized non-blocking post-render persistence queue.
func (s *RenderService) SetCommitQueue(q port.AsyncCommitQueue) {
	s.commitQueue = q
}

// SetStagingFactory injects a request-scoped StagingCacheStore constructor used during PrepareRender
// and agydb deferred publication to guarantee zero disk writes until revalidation / Commit().
func (s *RenderService) SetStagingFactory(fn func() port.StagingCacheStore) {
	s.stagingFactory = fn
}

// SetAgyConvRootResolver injects the canonical Antigravity CLI conversations root resolver
// used to supply ephemeral SessionSnapshot.AgyConvRoot for L2-locked HMAC signing.
func (s *RenderService) SetAgyConvRootResolver(fn port.AgyConvRootResolver) {
	s.agyConvRootResolver = fn
}

// SetNowFn overrides the clock source (primarily for deterministic testing).
func (s *RenderService) SetNowFn(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// SetNamedEmitter registers an additional named TargetEmitter (e.g., "uitree", "ansi").
func (s *RenderService) SetNamedEmitter(format string, e port.TargetEmitter) {
	key := strings.ToLower(strings.TrimSpace(format))
	if key == "" || e == nil {
		return
	}
	if s.namedEmitters == nil {
		s.namedEmitters = make(map[string]port.TargetEmitter)
	}
	s.namedEmitters[key] = e
}

func (s *RenderService) selectEmitter(hostID, requestedFormat string) port.TargetEmitter {
	fmtKey := strings.ToLower(strings.TrimSpace(requestedFormat))
	if fmtKey == "" {
		if hostID == "codex" {
			fmtKey = "uitree"
		} else {
			fmtKey = "ansi"
		}
	}
	if e, ok := s.namedEmitters[fmtKey]; ok && e != nil {
		return e
	}
	if fmtKey == "ansi" {
		return s.emitter
	}
	if hostID == "codex" {
		if e, ok := s.namedEmitters["uitree"]; ok && e != nil {
			return e
		}
	}
	return s.emitter
}

// Render executes a single HUD render pass with narrow-aware lazy collector pruning and zero-failure fallback.
func (s *RenderService) Render(ctx context.Context, req port.RenderRequest) ([]byte, error) {
	res, err := s.RenderWithMeta(ctx, req)
	return res.Output, err
}

// RenderWithMeta executes a single HUD render pass and returns both emitted bytes and
// render-derived scheduling / session revision metadata.
func (s *RenderService) RenderWithMeta(ctx context.Context, req port.RenderRequest) (port.RenderResult, error) {
	prep, err := s.renderCore(ctx, req, false)
	if err != nil {
		return port.RenderResult{}, err
	}
	return port.RenderResult{
		Output:                        prep.Output,
		EmitSucceeded:                 prep.EmitSucceeded,
		HudNormalHeight:               prep.HudNormalHeight,
		HudHasNotice:                  prep.HudHasNotice,
		HudLineRoles:                  prep.HudLineRoles,
		NextActivityExpiryUnixMs:      prep.NextActivityExpiryUnixMs,
		SessionStateRevision:          prep.SessionStateRevision,
		SessionSourceGen:              prep.SessionSourceGen,
		SessionLeafEntryID:            prep.SessionLeafEntryID,
		SessionRevisionResyncNeeded:   prep.SessionRevisionResyncNeeded,
		SessionMigrationPrefixTargets: clonePrefixTargetsMap(prep.SessionMigrationPrefixTargets),
		SessionAccountingVersion:      prep.SessionAccountingVersion,
	}, nil
}

// PrepareRender computes a HUD frame without performing persistence writes (StagingCacheStore,
// SessionSnapshot, QuotaSnapshot, CostState/Outbox, CostLedger, SyncTrigger) and returns a Commit
// callback that the caller invokes ONLY if the request wins within its hard deadline.
func (s *RenderService) PrepareRender(ctx context.Context, req port.RenderRequest) (port.PreparedRender, error) {
	return s.renderCore(ctx, req, true)
}

func canonicalScopeCWD(rawCWD string) (hasCWD bool, cleanCWD string) {
	if strings.TrimSpace(rawCWD) == "" {
		return false, ""
	}
	return true, filepath.Clean(rawCWD)
}

func makeProfileScopeKey(hostID, rawCWD, configPath string) profileScopeKey {
	hasCWD, cleanCWD := canonicalScopeCWD(rawCWD)
	return profileScopeKey{
		HostID:     hostID,
		HasCWD:     hasCWD,
		CleanCWD:   cleanCWD,
		ConfigPath: strings.TrimSpace(configPath),
	}
}

func (s *RenderService) loadLastKnownProfile(key profileScopeKey) (config.Profile, bool) {
	snap := s.lastKnownProfiles.Load()
	if snap == nil {
		return config.Profile{}, false
	}
	ent, ok := snap.entries[key]
	if !ok {
		return config.Profile{}, false
	}
	return config.CloneProfile(ent.profile), true
}

func (s *RenderService) storeLastKnownProfile(key profileScopeKey, prof config.Profile) {
	s.profileWriteMu.Lock()
	defer s.profileWriteMu.Unlock()

	cur := s.lastKnownProfiles.Load()
	capHint := 1
	if cur != nil {
		capHint = len(cur.entries) + 1
	}
	next := make(map[profileScopeKey]profileCacheEntry, capHint)
	if cur != nil {
		for k, v := range cur.entries {
			next[k] = v
		}
	}
	s.profileWriteSeq++
	next[key] = profileCacheEntry{
		key:     key,
		profile: config.CloneProfile(prof),
		seq:     s.profileWriteSeq,
	}
	if len(next) > maxLastKnownProfiles {
		var oldestKey profileScopeKey
		var oldestSeq uint64
		first := true
		for k, v := range next {
			if first || v.seq < oldestSeq {
				oldestKey = k
				oldestSeq = v.seq
				first = false
			}
		}
		delete(next, oldestKey)
	}
	s.lastKnownProfiles.Store(&profileSnapshot{entries: next})
}

func isWindowsDriveRelative(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
		return false
	}
	if len(p) == 2 {
		return true
	}
	return p[2] != '/' && p[2] != '\\'
}

// resolveAbsCWD binds a non-empty CWD (including relative "." or paths with legal trailing spaces)
// to an absolute directory identity without EvalSymlinks or TrimSpace.
// Must NEVER be called inside RenderFallback.
func resolveAbsCWD(rawCWD string) (string, bool) {
	if strings.TrimSpace(rawCWD) == "" {
		return "", false
	}
	if isWindowsDriveRelative(rawCWD) {
		return "", false
	}
	if filepath.IsAbs(rawCWD) {
		return filepath.Clean(rawCWD), true
	}
	wd, err := os.Getwd()
	if err != nil || strings.TrimSpace(wd) == "" {
		return "", false
	}
	joined := filepath.Join(wd, rawCWD)
	if !filepath.IsAbs(joined) {
		return "", false
	}
	return joined, true
}

func envForNormalizer(reqEnv map[string]string, reqCWD string) map[string]string {
	if strings.TrimSpace(reqCWD) == "" {
		return reqEnv
	}
	if reqEnv != nil && reqEnv["PWD"] == reqCWD {
		return reqEnv
	}
	cp := make(map[string]string, len(reqEnv)+1)
	for k, v := range reqEnv {
		cp[k] = v
	}
	cp["PWD"] = reqCWD
	return cp
}

func resolveHomeDir(env map[string]string, allowOSFallback bool) string {
	if env != nil {
		if h := strings.TrimSpace(env["HOME"]); h != "" {
			return h
		}
		if h := strings.TrimSpace(env["USERPROFILE"]); h != "" {
			return h
		}
		return ""
	}
	if allowOSFallback {
		if h, err := os.UserHomeDir(); err == nil && strings.TrimSpace(h) != "" {
			return h
		}
	}
	return ""
}

func resolveNoColor(env map[string]string) bool {
	if env == nil {
		return false
	}
	return strings.TrimSpace(env["NO_COLOR"]) != "" || strings.EqualFold(strings.TrimSpace(env["TERM"]), "dumb")
}

func resolveHeightBudget(state hud.CanonicalState, env map[string]string) int {
	if state.HeightBudget > 0 {
		return state.HeightBudget
	}
	if env != nil {
		if raw := strings.TrimSpace(env["LINES"]); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func hostReservedLines(hostID, surface string) int {
	switch strings.ToLower(strings.TrimSpace(hostID)) {
	case "claude", "agy":
		return 6
	case "pi":
		if surface == "below" || surface == "above" {
			return 8
		}
		return 6
	case "codex":
		return 0
	default:
		return 0
	}
}

func applyPiSlotPaddingPolicy(effProfile *config.Profile, hostID, surface string) {
	if effProfile == nil {
		return
	}
	if hostID == "pi" && (surface == "below" || surface == "above") && !effProfile.PiPaddingTopExplicit {
		zero := 0
		effProfile.Layout.PaddingTop = &zero
	}
}

// RenderFallback synchronously builds a 100% diskless stdin-only fallback frame using only
// raw stdin, lock-free atomic lastKnownProfiles (cold fallback: in-memory PresetProfile("full")),
// DisklessNormalizer, and lock-free MemoryOnlyTranslator.
// Performs ZERO config reads, ZERO cache/snapshot/ledger reads, ZERO os.Getwd/EvalSymlinks,
// ZERO application-layer lock waits, and ZERO subprocesses.
func (s *RenderService) RenderFallback(req port.RenderRequest) ([]byte, error) {
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	norm := s.hosts[hostID]
	normEnv := envForNormalizer(req.Env, req.CWD)

	state := hud.CanonicalState{HostID: hostID}
	if norm != nil {
		if dn, ok := norm.(port.DisklessNormalizer); ok {
			state, _ = dn.NormalizeDiskless(req.RawStdin, normEnv)
		} else {
			state, _ = norm.Normalize(req.RawStdin, normEnv)
		}
	}
	rawCWD := ""
	if strings.TrimSpace(state.Workspace.CWD) != "" {
		rawCWD = state.Workspace.CWD
	} else if strings.TrimSpace(req.CWD) != "" {
		rawCWD = req.CWD
		state.Workspace.CWD = rawCWD
	} else if req.Env != nil && strings.TrimSpace(req.Env["PWD"]) != "" {
		rawCWD = req.Env["PWD"]
		state.Workspace.CWD = rawCWD
	}
	if state.GatewayHost == "" && strings.TrimSpace(req.GatewayHost) != "" {
		state.GatewayHost = strings.ToLower(strings.TrimSpace(req.GatewayHost))
	}
	sanitizeStateModelIdentifiers(&state, hostID == "pi")

	scopeKey := makeProfileScopeKey(hostID, rawCWD, req.ConfigPath)
	profile, hit := s.loadLastKnownProfile(scopeKey)
	if !hit {
		profile, _ = config.PresetProfile("full")
	}

	fbTr := s.tr
	if mt, ok := s.tr.(port.MemoryOnlyTranslator); ok {
		fbTr = mt.MemoryOnlyView()
	}

	effProfile := config.ResolveForHost(profile, hostID)
	if fbTr != nil {
		if req.Env != nil && strings.TrimSpace(req.Env["AGENT_HUD_LOCALE"]) != "" {
			effProfile.Locale = fbTr.ResolveLocale(req.Env["AGENT_HUD_LOCALE"], req.Env)
		} else {
			effProfile.Locale = fbTr.ResolveLocale(effProfile.Locale, req.Env)
		}
	}
	applyPiSlotPaddingPolicy(&effProfile, hostID, state.Surface)

	widthBudget := req.WidthOverride
	if widthBudget <= 0 {
		if norm != nil {
			widthBudget = norm.DetectWidth(req.RawStdin, req.Env, 0)
		} else {
			widthBudget = 120
		}
	}
	state.WidthBudget = widthBudget
	state.Workspace.HomeDir = resolveHomeDir(req.Env, false)
	state.NoColor = resolveNoColor(req.Env)
	state.HeightBudget = resolveHeightBudget(state, req.Env)
	reconcileStateContextPure(&state, state.Context, effProfile, 0, false)
	state.NowUnixMs = s.nowFn().UnixMilli()

	fbBuilder := layout.NewBuilder(fbTr)
	ir := fbBuilder.Build(state, effProfile, widthBudget)
	layout.ApplyVerticalBudget(&ir, state.HeightBudget, hostReservedLines(hostID, state.Surface), state.HasExtensionStatus)

	targetEmitter := s.selectEmitter(hostID, req.Format)
	if targetEmitter == nil {
		return nil, nil
	}
	out, err := targetEmitter.Emit(ir, effProfile.EffectiveTheme(), widthBudget)
	if err != nil {
		return nil, nil
	}
	return out, nil
}

func (s *RenderService) findTranscriptCollector() port.Collector {
	for _, col := range s.collectors {
		if col != nil && strings.EqualFold(col.Name(), "transcript") {
			return col
		}
	}
	return nil
}

func (s *RenderService) renderCore(ctx context.Context, req port.RenderRequest, deferCommit bool) (port.PreparedRender, error) {
	var intakeSnapSeq uint64
	if seqStore, ok := s.sessionSnap.(sequencedSessionSnapshotStore); ok {
		intakeSnapSeq = seqStore.NextSeq()
	}

	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	norm := s.hosts[hostID]

	// 1. Normalize stdin first (tolerating malformed input) with frozen CWD priority:
	//    payload CWD > explicit req.CWD > env["PWD"] (non-empty preserved verbatim without TrimSpace).
	normEnv := envForNormalizer(req.Env, req.CWD)
	prelimState := hud.CanonicalState{HostID: hostID}
	if norm != nil {
		prelimState, _ = norm.Normalize(req.RawStdin, normEnv)
	}
	rawCWD := ""
	if strings.TrimSpace(prelimState.Workspace.CWD) != "" {
		rawCWD = prelimState.Workspace.CWD
	} else if strings.TrimSpace(req.CWD) != "" {
		rawCWD = req.CWD
		prelimState.Workspace.CWD = rawCWD
	} else if req.Env != nil && strings.TrimSpace(req.Env["PWD"]) != "" {
		rawCWD = req.Env["PWD"]
		prelimState.Workspace.CWD = rawCWD
	}
	if prelimState.GatewayHost == "" && strings.TrimSpace(req.GatewayHost) != "" {
		prelimState.GatewayHost = strings.ToLower(strings.TrimSpace(req.GatewayHost))
	}

	hasCWD, _ := canonicalScopeCWD(rawCWD)
	noWorkspace := !hasCWD
	absCWD := ""
	absOK := false
	effectiveDir := ""
	if hasCWD {
		absCWD, absOK = resolveAbsCWD(rawCWD)
		if absOK {
			effectiveDir = absCWD
		} else {
			effectiveDir = rawCWD
		}
	}
	scopeKey := makeProfileScopeKey(hostID, rawCWD, req.ConfigPath)

	var deferredCommits []func(context.Context)

	// 2. Load effective config & single-snapshot config digest; decouple visual display profile
	//    from fail-closed EffectiveNetworkPolicy.
	profile, _ := config.PresetProfile("full")
	configCorrupted := false
	configRecoveredFromUndo := false
	var cfgLoadErr error
	var cfgDomainKey, cfgFileHash string
	cfgDigestValid := false
	if s.cfgStore != nil {
		var loaded config.Profile
		var err error
		if snapLoader, ok := s.cfgStore.(port.ConfigSnapshotLoader); ok {
			loaded, _, cfgDomainKey, cfgFileHash, cfgDigestValid, err = snapLoader.LoadEffectiveWithDigest(effectiveDir, req.ConfigPath)
		} else {
			loaded, _, err = s.cfgStore.LoadEffective(effectiveDir, req.ConfigPath)
			if err == nil {
				if digester, ok := s.cfgStore.(configDomainDigester); ok {
					cfgDomainKey, cfgFileHash, cfgDigestValid = digester.ConfigDomainDigest(effectiveDir, req.ConfigPath)
				}
			}
		}
		cfgLoadErr = err
		switch {
		case err == nil:
			profile = loaded
			cp := config.CloneProfile(loaded)
			if deferCommit {
				sk := scopeKey
				deferredCommits = append(deferredCommits, func(context.Context) {
					s.storeLastKnownProfile(sk, cp)
				})
			} else {
				s.storeLastKnownProfile(scopeKey, cp)
			}
		case errors.Is(err, port.ErrWorkspaceConfigInvalid):
			profile = loaded
			configCorrupted = true
		case errors.Is(err, port.ErrConfigRecoveredFromUndo):
			profile = loaded
			configRecoveredFromUndo = true
		default:
			profile, _ = config.PresetProfile("full")
			configCorrupted = true
		}
	}

	netPolicy := config.ResolveEffectiveNetworkPolicy(profile, config.Profile{}, hostID, req.Env, req.Offline, cfgLoadErr)
	agyLocalDbAllowed := config.ResolveEffectiveAgyLocalDb(profile, config.Profile{}, hostID, cfgLoadErr)
	// IPC-supplied non-default ConfigPath never elevates to automatic background network sync, self-update, or agyLocalDb.
	if strings.TrimSpace(req.ConfigPath) != "" && !req.IsCLIExplicitConfig {
		netPolicy.PricingAutoRefresh = false
		netPolicy.AgyAutoSync = false
		netPolicy.UpdateCheck = false
		netPolicy.UpdateAutoApply = false
		agyLocalDbAllowed = false
	}

	// 3. Single-entry host resolution, locale resolution, Pi slot padding policy, and real host width.
	effProfile := config.ResolveForHost(profile, hostID)
	if s.tr != nil {
		if req.Env != nil && strings.TrimSpace(req.Env["AGENT_HUD_LOCALE"]) != "" {
			effProfile.Locale = s.tr.ResolveLocale(req.Env["AGENT_HUD_LOCALE"], req.Env)
		} else {
			effProfile.Locale = s.tr.ResolveLocale(effProfile.Locale, req.Env)
		}
	}
	applyPiSlotPaddingPolicy(&effProfile, hostID, prelimState.Surface)

	widthBudget := req.WidthOverride
	if widthBudget <= 0 {
		if norm != nil {
			widthBudget = norm.DetectWidth(req.RawStdin, req.Env, 0)
		} else {
			widthBudget = 120
		}
	}
	state := prelimState
	state.WidthBudget = widthBudget
	state.Workspace.HomeDir = resolveHomeDir(req.Env, true)
	state.NoColor = resolveNoColor(req.Env)
	state.HeightBudget = resolveHeightBudget(state, req.Env)
	sanitizeStateModelIdentifiers(&state, hostID == "pi")

	// Propagate read-only cost.enabled & PersistedSourceGen hints into collector context.
	// When cost.enabled is false, perform ZERO CostState/Ledger reads.
	initialCostEnabled := effProfile.CostEnabled()
	state.CostEnabled = initialCostEnabled
	if initialCostEnabled && s.costResolver != nil && !req.ReadOnly && strings.TrimSpace(state.Workspace.SessionID) != "" {
		state.PersistedSourceGen = s.costResolver.PersistedSourceGen(hostID, state.Workspace.SessionID)
	}

	// 4. Pre-prune: compute capability union for this host and width BEFORE running any collector.
	activeSet := config.ActiveSegmentCapabilitiesForProfile(effProfile, hostID, widthBudget)

	// In PrepareRender mode, create ONE request-scoped StagingCacheStore to intercept non-agydb collector/custom writes.
	var staging port.StagingCacheStore
	if deferCommit && s.stagingFactory != nil && !req.ReadOnly {
		staging = s.stagingFactory()
	}
	// In BOTH ordinary and PrepareRender modes, isolate agydb behind its own dedicated StagingCacheStore
	// so post-collection policy revocation/unreadable config discards all agydb disk writes cleanly and
	// agydb staging conflicts never block transcript cost commits.
	var agyStaging port.StagingCacheStore
	if hostID == "agy" && agyLocalDbAllowed && s.stagingFactory != nil && !req.ReadOnly {
		agyStaging = s.stagingFactory()
	}

	// 5. Select ONLY active collectors + conditional transcript backfill (including layout-independent Agy !SawBYOM gate).
	var activeCollectors []port.Collector
	var baseCollectors []port.Collector
	var activeIsAgyDB []bool
	hasDynamicCustom := false
	transcriptUsedStaging := false
	if !req.ReadOnly {
		for _, col := range s.collectors {
			if col == nil {
				continue
			}
			isAgyDB := strings.EqualFold(col.Name(), "agydb")
			if isAgyDB {
				convTarget := strings.TrimSpace(state.Workspace.ConversationID)
				if convTarget == "" {
					convTarget = strings.TrimSpace(state.Workspace.SessionID)
				}
				if hostID != "agy" || !agyLocalDbAllowed || convTarget == "" || !hasSegmentOverlap(col.RequiredBy(), activeSet) {
					continue
				}
				runCol := col
				if agyStaging != nil {
					if scoped, ok := col.(port.CacheScopedCollector); ok {
						runCol = scoped.WithCacheStore(agyStaging)
					}
				}
				activeCollectors = append(activeCollectors, runCol)
				baseCollectors = append(baseCollectors, col)
				activeIsAgyDB = append(activeIsAgyDB, true)
				continue
			}
			isTr := strings.EqualFold(col.Name(), "transcript")
			if hasSegmentOverlap(col.RequiredBy(), activeSet) ||
				(isTr && shouldConditionallyRunTranscript(hostID, state, effProfile, activeSet, widthBudget, s.costResolver)) {
				runCol := col
				if staging != nil {
					if scoped, ok := col.(port.CacheScopedCollector); ok {
						runCol = scoped.WithCacheStore(staging)
						if isTr {
							transcriptUsedStaging = true
						}
					}
				}
				activeCollectors = append(activeCollectors, runCol)
				baseCollectors = append(baseCollectors, col)
				activeIsAgyDB = append(activeIsAgyDB, false)
			}
		}
		// Skip custom segments entirely when workspace CWD is absent (noWorkspace isolation).
		hasDynamicCustom = hasCWD && s.customRunner != nil && len(effProfile.CustomSegments) > 0 && hasAnyCustomActive(effProfile.CustomSegments, activeSet)
	}

	var deferredSWRRefreshes []func()
	var agyDeferredSWR []func()
	var missedCustomIDs []string

	if len(activeCollectors) > 0 || hasDynamicCustom {
		budget := collectorBudget
		if dl, ok := ctx.Deadline(); ok {
			rem := time.Until(dl) - 120*time.Millisecond
			if rem < 50*time.Millisecond {
				rem = 50 * time.Millisecond
			}
			if rem < budget {
				budget = rem
			}
		}
		colCtx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()

		type collectorDone struct {
			idx       int
			state     hud.CanonicalState
			deferBgFn func()
			ok        bool
			timedOut  bool
		}
		resCh := make(chan collectorDone, len(activeCollectors))
		var customCh chan map[string]string
		remaining := len(activeCollectors)

		// In PrepareRender mode, run custom segments strictly cache-only (ZERO uncached shell execs!).
		var cachedCustomOut map[string]string
		if hasDynamicCustom {
			if deferCommit {
				if coRunner, ok := s.customRunner.(cacheOnlyCustomRunner); ok {
					cachedCustomOut, missedCustomIDs = coRunner.RunCacheOnly(effectiveDir, effProfile.CustomSegments, activeSet, staging)
				}
			} else {
				customCh = make(chan map[string]string, 1)
				remaining++
			}
		}

		for i, col := range activeCollectors {
			local := cloneStateForCollector(state)
			if hasCWD {
				local.Workspace.CWD = effectiveDir
			} else {
				local.Workspace.CWD = ""
			}
			bgCol := baseCollectors[i]
			go func(idx int, c, bgC port.Collector, st hud.CanonicalState) {
				ok := true
				timedOut := false
				var deferBg func()
				defer func() {
					if recover() != nil {
						ok = false
					}
					resCh <- collectorDone{idx: idx, state: st, deferBgFn: deferBg, ok: ok, timedOut: timedOut}
				}()
				if s.swr != nil {
					isAgy := strings.EqualFold(c.Name(), "agydb")
					swrOpts := SWRCollectOptions{
						ReadOnly:            req.ReadOnly,
						DeferBackground:     deferCommit || isAgy,
						DeferPublication:    isAgy,
						BypassStaleOnChange: strings.EqualFold(c.Name(), "transcript") || isAgy,
						BgCollector:         bgC,
					}
					swrState, bgFn, hit := s.swr.CollectWithOptions(colCtx, c, st, swrOpts)
					deferBg = bgFn
					if hit {
						st = swrState
					} else if colCtx.Err() != nil {
						timedOut = true
						ok = false
					}
					return
				}
				runCtx := colCtx
				if sbc, ok := c.(port.ScopedBudgetCollector); ok {
					runCtx = sbc.WithOperationBudget(runCtx)
				}
				if cErr := c.Collect(runCtx, &st); cErr != nil && colCtx.Err() != nil {
					timedOut = true
					ok = false
				}
			}(i, col, bgCol, local)
		}
		if customCh != nil {
			cwdSnap := effectiveDir
			specsSnap := effProfile.CustomSegments
			go func() {
				var out map[string]string
				defer func() {
					if recover() != nil {
						out = nil
					}
					customCh <- out
				}()
				out = s.customRunner.Run(colCtx, cwdSnap, specsSnap, activeSet)
			}()
		}

		results := make([]hud.CanonicalState, len(activeCollectors))
		collected := make([]bool, len(activeCollectors))
		var customOut map[string]string
		if len(cachedCustomOut) > 0 {
			customOut = cachedCustomOut
		}
		collectorTimedOut := false

	waitLoop:
		for remaining > 0 {
			select {
			case done := <-resCh:
				if done.timedOut {
					collectorTimedOut = true
				}
				if done.ok {
					results[done.idx] = done.state
					collected[done.idx] = true
				}
				if done.deferBgFn != nil {
					if activeIsAgyDB[done.idx] {
						agyDeferredSWR = append(agyDeferredSWR, done.deferBgFn)
					} else {
						deferredSWRRefreshes = append(deferredSWRRefreshes, done.deferBgFn)
					}
				}
				remaining--
			case out := <-customCh:
				customOut = out
				customCh = nil
				remaining--
			case <-colCtx.Done():
				for {
					select {
					case done := <-resCh:
						if done.timedOut {
							collectorTimedOut = true
						}
						if done.ok {
							results[done.idx] = done.state
							collected[done.idx] = true
						}
						if done.deferBgFn != nil {
							if activeIsAgyDB[done.idx] {
								agyDeferredSWR = append(agyDeferredSWR, done.deferBgFn)
							} else {
								deferredSWRRefreshes = append(deferredSWRRefreshes, done.deferBgFn)
							}
						}
						remaining--
					case out := <-customCh:
						customOut = out
						customCh = nil
						remaining--
					default:
						if remaining > 0 {
							collectorTimedOut = true
						}
						break waitLoop
					}
				}
			}
		}

		if deferCommit && collectorTimedOut {
			// Abandoned PrepareRender: staging is discarded untouched, missed custom shells & SWR refreshes never fire!
			return port.PreparedRender{}, context.DeadlineExceeded
		}

		for i := range activeCollectors {
			if collected[i] {
				mergeCollectorResult(&state, &results[i])
			}
		}
		if len(customOut) > 0 {
			if state.Custom == nil {
				state.Custom = make(map[string]string, len(customOut))
			}
			for k, v := range customOut {
				state.Custom[k] = v
			}
		}
	}

	// Stage commit of StagingCacheStore first inside deferredCommits (runs ONLY if PrepareRender wins!).
	// Track explicit stagedCursorCommitted outcome so any conflict, lock timeout, I/O error, or prior
	// non-transcript cache failure skips downstream CostResolver.CommitCandidate that depended on the cursor.
	stagedCursorCommitted := true
	if staging != nil {
		stSnap := staging
		deferredCommits = append(deferredCommits, func(baseCtx context.Context) {
			if baseCtx == nil {
				baseCtx = context.Background()
			}
			commitCtx, cCancel := context.WithTimeout(baseCtx, 250*time.Millisecond)
			defer cCancel()
			if stErr := stSnap.Commit(commitCtx); stErr != nil {
				stagedCursorCommitted = false
				if !errors.Is(stErr, port.ErrStagedCommitConflict) {
					s.recordPersistenceError("staging_cache.commit", stErr)
				}
			}
		})
	}
	// Deferred SWR background refreshes run ONLY on Commit().
	if len(deferredSWRRefreshes) > 0 {
		refreshes := deferredSWRRefreshes
		deferredCommits = append(deferredCommits, func(baseCtx context.Context) {
			for _, fn := range refreshes {
				if baseCtx != nil && baseCtx.Err() != nil {
					return
				}
				fn()
			}
		})
	}
	// Deferred uncached custom segment shells run ONLY after Commit() wins!
	if hasCWD && len(missedCustomIDs) > 0 && s.customRunner != nil {
		missedActive := make(map[string]struct{}, len(missedCustomIDs))
		for _, id := range missedCustomIDs {
			missedActive["custom:"+id] = struct{}{}
		}
		cwdSnap := effectiveDir
		specsSnap := effProfile.CustomSegments
		runner := s.customRunner
		deferredCommits = append(deferredCommits, func(baseCtx context.Context) {
			if baseCtx == nil {
				baseCtx = context.Background()
			}
			bgCtx, cCancel := context.WithTimeout(baseCtx, collectorBudget)
			defer cCancel()
			_ = runner.Run(bgCtx, cwdSnap, specsSnap, missedActive)
		})
	}

	now := s.nowFn()
	nowMs := now.UnixMilli()
	state.NowUnixMs = nowMs

	// 6. Merge Hook sidecar & run shared read-only telemetry evaluator (Agy speed, CostResolver, context window).
	if s.hookStore != nil && !req.ReadOnly && hostID != "" && strings.TrimSpace(state.Workspace.SessionID) != "" {
		if hs, ok := s.hookStore.LoadFresh(hostID, state.Workspace.SessionID, now); ok {
			mergeHookActivity(&state, &hs)
		}
	}

	trCol := s.findTranscriptCollector()
	var agySteps []hud.AgyStepObservation
	if hostID == "agy" && trCol != nil && state.Workspace.TranscriptPath != "" {
		stepSrc := trCol
		if staging != nil {
			if scoped, ok := trCol.(port.CacheScopedCollector); ok {
				stepSrc = scoped.WithCacheStore(staging)
			}
		}
		if sp, ok := stepSrc.(agyStepProvider); ok {
			agySteps = sp.LoadAgySteps(state.Workspace.TranscriptPath)
		}
	}

	// Bounded at-most-1 config reload before Step 6 if on-disk config changed during collection.
	// Any !valid digest, reload error, or policy revocation denies agyLocalDb and discards all
	// deferred agydb cache writes, SWR publication, and state.AgyDB.
	s.runTestAfterCollectHook()
	if s.cfgStore != nil && cfgDigestValid && cfgDomainKey != "" {
		if pv, ok := s.cfgStore.(port.PricingPolicyVerifier); ok {
			liveHash, valid := pv.VerifyCurrentFileHash(cfgDomainKey)
			if !valid {
				agyLocalDbAllowed = false
			} else if liveHash != cfgFileHash {
				var reloaded config.Profile
				var rErr error
				if snapLoader, ok := s.cfgStore.(port.ConfigSnapshotLoader); ok {
					reloaded, _, cfgDomainKey, cfgFileHash, cfgDigestValid, rErr = snapLoader.LoadEffectiveWithDigest(effectiveDir, req.ConfigPath)
				} else {
					reloaded, _, rErr = s.cfgStore.LoadEffective(effectiveDir, req.ConfigPath)
					if rErr == nil {
						if digester, ok := s.cfgStore.(configDomainDigester); ok {
							cfgDomainKey, cfgFileHash, cfgDigestValid = digester.ConfigDomainDigest(effectiveDir, req.ConfigPath)
						}
					}
				}
				if rErr != nil || !cfgDigestValid {
					agyLocalDbAllowed = false
				} else {
					profile = reloaded
					netPolicy = config.ResolveEffectiveNetworkPolicy(profile, config.Profile{}, hostID, req.Env, req.Offline, nil)
					agyLocalDbAllowed = config.ResolveEffectiveAgyLocalDb(profile, config.Profile{}, hostID, nil)
					if strings.TrimSpace(req.ConfigPath) != "" && !req.IsCLIExplicitConfig {
						netPolicy.PricingAutoRefresh = false
						netPolicy.AgyAutoSync = false
						netPolicy.UpdateCheck = false
						netPolicy.UpdateAutoApply = false
						agyLocalDbAllowed = false
					}
					effProfile = config.ResolveForHost(profile, hostID)
					if s.tr != nil {
						if req.Env != nil && strings.TrimSpace(req.Env["AGENT_HUD_LOCALE"]) != "" {
							effProfile.Locale = s.tr.ResolveLocale(req.Env["AGENT_HUD_LOCALE"], req.Env)
						} else {
							effProfile.Locale = s.tr.ResolveLocale(effProfile.Locale, req.Env)
						}
					}
					applyPiSlotPaddingPolicy(&effProfile, hostID, state.Surface)
					activeSet = config.ActiveSegmentCapabilitiesForProfile(effProfile, hostID, widthBudget)
				}
			}
		}
	}

	// Enforce post-revalidation agyLocalDb publication decision across both ordinary and prepared renders.
	if !agyLocalDbAllowed {
		state.AgyDB = nil
	} else {
		if agyStaging != nil {
			agyStSnap := agyStaging
			commitAgyStaging := func(baseCtx context.Context) {
				if baseCtx == nil {
					baseCtx = context.Background()
				}
				commitCtx, cCancel := context.WithTimeout(baseCtx, 250*time.Millisecond)
				defer cCancel()
				if stErr := agyStSnap.Commit(commitCtx); stErr != nil && !errors.Is(stErr, port.ErrStagedCommitConflict) {
					s.recordPersistenceError("agydb_staging_cache.commit", stErr)
				}
			}
			if deferCommit {
				deferredCommits = append(deferredCommits, commitAgyStaging)
			} else if !req.ReadOnly && ctx.Err() == nil {
				commitAgyStaging(ctx)
			}
		}
		if len(agyDeferredSWR) > 0 {
			agyFns := agyDeferredSWR
			runAgySWR := func(baseCtx context.Context) {
				for _, fn := range agyFns {
					if baseCtx != nil && baseCtx.Err() != nil {
						return
					}
					fn()
				}
			}
			if deferCommit {
				deferredCommits = append(deferredCommits, runAgySWR)
			} else if !req.ReadOnly && ctx.Err() == nil {
				runAgySWR(ctx)
			}
		}
	}

	// If config reload flipped cost.enabled false -> true (or state.SourceGenUnanchored while cost is now enabled),
	// immediately re-read PersistedSourceGen and re-run transcript collector to anchor SourceGen before Step 6.
	if effProfile.CostEnabled() && (!initialCostEnabled || state.SourceGenUnanchored) && !req.ReadOnly {
		state.CostEnabled = true
		if s.costResolver != nil && strings.TrimSpace(state.Workspace.SessionID) != "" {
			state.PersistedSourceGen = s.costResolver.PersistedSourceGen(hostID, state.Workspace.SessionID)
		}
		hasTrSource := strings.TrimSpace(state.Workspace.TranscriptPath) != "" ||
			(hostID == "agy" && strings.TrimSpace(state.Workspace.SessionID) != "") ||
			(hostID == "codex" && strings.TrimSpace(state.Workspace.SessionID) != "")
		if hasTrSource {
			recalibrated := false
			if trCol != nil {
				runTr := trCol
				if staging != nil {
					if scoped, ok := trCol.(port.CacheScopedCollector); ok {
						runTr = scoped.WithCacheStore(staging)
						transcriptUsedStaging = true
					}
				}
				localTr := cloneStateForCollector(state)
				if hasCWD {
					localTr.Workspace.CWD = effectiveDir
				} else {
					localTr.Workspace.CWD = ""
				}
				recalCtx, recalCancel := context.WithTimeout(ctx, collectorBudget)
				if s.swr != nil && !deferCommit {
					if swrSt, _, hit := s.swr.CollectWithOptions(recalCtx, runTr, localTr, SWRCollectOptions{
						BypassStaleOnChange: true,
						BgCollector:         trCol,
					}); hit && swrSt.SourceGen > 0 {
						localTr = swrSt
						recalibrated = true
					}
				} else {
					if stCode, rErr := runCollectorWithStatus(recalCtx, runTr, &localTr); rErr == nil &&
						(stCode == port.CollectStatusOK || stCode == port.CollectStatusDegraded) &&
						localTr.SourceGen > 0 {
						recalibrated = true
					}
				}
				recalCancel()
				if recalibrated {
					state.SourceGenUnanchored = localTr.SourceGenUnanchored
					mergeCollectorResult(&state, &localTr)
				}
			}
			// Fail-closed: if transcript recalibration could not anchor SourceGen, keep SourceGenUnanchored=true
			// so CostResolver refuses to commit unanchored cost.
			if !recalibrated {
				state.SourceGenUnanchored = true
			}
		}
	}

	evalRes := EvaluateTelemetryReadOnly(&state, effProfile, TelemetryReadOnlyDeps{
		CostResolver:      s.costResolver,
		QuotaSnap:         s.quotaSnap,
		HookStore:         s.hookStore,
		AgySteps:          agySteps,
		ConfigDomainKey:   cfgDomainKey,
		ConfigFileHash:    cfgFileHash,
		AgyLocalDbEnabled: agyLocalDbAllowed,
	}, now)
	if !effProfile.CostEnabled() {
		state.Cost = nil
	}

	nextExpiryMs := computeNextActivityExpiry(&state, activeSet, nowMs, effProfile.ActivityRetentionSecValue())

	skipWrites := req.ReadOnly || ctx.Err() != nil

	// 7. Layout-independent Agy !SawBYOM full-line gate & unified Quota v2 arbitration.
	agyVerifiedNonBYOM := false
	var agyVerifier agyCompleteNonBYOMVerifier
	if hostID == "agy" {
		if trCol != nil {
			checkCol := trCol
			if staging != nil {
				if scoped, ok := trCol.(port.CacheScopedCollector); ok {
					checkCol = scoped.WithCacheStore(staging)
				}
			}
			if v, ok := checkCol.(agyCompleteNonBYOMVerifier); ok {
				agyVerifier = v
				if !strings.EqualFold(state.BillingMode, "api") {
					vCtx, vCancel := context.WithTimeout(ctx, 150*time.Millisecond)
					okNonBYOM, sawBYOM := v.VerifyAgyCompleteNonBYOM(vCtx, &state)
					vCancel()
					if sawBYOM {
						state.BillingMode = "api"
						state.Quotas = nil
						agyVerifiedNonBYOM = false
					} else {
						agyVerifiedNonBYOM = okNonBYOM
					}
				}
			}
		}
		if strings.EqualFold(state.BillingMode, "api") {
			state.Quotas = nil
			agyVerifiedNonBYOM = false
		}
	}

	quotaCommit, agyScopeKey := s.applyQuotaAccessMatrix(
		&state,
		hostID,
		activeSet,
		now,
		skipWrites,
		deferCommit,
		agyVerifiedNonBYOM,
		agyVerifier,
	)
	if quotaCommit != nil {
		qc := quotaCommit
		deferredCommits = append(deferredCommits, func(context.Context) { qc() })
	}

	// 8. Commit Agy matched speed invocations (if any).
	if !skipWrites && evalRes.HasAgySpeedCommit && s.hookStore != nil {
		if imStore, ok := s.hookStore.(port.InvocationMatchHookStore); ok {
			sid := strings.TrimSpace(state.Workspace.SessionID)
			cands := append([]port.InvocationMatchCandidate(nil), evalRes.AgyMatchedSpeed...)
			latestInv := evalRes.AgyLatestInvNum
			commitSpeed := func() {
				if _, cErr := imStore.CommitMatchedInvocations("agy", sid, cands, latestInv, now); cErr != nil {
					s.recordPersistenceError("hook_store.commit_matched_invocations", cErr)
				}
			}
			if deferCommit {
				deferredCommits = append(deferredCommits, func(context.Context) { commitSpeed() })
			} else {
				commitSpeed()
			}
		}
	}

	// 9. Cost commit: strictly gated by effProfile.CostEnabled()!
	pubStateRev := evalRes.CostCandidate.SessionStateRevision
	pubSourceGen := evalRes.CostCandidate.SessionSourceGen
	pubLeafID := evalRes.CostCandidate.SessionLeafEntryID
	pubAccountingVer := evalRes.CostCandidate.SessionAccountingVersion
	pubMigrationTargets := clonePrefixTargetsMap(evalRes.CostCandidate.SessionMigrationPrefixTargets)
	resyncNeeded := evalRes.CostCandidate.RejectedByAncestry || evalRes.CostCandidate.NeedAuthoritativeResync

	if !effProfile.CostEnabled() {
		state.Cost = nil
		pubStateRev = 0
		pubSourceGen = 0
		pubLeafID = ""
		pubAccountingVer = 0
		pubMigrationTargets = nil
		resyncNeeded = false
	} else if s.costResolver != nil {
		fallbackBaselineAnchor := func() {
			if evalRes.CostCandidate.ExpectedBaseline.HasDisk {
				pubStateRev = evalRes.CostCandidate.ExpectedBaseline.StateRevision
				pubSourceGen = evalRes.CostCandidate.ExpectedBaseline.SourceGen
				pubLeafID = evalRes.CostCandidate.ExpectedBaseline.LastLeafEntryID
				pubAccountingVer = evalRes.CostCandidate.BaselineAccountingVersion
			} else {
				pubStateRev = 0
				pubSourceGen = 0
				pubLeafID = ""
				pubAccountingVer = 0
			}
		}
		if evalRes.CostCandidate.ShouldCommit && !evalRes.CostCandidate.RejectedByAncestry && !evalRes.CostCandidate.NeedAuthoritativeResync {
			if skipWrites {
				// Read-only or post-deadline render did not persist new candidate; publish authoritative baseline only.
				fallbackBaselineAnchor()
			} else {
				candCopy := evalRes.CostCandidate
				commitCost := func() {
					if _, cErr := s.costResolver.CommitCandidateWithResult(candCopy, now); cErr != nil {
						s.recordPersistenceError("cost_resolver.commit_candidate", cErr)
					}
				}
				if deferCommit {
					// Deferred commit has not yet persisted to disk; publish only pre-existing baseline anchor.
					fallbackBaselineAnchor()
					gateByStagedCursor := staging != nil && transcriptUsedStaging
					deferredCommits = append(deferredCommits, func(context.Context) {
						if gateByStagedCursor && !stagedCursorCommitted {
							return
						}
						commitCost()
					})
				} else {
					cRes, cErr := s.costResolver.CommitCandidateWithResult(candCopy, now)
					if cErr != nil {
						s.recordPersistenceError("cost_resolver.commit_candidate", cErr)
					}
					if cRes.CommitConflict {
						resyncNeeded = true
					}
					if cRes.CostStatePersisted {
						pubStateRev = cRes.SessionStateRevision
						pubSourceGen = cRes.SessionSourceGen
						pubLeafID = cRes.SessionLeafEntryID
						pubAccountingVer = cRes.SessionAccountingVersion
						if cErr == nil && state.Cost != nil {
							state.Cost.TodayUSD = cRes.TodayUSD
							state.Cost.HasToday = true
							state.Cost.WeekUSD = cRes.WeekUSD
							state.Cost.HasWeek = true
						}
					} else if cRes.CommitConflict {
						// Pi/CAS conflict: unconditionally publish authoritative conflict anchor (zero if latest empty).
						pubStateRev = cRes.SessionStateRevision
						pubSourceGen = cRes.SessionSourceGen
						pubLeafID = cRes.SessionLeafEntryID
						pubAccountingVer = cRes.SessionAccountingVersion
					} else {
						// Non-conflict persistence failure (stale policy abort, lease unavailable, or I/O error):
						// publish pre-existing disk baseline anchor only.
						fallbackBaselineAnchor()
					}
				}
			}
		}
	} else if s.ledger != nil && !skipWrites && state.Cost != nil && state.Cost.HasSession {
		if _, wantCost := activeSet["cost"]; wantCost && (effProfile.ShowDailyEnabled() || effProfile.ShowWeeklyEnabled()) {
			sid := strings.TrimSpace(state.Workspace.SessionID)
			if sid == "" {
				sid = "_anonymous"
			}
			ledgerKey := sid
			if hostID != "" {
				ledgerKey = hostID + ":" + sid
			}
			sessionUSD := state.Cost.SessionUSD
			if deferCommit {
				var todayUSD, weekUSD float64
				if prev, ok := s.ledger.(ledgerSummaryPreviewer); ok {
					todayUSD, weekUSD = prev.PreviewSummary(ledgerKey, sessionUSD, now)
				} else {
					todayUSD, weekUSD, _ = s.ledger.Summarize(now)
					if todayUSD < sessionUSD {
						todayUSD = sessionUSD
					}
					if weekUSD < todayUSD {
						weekUSD = todayUSD
					}
				}
				state.Cost.TodayUSD = todayUSD
				state.Cost.HasToday = true
				state.Cost.WeekUSD = weekUSD
				state.Cost.HasWeek = true
				deferredCommits = append(deferredCommits, func(context.Context) {
					if _, _, lErr := s.ledger.RecordAndSummarize(ledgerKey, sessionUSD, now); lErr != nil {
						s.recordPersistenceError("ledger.record", lErr)
					}
				})
			} else if todayUSD, weekUSD, err := s.ledger.RecordAndSummarize(ledgerKey, sessionUSD, now); err == nil {
				state.Cost.TodayUSD = todayUSD
				state.Cost.HasToday = true
				state.Cost.WeekUSD = weekUSD
				state.Cost.HasWeek = true
			} else {
				s.recordPersistenceError("ledger.record", err)
			}
		}
	}

	// 10. Background sync triggers (strictly gated by Fail-Closed EffectiveNetworkPolicy & Agy !SawBYOM full-line gate).
	if !skipWrites && !netPolicy.Offline && s.syncTrigger != nil {
		// 10a. Pricing catalog auto-refresh when stale.
		if netPolicy.PricingAutoRefresh && s.costResolver != nil && s.costResolver.catalogStore != nil {
			refreshHours := effProfile.PricingRefreshHoursValue()
			if s.costResolver.catalogStore.IsStale(now, refreshHours) {
				pReq := port.BackgroundSyncRequest{
					Target:              "pricing",
					ConfigPath:          req.ConfigPath,
					IsCLIExplicitConfig: req.IsCLIExplicitConfig,
					CWD:                 effectiveDir,
					NoWorkspace:         noWorkspace,
					HostID:              hostID,
				}
				triggerPricing := func() { _ = s.syncTrigger.Trigger(pReq) }
				if deferCommit {
					deferredCommits = append(deferredCommits, func(context.Context) { triggerPricing() })
				} else {
					triggerPricing()
				}
			}
		}
		// 10b. Agy subscription quota auto-sync (strictly requires verified !SawBYOM full-line proof!).
		if hostID == "agy" && netPolicy.AgyAutoSync && agyVerifiedNonBYOM && !strings.EqualFold(state.BillingMode, "api") {
			qReq := port.BackgroundSyncRequest{
				Target:              "quota",
				Scope:               agyScopeKey,
				ConfigPath:          req.ConfigPath,
				IsCLIExplicitConfig: req.IsCLIExplicitConfig,
				CWD:                 effectiveDir,
				NoWorkspace:         noWorkspace,
				HostID:              "agy",
			}
			stateCheck := cloneCanonicalState(state)
			verifier := agyVerifier
			triggerQuota := func() {
				// Re-verify live complete lines right before spawning Agy sync in case a BYOM line was appended!
				if verifier != nil {
					vCtx, vCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
					okNonBYOM, sawBYOM := verifier.VerifyAgyCompleteNonBYOM(vCtx, &stateCheck)
					vCancel()
					if sawBYOM || !okNonBYOM {
						return
					}
				}
				_ = s.syncTrigger.Trigger(qReq)
			}
			if deferCommit {
				deferredCommits = append(deferredCommits, func(context.Context) { triggerQuota() })
			} else {
				triggerQuota()
			}
		}
	}

	// Lock-free, zero-write read of cached update.json (shared by Step 10c trigger gate & Step 12 notify notice).
	var updState port.UpdateState
	var hasUpdState bool
	if s.updateState != nil {
		updState, hasUpdState = s.loadUpdateStateCached()
	}

	// 10c. Background silent update trigger (strictly gated by EffectiveNetworkPolicy, SemVer release build,
	// shared cooldown/backoff/in-flight lease, and long-lived 60s in-memory debounce; MCP defers to Commit()).
	if !skipWrites && !netPolicy.Offline && netPolicy.UpdateCheck && s.updateTrigger != nil {
		if _, validVer := semver.Parse(s.binaryVersion); validVer {
			inCooldown, _ := IsUpdateInCooldown(updState, now.Unix(), effProfile.UpdateCheckIntervalHoursValue())
			pendingActive := hasUpdState && updState.PendingAttempt != nil && s.updateState != nil &&
				s.updateState.IsPendingAttemptActive(updState.PendingAttempt, now.Unix())
			if !inCooldown && !pendingActive && !s.isUpdateTriggerDebounced(now) {
				uReq := port.BackgroundUpdateRequest{
					ConfigPath:          req.ConfigPath,
					IsCLIExplicitConfig: req.IsCLIExplicitConfig,
					CWD:                 effectiveDir,
					NoWorkspace:         noWorkspace,
					HostID:              hostID,
				}
				if deferCommit {
					deferredCommits = append(deferredCommits, func(context.Context) {
						if s.claimUpdateTriggerDebounce(s.nowFn()) {
							_ = s.updateTrigger.TriggerUpdate(uReq)
						}
					})
				} else if s.claimUpdateTriggerDebounce(now) {
					_ = s.updateTrigger.TriggerUpdate(uReq)
				}
			}
		}
	}

	// 11. Persist lightweight session snapshot for `agent-hud inspect` on non-smoke, writable renders.
	if s.sessionSnap != nil && !req.SkipSnapshot && !skipWrites {
		snapState := cloneCanonicalState(state)
		snapCWD := ""
		if hasCWD {
			snapCWD = effectiveDir
			snapState.Workspace.CWD = effectiveDir
			if snapState.Workspace.ProjectDir != "" && !filepath.IsAbs(snapState.Workspace.ProjectDir) {
				if pAbs, pOK := resolveAbsCWD(snapState.Workspace.ProjectDir); pOK {
					snapState.Workspace.ProjectDir = pAbs
				}
			}
		} else {
			snapState.Workspace.CWD = ""
			snapState.Workspace.ProjectDir = ""
			snapState.Workspace.ProjectName = ""
		}
		agyDenied := !agyLocalDbAllowed
		explicitCfg := strings.TrimSpace(req.ConfigPath) != ""
		wsMayApply := hasCWD
		var agyConvRoot string
		if hostID == "agy" && agyLocalDbAllowed && s.agyConvRootResolver != nil {
			if cr, ok := s.agyConvRootResolver(req.Env); ok {
				agyConvRoot = cr
			}
		}
		snap := port.SessionSnapshot{
			SchemaVersion:  1,
			CapturedAtUnix: now.UTC().Unix(),
			HostID:         hostID,
			SessionID:      state.Workspace.SessionID,
			CWD:            snapCWD,
			NoWorkspace:    noWorkspace,
			PrivacyPolicy: &port.SnapshotPrivacyPolicy{
				Version:                 1,
				AgyLocalDbDenied:        &agyDenied,
				ExplicitConfigUsed:      &explicitCfg,
				WorkspaceConfigMayApply: &wsMayApply,
				AgyConvRootDigest:       "",
			},
			AgyConvRoot: agyConvRoot,
			State:       snapState,
		}
		saveSnap := func() {
			if seqStore, ok := s.sessionSnap.(sequencedSessionSnapshotStore); ok && intakeSnapSeq > 0 {
				if sErr := seqStore.SaveWithSeq(intakeSnapSeq, snap, now); sErr != nil {
					s.recordPersistenceError("session_snapshot.save", sErr)
				}
				return
			}
			if sErr := s.sessionSnap.SaveIfChanged(snap, now); sErr != nil {
				s.recordPersistenceError("session_snapshot.save", sErr)
			}
		}
		if deferCommit {
			deferredCommits = append(deferredCommits, func(context.Context) { saveSnap() })
		} else {
			saveSnap()
		}
	}

	// 12. Build LayoutIR, attach raw notice, compute HudNormalHeight, and enforce global vertical budget.
	ir := s.builder.Build(state, effProfile, widthBudget)
	if configRecoveredFromUndo {
		notice := "Config error, recovered from undo backup. Run `agent-hud doctor --fix` to restore."
		if s.tr != nil {
			if localized := s.tr.HUD(effProfile.Locale, effProfile.HUDLocale, "hud.config_undo_recovered_notice", nil); localized != "" && localized != "hud.config_undo_recovered_notice" {
				notice = localized
			}
		}
		ir.Notice = notice
	} else if configCorrupted {
		notice := "Config error, using defaults. Type /agent-hud to fix config."
		if s.tr != nil {
			if localized := s.tr.HUD(effProfile.Locale, effProfile.HUDLocale, "hud.config_error_notice", nil); localized != "" && localized != "hud.config_error_notice" {
				notice = localized
			}
		}
		ir.Notice = notice
	} else if !netPolicy.Offline && netPolicy.UpdateMode == "notify" && ir.Notice == "" && hasUpdState && strings.TrimSpace(updState.LatestVersion) != "" {
		if cmp, ok := semver.Compare(s.binaryVersion, updState.LatestVersion); ok && cmp < 0 {
			latestClean := strings.TrimPrefix(strings.TrimSpace(updState.LatestVersion), "v")
			notice := fmt.Sprintf("Update available: v%s (run `agent-hud update`)", latestClean)
			if s.tr != nil {
				if localized := s.tr.HUD(effProfile.Locale, effProfile.HUDLocale, "hud.update_available_notice", map[string]any{"Version": latestClean}); localized != "" && localized != "hud.update_available_notice" {
					notice = localized
				}
			}
			ir.Notice = notice
		}
	}

	hudNormalHeight := 0
	if len(ir.Rows) > 0 {
		hudNormalHeight = ir.PaddingTop + len(ir.Rows) + (len(ir.Rows)-1)*ir.RowGap
	}
	layout.ApplyVerticalBudget(&ir, state.HeightBudget, hostReservedLines(hostID, state.Surface), state.HasExtensionStatus)
	hudHasNotice := strings.TrimSpace(layout.SanitizeText(ir.Notice)) != ""

	// Build Commit callback: dispatches non-blockingly through AsyncCommitQueue when configured,
	// or executes inline when no queue is attached (e.g. direct unit tests).
	commitKey := hostID + ":" + state.Workspace.SessionID
	commitFn := func() {
		if len(deferredCommits) == 0 {
			return
		}
		runAll := func(commitCtx context.Context) {
			for _, fn := range deferredCommits {
				if commitCtx != nil && commitCtx.Err() != nil {
					return
				}
				fn(commitCtx)
			}
		}
		if s.commitQueue != nil {
			s.commitQueue.Enqueue(commitKey, runAll)
			return
		}
		runAll(context.Background())
	}

	prep := port.PreparedRender{
		HudNormalHeight:               hudNormalHeight,
		HudHasNotice:                  hudHasNotice,
		NextActivityExpiryUnixMs:      nextExpiryMs,
		SessionStateRevision:          pubStateRev,
		SessionSourceGen:              pubSourceGen,
		SessionLeafEntryID:            pubLeafID,
		SessionRevisionResyncNeeded:   resyncNeeded,
		SessionMigrationPrefixTargets: pubMigrationTargets,
		SessionAccountingVersion:      pubAccountingVer,
		Commit:                        commitFn,
	}

	targetEmitter := s.selectEmitter(hostID, req.Format)
	if targetEmitter == nil {
		return prep, nil
	}
	effTheme := effProfile.EffectiveTheme()
	out, err := targetEmitter.Emit(ir, effTheme, widthBudget)
	if err != nil {
		return prep, nil
	}
	prep.Output = out
	prep.EmitSucceeded = true
	if len(out) > 0 && !s.isUiTreeTarget(hostID, req.Format) {
		ascii := strings.EqualFold(effTheme.Icons, "ascii")
		prep.HudLineRoles = computeHudLineRoles(ir, ascii, widthBudget)
	}
	return prep, nil
}

func (s *RenderService) isUiTreeTarget(hostID, format string) bool {
	if strings.EqualFold(strings.TrimSpace(format), "uitree") {
		return true
	}
	return strings.TrimSpace(format) == "" && strings.EqualFold(strings.TrimSpace(hostID), "codex")
}

func computeHudLineRoles(ir layout.LayoutIR, ascii bool, widthBudget int) []string {
	if ir.HostWidth < 0 || widthBudget < 0 {
		return nil
	}
	var blockRoles []string
	for idx, row := range ir.Rows {
		if !rowHasEmittableText(row) {
			continue
		}
		role := string(row.Role)
		if role == "" {
			if idx == 0 {
				role = string(layout.RowRoleIdentity)
			} else {
				role = string(layout.RowRoleActivity)
			}
		}
		blockRoles = append(blockRoles, role)
	}

	padL := ir.PaddingLeft
	if padL < 0 {
		padL = 0
	}
	hostLimit := ir.HostWidth
	if hostLimit == 0 && widthBudget > 0 {
		hostLimit = widthBudget
	}
	if hostLimit > 0 && padL > hostLimit {
		padL = 0
	}
	effNoticeW := ir.ContentWidth
	if effNoticeW == 0 && widthBudget > 0 {
		effNoticeW = widthBudget
	}
	if hostLimit > 0 && effNoticeW > hostLimit-padL {
		effNoticeW = hostLimit - padL
	}
	if layout.FormatNoticeLine(ir.Notice, ascii, effNoticeW) != "" {
		blockRoles = append(blockRoles, "notice")
	}
	if len(blockRoles) == 0 {
		return nil
	}

	padTop := ir.PaddingTop
	if padTop < 0 {
		padTop = 0
	}
	rowGap := ir.RowGap
	if rowGap < 0 {
		rowGap = 0
	}
	roles := make([]string, 0, padTop+len(blockRoles)+(len(blockRoles)-1)*rowGap)
	for i := 0; i < padTop; i++ {
		roles = append(roles, "blank")
	}
	for i, role := range blockRoles {
		if i > 0 {
			for g := 0; g < rowGap; g++ {
				roles = append(roles, "blank")
			}
		}
		roles = append(roles, role)
	}
	return roles
}

func rowHasEmittableText(row layout.RowNode) bool {
	for _, seg := range row.Left {
		for _, sp := range seg.Spans {
			if layout.SanitizeText(sp.Text) != "" {
				return true
			}
		}
	}
	for _, seg := range row.Right {
		for _, sp := range seg.Spans {
			if layout.SanitizeText(sp.Text) != "" {
				return true
			}
		}
	}
	return false
}

func (s *RenderService) applyQuotaAccessMatrix(
	state *hud.CanonicalState,
	hostID string,
	activeSet map[string]struct{},
	now time.Time,
	skipWrites bool,
	deferCommit bool,
	agyVerifiedNonBYOM bool,
	agyVerifier agyCompleteNonBYOMVerifier,
) (func(), string) {
	// Agy strong/weak API/BYOM mode clears inline subscription buckets and forbids snapshot read/write.
	if hostID == "agy" && strings.EqualFold(strings.TrimSpace(state.BillingMode), "api") {
		state.Quotas = nil
		return nil, ""
	}

	ttl := 5 * time.Minute
	if tp, ok := s.quotaSnap.(quotaSnapshotTTLProvider); ok && tp.TTL() > 0 {
		ttl = tp.TTL()
	}

	nowUTC := now.UTC()
	nowUnix := nowUTC.Unix()

	// Capture raw quota observations BEFORE mutating state.Quotas[*].ResetInSec for display countdowns,
	// so anchored relative/absolute observations never suffer countdown drift or fingerprint churn.
	var preCountdownObs []hud.QuotaObservation
	if len(state.Quotas) > 0 {
		if state.QuotaObservedAtUnix > 0 {
			age := nowUTC.Sub(time.Unix(state.QuotaObservedAtUnix, 0).UTC())
			if age > ttl {
				state.Quotas = nil
			}
		}
		if len(state.Quotas) > 0 {
			preCountdownObs = quotaBucketsToObservations(state.Quotas, state.QuotaObservedAtUnix, nowUnix)
		}
		for i := range state.Quotas {
			if state.Quotas[i].ResetAtUnix > 0 {
				rem := state.Quotas[i].ResetAtUnix - nowUnix
				if rem < 0 {
					rem = 0
				}
				state.Quotas[i].ResetInSec = rem
				state.Quotas[i].ResetText = ""
			}
		}
	}

	if s.quotaSnap == nil {
		return nil, ""
	}

	emailHash := ""
	if state.Session != nil {
		emailHash = state.Session.AccountEmailHash
	}
	scopeKey := hud.QuotaScopeKey(hostID, state.Model.Provider, state.Model.ID, state.BillingMode, emailHash)
	if scopeKey == "" {
		return nil, ""
	}

	// Agy named subscription snapshot write strictly requires verified !SawBYOM full-line transcript proof.
	allowWrite := !skipWrites
	if hostID == "agy" && !agyVerifiedNonBYOM {
		allowWrite = false
	}

	// Preferred v2 lossless set-union arbitration path when QuotaSnapshotStore implements ArbitratedQuotaSnapshotStore.
	if arbStore, ok := s.quotaSnap.(port.ArbitratedQuotaSnapshotStore); ok {
		incomingObs := preCountdownObs
		_, wantQuota := activeSet["quota"]

		// Zero quota disk reads when there are no inline observations AND the layout has no quota capability.
		if len(incomingObs) == 0 && !wantQuota {
			return nil, scopeKey
		}

		// Load existing v2 bucket state and merge incoming observations in memory so EVERY non-isolated
		// render frame immediately adopts the arbitrated winning buckets.
		existingBuckets, hasExisting := arbStore.LoadArbitratedState(scopeKey, nowUTC)
		if !hasExisting && hostID == "claude" && scopeKey == "provider-anthropic" {
			existingBuckets, _ = arbStore.LoadArbitratedState("claude", nowUTC)
		}

		if len(incomingObs) > 0 {
			projected := projectMergedQuotaBuckets(existingBuckets, incomingObs, nowUnix, int64(ttl.Seconds()))
			if len(projected) > 0 {
				state.Quotas = projected
			}
			if allowWrite {
				obsCopy := append([]hud.QuotaObservation(nil), incomingObs...)
				stateCheck := cloneCanonicalState(*state)
				commit := func() {
					// Re-verify Agy live complete lines right before writing named subscription snapshot!
					if hostID == "agy" && agyVerifier != nil {
						vCtx, vCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
						okNonBYOM, sawBYOM := agyVerifier.VerifyAgyCompleteNonBYOM(vCtx, &stateCheck)
						vCancel()
						if sawBYOM || !okNonBYOM {
							return
						}
					}
					if _, qErr := arbStore.SaveArbitrated(scopeKey, obsCopy, nowUTC); qErr != nil {
						s.recordPersistenceError("quota_snapshot.save_arbitrated", qErr)
					}
				}
				if deferCommit {
					return commit, scopeKey
				}
				commit()
			}
			return nil, scopeKey
		}

		if wantQuota {
			if fresh, ok := s.quotaSnap.LoadFresh(scopeKey, nowUTC); ok {
				state.Quotas = fresh
			} else if hostID == "claude" && scopeKey == "provider-anthropic" {
				if fresh, ok := s.quotaSnap.LoadFresh("claude", nowUTC); ok {
					state.Quotas = fresh
				}
			}
		}
		return nil, scopeKey
	}

	// Fallback legacy QuotaSnapshotStore path.
	if len(state.Quotas) > 0 {
		if allowWrite {
			obsAt := nowUTC
			if state.QuotaObservedAtUnix > 0 {
				obsAt = time.Unix(state.QuotaObservedAtUnix, 0).UTC()
			}
			quotasCopy := append([]hud.QuotaBucket(nil), state.Quotas...)
			commit := func() {
				saveQuotaWithObserved(s.quotaSnap, scopeKey, quotasCopy, obsAt, nowUTC)
				if hostID == "claude" && scopeKey == "provider-anthropic" {
					saveQuotaWithObserved(s.quotaSnap, "claude", quotasCopy, obsAt, nowUTC)
				}
			}
			if deferCommit {
				return commit, scopeKey
			}
			commit()
		}
		return nil, scopeKey
	}

	if _, wantQuota := activeSet["quota"]; wantQuota {
		if fresh, ok := s.quotaSnap.LoadFresh(scopeKey, nowUTC); ok {
			state.Quotas = fresh
		} else if hostID == "claude" && scopeKey == "provider-anthropic" {
			if fresh, ok := s.quotaSnap.LoadFresh("claude", nowUTC); ok {
				state.Quotas = fresh
			}
		}
	}
	return nil, scopeKey
}

func quotaBucketsToObservations(buckets []hud.QuotaBucket, observedAtUnix, nowUnix int64) []hud.QuotaObservation {
	if len(buckets) == 0 {
		return nil
	}
	out := make([]hud.QuotaObservation, 0, len(buckets))
	for _, b := range buckets {
		id := strings.TrimSpace(b.ID)
		if id == "" {
			continue
		}
		srcKind := hud.QuotaSourcePassive
		if b.Authoritative {
			srcKind = hud.QuotaSourceAuthoritative
		} else if observedAtUnix > 0 {
			srcKind = hud.QuotaSourceExplicit
		}
		resetSrc := b.ResetSource
		effResetAt := b.ResetAtUnix
		if resetSrc == "" {
			if effResetAt > 0 {
				resetSrc = "absolute"
			} else if b.ResetInSec > 0 {
				resetSrc = "relative"
			}
		}
		if resetSrc == "relative" && observedAtUnix > 0 && b.ResetInSec > 0 && effResetAt == 0 {
			effResetAt = observedAtUnix + b.ResetInSec
		}
		obs := hud.NormalizeQuotaObservation(hud.QuotaObservation{
			BucketID:         id,
			Label:            b.Label,
			SourceKind:       srcKind,
			ObservedAtUnix:   observedAtUnix,
			SavedAtUnix:      nowUnix,
			ResetSource:      resetSrc,
			ResetAtUnix:      b.ResetAtUnix,
			EffectiveResetAt: effResetAt,
			UsedPct:          b.Ratio.UsedPct,
			HasPct:           b.Ratio.HasPct,
			Used:             b.Ratio.Used,
			Limit:            b.Ratio.Limit,
			HasLimit:         b.Ratio.HasLimit,
			LeftText:         b.Ratio.LeftText,
			Unit:             b.Ratio.Unit,
			ResetInSec:       b.ResetInSec,
			ResetText:        b.ResetText,
		})
		out = append(out, obs)
	}
	return out
}

func projectMergedQuotaBuckets(
	existing map[string]hud.QuotaBucketState,
	incoming []hud.QuotaObservation,
	nowUnix int64,
	ttlSec int64,
) []hud.QuotaBucket {
	byID := make(map[string]hud.QuotaBucketState, len(existing)+len(incoming))
	for id, st := range existing {
		stCopy := st
		stCopy.Observations = append([]hud.QuotaObservation(nil), st.Observations...)
		if st.ExpiredPassiveHashes != nil {
			stCopy.ExpiredPassiveHashes = make(map[string]int64, len(st.ExpiredPassiveHashes))
			for k, v := range st.ExpiredPassiveHashes {
				stCopy.ExpiredPassiveHashes[k] = v
			}
		}
		byID[id] = stCopy
	}
	for _, obs := range incoming {
		st := byID[obs.BucketID]
		// Reject replayed expired timeless passive observations recorded in ExpiredPassiveHashes.
		if obs.SourceKind == hud.QuotaSourcePassive && obs.ObservedAtUnix == 0 && len(st.ExpiredPassiveHashes) > 0 {
			pf := hud.QuotaObservationPassiveFingerprint(obs)
			if expAt, blocked := st.ExpiredPassiveHashes[pf]; blocked && nowUnix-expAt <= hud.QuotaExpiredPassiveRetention {
				continue
			}
		}
		st.Observations = append(st.Observations, obs)
		byID[obs.BucketID] = st
	}

	var projected []hud.QuotaBucket
	for id, st := range byID {
		tolSec := hud.QuotaClusterToleranceSec(id)
		bounded := hud.BoundQuotaObservations(st.Observations, nowUnix, ttlSec, tolSec)
		if b, ok := hud.ProjectQuotaBucket(bounded, nowUnix, ttlSec, tolSec); ok {
			projected = append(projected, b)
		}
	}
	// Deterministic bucket order.
	for i := 1; i < len(projected); i++ {
		for j := i; j > 0; j-- {
			oi, oj := hud.QuotaBucketOrder(projected[j-1].ID), hud.QuotaBucketOrder(projected[j].ID)
			if oj < oi || (oj == oi && projected[j].ID < projected[j-1].ID) {
				projected[j-1], projected[j] = projected[j], projected[j-1]
			} else {
				break
			}
		}
	}
	return projected
}

func saveQuotaWithObserved(store port.QuotaSnapshotStore, scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) {
	if obsStore, ok := store.(observedQuotaSnapshotStore); ok {
		_ = obsStore.SaveObserved(scopeKey, quotas, observedAt, now)
		return
	}
	_ = store.Save(scopeKey, quotas, now)
}

func needsTranscriptForCost(hostID string, state hud.CanonicalState, effProfile config.Profile, costResolver *CostResolver) bool {
	if !effProfile.CostEnabled() {
		return false
	}
	costMode := strings.ToLower(strings.TrimSpace(effProfile.Cost.Source))
	if costMode == "catalog" {
		return true
	}
	if state.Cost == nil || !state.Cost.HasSession {
		return true
	}
	if len(effProfile.Pricing.ChannelMultipliers) > 0 {
		return true
	}
	for _, ov := range effProfile.Pricing.Overrides {
		if ov.Input != nil || ov.Output != nil || ov.CacheRead != nil || ov.CacheWrite5m != nil || ov.CacheWrite1h != nil {
			return true
		}
	}
	// Third-party gateway host requires per-model breakdown.
	if gw := strings.ToLower(strings.TrimSpace(state.GatewayHost)); gw != "" && !isOfficialGatewayHost(gw) {
		return true
	}
	// Model ID with explicit gateway prefix (e.g. openrouter/..., bedrock/...) requires per-model breakdown.
	modelID := strings.ToLower(strings.TrimSpace(state.Model.ID))
	if strings.Contains(modelID, "/") {
		return true
	}
	// Non-known official Claude model requires transcript breakdown on Claude host.
	if hostID == "claude" && modelID != "" && !strings.HasPrefix(modelID, "claude-") {
		return true
	}
	// Persisted CostState with unknown model requires transcript breakdown to retry pricing.
	if costResolver != nil && costResolver.HasUnknownModel(hostID, state.Workspace.SessionID) {
		return true
	}
	return false
}

func isOfficialGatewayHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "", "api.anthropic.com", "api.openai.com", "generativelanguage.googleapis.com":
		return true
	default:
		return false
	}
}

func shouldConditionallyRunTranscript(
	hostID string,
	state hud.CanonicalState,
	effProfile config.Profile,
	activeSet map[string]struct{},
	widthBudget int,
	costResolver *CostResolver,
) bool {
	hasSource := strings.TrimSpace(state.Workspace.TranscriptPath) != "" ||
		(hostID == "agy" && strings.TrimSpace(state.Workspace.SessionID) != "") ||
		(hostID == "codex" && strings.TrimSpace(state.Workspace.SessionID) != "")
	if !hasSource {
		return false
	}
	if hostID == "agy" {
		// Layout-independent Agy !SawBYOM gate: whenever quota segment is active OR stdin carries inline quota buckets,
		// transcript MUST run to verify !SawBYOM before allowing subscription display/write/sync!
		_, wantQuota := activeSet["quota"]
		if !strings.EqualFold(strings.TrimSpace(state.BillingMode), "api") && (wantQuota || len(state.Quotas) > 0) {
			return true
		}
	}
	if _, wantCtx := activeSet["context"]; wantCtx && (state.Context.UsedUnknown ||
		(state.Context.Used == 0 && !state.Context.HasPct) ||
		(hostID == "codex" && state.Context.Used == 0) ||
		state.Context.Limit == 0) {
		return true
	}
	if _, wantCost := activeSet["cost"]; wantCost && needsTranscriptForCost(hostID, state, effProfile, costResolver) {
		return true
	}
	if hostID == "claude" && !effProfile.IsNarrow(widthBudget) {
		if _, wantModel := activeSet["model"]; wantModel &&
			state.Model.EffortSource != "stdin" &&
			strings.TrimSpace(state.Workspace.TranscriptPath) != "" {
			return true
		}
	}
	return false
}

func hasSegmentOverlap(required []string, active map[string]struct{}) bool {
	for _, seg := range required {
		if _, ok := active[seg]; ok {
			return true
		}
	}
	return false
}

func hasAnyCustomActive(specs map[string]config.CustomSegmentSpec, active map[string]struct{}) bool {
	for id := range specs {
		if _, ok := active["custom:"+id]; ok {
			return true
		}
	}
	return false
}

func sanitizeStateModelIdentifiers(state *hud.CanonicalState, alreadySanitized bool) {
	if state == nil {
		return
	}
	sanitize := layout.SanitizeExternalModelIdentifier
	if alreadySanitized {
		sanitize = layout.EnsureInternalModelSanitized
	}
	state.Model.ID = sanitize(state.Model.ID, "model")
	state.Model.DisplayName = sanitize(state.Model.DisplayName, "model")
	state.Model.Provider = sanitize(state.Model.Provider, "provider")
	state.Model.Effort = layout.RedactText(state.Model.Effort)
	state.Model.Thinking = layout.RedactText(state.Model.Thinking)
	state.Model.RouteTag = layout.RedactText(state.Model.RouteTag)
	if len(state.ModelUsage) > 0 {
		next := make(map[string]hud.ModelTokenUsage, len(state.ModelUsage))
		for k, v := range state.ModelUsage {
			sk := sanitize(k, "model")
			if sk == "" {
				continue
			}
			if prev, exists := next[sk]; exists {
				next[sk] = prev.Add(v)
			} else {
				next[sk] = v
			}
		}
		state.ModelUsage = next
	}
}

func cloneStateForCollector(s hud.CanonicalState) hud.CanonicalState {
	return hud.CanonicalState{
		HostID:             s.HostID,
		WidthBudget:        s.WidthBudget,
		BillingMode:        s.BillingMode,
		CostEnabled:        s.CostEnabled,
		PersistedSourceGen: s.PersistedSourceGen,
		Model:              s.Model,
		Context:            s.Context,
		Workspace:          s.Workspace,
		DurationSec:        s.DurationSec,
	}
}

func mergeCollectorResult(dst, src *hud.CanonicalState) {
	if dst.Workspace.TranscriptPath == "" && src.Workspace.TranscriptPath != "" {
		dst.Workspace.TranscriptPath = src.Workspace.TranscriptPath
	}
	if strings.EqualFold(src.BillingMode, "api") && !strings.EqualFold(dst.BillingMode, "api") {
		dst.BillingMode = "api"
		if strings.EqualFold(dst.HostID, "agy") {
			dst.Quotas = nil
		}
	}
	if src.TranscriptComplete {
		dst.TranscriptComplete = true
	}
	if src.SourceGen > dst.SourceGen {
		dst.SourceGen = src.SourceGen
	}
	if src.SourceGenUnanchored {
		dst.SourceGenUnanchored = true
	}
	if src.AgyDB != nil {
		dst.AgyDB = hud.CloneAgyDBTelemetry(src.AgyDB)
	}
	if src.HasRolloutContext {
		dst.RolloutContextUsed = src.RolloutContextUsed
		dst.RolloutContextLimit = src.RolloutContextLimit
		dst.RolloutContextEstimated = src.RolloutContextEstimated
		dst.RolloutContextModel = src.RolloutContextModel
		dst.RolloutContextCompactions = src.RolloutContextCompactions
		dst.RolloutContextOffset = src.RolloutContextOffset
		dst.RolloutPrefixFullSHA256 = src.RolloutPrefixFullSHA256
		dst.HasRolloutContext = true
	}
	if src.HostContextHints != nil && src.HostContextHints.CodexWindowIsUsable {
		if dst.HostContextHints == nil {
			dst.HostContextHints = &hud.HostContextHints{}
		}
		dst.HostContextHints.CodexWindowIsUsable = true
	}
	if strings.EqualFold(dst.HostID, "agy") {
		// For Agy, skip the entire generic src.Context copy block so SWR-cached
		// Used/Limit/UsedPct/HasPct/PctSource/LimitSource never leak across models/requests.
		isExplicitHostZero := (dst.Context.HasHostUsed && dst.Context.Used == 0) ||
			(dst.Context.HasHostUsedPct && dst.Context.HostUsedPct == 0) ||
			(dst.Context.HasPct && dst.Context.PctSource == "host" && dst.Context.UsedPct == 0)
		if !isExplicitHostZero &&
			!dst.Context.HasHostUsed &&
			(dst.Context.UsedUnknown || (dst.Context.Used == 0 && !dst.Context.HasPct)) &&
			src.TranscriptContextUsed > 0 &&
			hud.IsAgyModelCompatible(dst.Model.ID, dst.Model.DisplayName, src.TranscriptContextModel) {
			dst.Context.Used = src.TranscriptContextUsed
			dst.Context.UsedUnknown = false
			dst.Context.Estimated = src.TranscriptContextEstimated
			dst.Context.UsedSource = "transcript"
			dst.Context.TranscriptModelFamily = hud.CanonicalAgyModelFamily(src.TranscriptContextModel)
		}
	} else {
		if (dst.Context.UsedUnknown || dst.Context.Used == 0) && src.Context.Estimated && !src.Context.UsedUnknown && src.Context.Used > 0 {
			dst.Context.Used = src.Context.Used
			dst.Context.UsedUnknown = false
			dst.Context.Estimated = true
			dst.Context.HasHostUsed = src.Context.HasHostUsed
			if src.Context.HasPct && src.Context.PctSource == "derived" {
				dst.Context.UsedPct = src.Context.UsedPct
				dst.Context.HasPct = true
				dst.Context.PctSource = "derived"
			}
		} else if (dst.Context.UsedUnknown || (dst.Context.Used == 0 && !dst.Context.HasPct)) && !src.Context.UsedUnknown && src.Context.Used > 0 {
			wasUnknown := dst.Context.UsedUnknown
			dst.Context.Used = src.Context.Used
			dst.Context.UsedUnknown = false
			dst.Context.Estimated = src.Context.Estimated
			if wasUnknown && src.Context.HasPct && src.Context.PctSource == "derived" {
				dst.Context.UsedPct = src.Context.UsedPct
				dst.Context.HasPct = true
				dst.Context.PctSource = "derived"
			}
		}
		if src.Context.Limit > 0 && (dst.Context.Limit == 0 || ((dst.Context.LimitSource == "builtin" || dst.Context.LimitSource == "provisional") && src.Context.LimitSource == "host")) {
			dst.Context.Limit = src.Context.Limit
			dst.Context.HasLimit = src.Context.HasLimit
			if src.Context.LimitSource != "" {
				dst.Context.LimitSource = src.Context.LimitSource
			}
			if dst.Context.PctSource != "host" && src.Context.HasPct && src.Context.PctSource == "derived" {
				dst.Context.UsedPct = src.Context.UsedPct
				dst.Context.HasPct = true
				dst.Context.PctSource = "derived"
			}
		}
		if !dst.Context.HasPct && src.Context.HasPct {
			dst.Context.UsedPct = src.Context.UsedPct
			dst.Context.HasPct = true
			if dst.Context.PctSource == "" && src.Context.PctSource != "" {
				dst.Context.PctSource = src.Context.PctSource
			}
		}
		if dst.Context.Unit == "" && src.Context.Unit != "" {
			dst.Context.Unit = src.Context.Unit
		}
	}
	if src.Model.EffortSource == "transcript" && dst.Model.EffortSource != "stdin" {
		dst.Model.EffortSource = "transcript"
		dst.Model.ExplicitEffortDisabled = src.Model.ExplicitEffortDisabled
		dst.Model.Effort = src.Model.Effort
	} else if src.Model.ExplicitEffortDisabled && !dst.Model.ExplicitEffortDisabled {
		dst.Model.ExplicitEffortDisabled = true
		dst.Model.Effort = ""
	} else if dst.Model.Effort == "" && !dst.Model.ExplicitEffortDisabled && src.Model.Effort != "" {
		dst.Model.Effort = src.Model.Effort
	}

	if src.Git != nil {
		g := *src.Git
		dst.Git = &g
	}
	if src.Tokens != nil {
		if dst.Tokens == nil {
			t := *src.Tokens
			if src.Tokens.CacheRatio != nil {
				cr := *src.Tokens.CacheRatio
				t.CacheRatio = &cr
			}
			dst.Tokens = &t
		} else {
			// Copy all Layer 1 accounting dimensions coherently as one atomic tuple so stale
			// UncachedInput from a losing source NEVER lingers into aggregate CostResolver pricing.
			srcCache := src.Tokens.CacheRead + src.Tokens.CacheWrite
			dstCache := dst.Tokens.CacheRead + dst.Tokens.CacheWrite
			srcWins := src.Tokens.Total > dst.Tokens.Total ||
				(src.Tokens.Total == dst.Tokens.Total && srcCache > dstCache) ||
				(src.Tokens.Total >= dst.Tokens.Total && src.Tokens.HasUncachedInput && !dst.Tokens.HasUncachedInput)
			if srcWins {
				dst.Tokens.Total = src.Tokens.Total
				dst.Tokens.UncachedInput = src.Tokens.UncachedInput
				dst.Tokens.HasUncachedInput = src.Tokens.HasUncachedInput
				dst.Tokens.Input = src.Tokens.Input
				dst.Tokens.Output = src.Tokens.Output
				dst.Tokens.CacheRead = src.Tokens.CacheRead
				dst.Tokens.CacheWrite = src.Tokens.CacheWrite
				dst.Tokens.Reasoning = src.Tokens.Reasoning
				dst.Tokens.CacheHot = false
				dst.Tokens.CacheRatio = nil
				if dst.Tokens.CacheRead > 0 && dst.Tokens.Input > 0 {
					pct := float64(dst.Tokens.CacheRead) * 100.0 / float64(dst.Tokens.Input)
					if pct > 100 {
						pct = 100
					}
					pct = math.Round(pct*10) / 10
					dst.Tokens.CacheHot = true
					dst.Tokens.CacheRatio = &hud.MetricRatio{
						Used:     dst.Tokens.CacheRead,
						Limit:    dst.Tokens.Input,
						HasLimit: false,
						UsedPct:  pct,
						HasPct:   true,
					}
				}
			}
			if src.Tokens.TurnDelta > 0 {
				dst.Tokens.TurnDelta = src.Tokens.TurnDelta
			}
			if src.Tokens.SpeedTokSec > 0 {
				dst.Tokens.SpeedTokSec = src.Tokens.SpeedTokSec
			}
		}
	}
	if src.Speed != nil {
		sp := *src.Speed
		dst.Speed = &sp
	}
	if len(src.ModelUsage) > 0 {
		if dst.ModelUsage == nil {
			dst.ModelUsage = make(map[string]hud.ModelTokenUsage, len(src.ModelUsage))
		}
		for k, v := range src.ModelUsage {
			dst.ModelUsage[k] = v
		}
	}
	if src.Cost != nil && src.Cost.HasSession && (dst.Cost == nil || !dst.Cost.HasSession) {
		c := *src.Cost
		dst.Cost = &c
	}
	if dst.DurationSec == 0 && src.DurationSec > 0 {
		dst.DurationSec = src.DurationSec
	}
	if len(src.Tools) > 0 {
		dst.Tools = append([]hud.ToolChip(nil), src.Tools...)
	}
	if src.Activity != nil {
		a := *src.Activity
		if a.TranscriptSeenIDs != nil {
			a.TranscriptSeenIDs = append([]string(nil), src.Activity.TranscriptSeenIDs...)
		}
		if dst.Activity == nil {
			dst.Activity = &a
		} else {
			if a.ToolsCompleted > dst.Activity.ToolsCompleted {
				dst.Activity.ToolsCompleted = a.ToolsCompleted
			}
			if a.MCPCompleted > dst.Activity.MCPCompleted {
				dst.Activity.MCPCompleted = a.MCPCompleted
			}
			if a.MCPErrors > dst.Activity.MCPErrors {
				dst.Activity.MCPErrors = a.MCPErrors
			}
			if a.AgentsCompleted > dst.Activity.AgentsCompleted {
				dst.Activity.AgentsCompleted = a.AgentsCompleted
			}
			if a.TranscriptLastTsMs > dst.Activity.TranscriptLastTsMs {
				dst.Activity.TranscriptLastTsMs = a.TranscriptLastTsMs
				dst.Activity.TranscriptSeenIDs = a.TranscriptSeenIDs
			}
		}
	}
	if src.Agents != nil {
		if dst.Agents == nil || len(src.Agents.Items) > 0 || src.Agents.Total > dst.Agents.Total || src.Agents.Running != dst.Agents.Running {
			a := *src.Agents
			a.Roles = append([]string(nil), src.Agents.Roles...)
			a.Items = append([]hud.AgentItem(nil), src.Agents.Items...)
			dst.Agents = &a
		}
	}
	if src.Tasks != nil {
		if dst.Tasks == nil || len(src.Tasks.Items) > 0 || src.Tasks.Total > dst.Tasks.Total || src.Tasks.Done > dst.Tasks.Done {
			t := *src.Tasks
			t.Items = append([]hud.TaskItem(nil), src.Tasks.Items...)
			if dst.Tasks != nil {
				if t.Background == 0 && dst.Tasks.Background > 0 {
					t.Background = dst.Tasks.Background
				}
				if t.ArtifactCount == 0 && dst.Tasks.ArtifactCount > 0 {
					t.ArtifactCount = dst.Tasks.ArtifactCount
				}
			}
			dst.Tasks = &t
		}
	}
	if src.MCP != nil {
		if dst.MCP == nil {
			dst.MCP = &hud.MCPInfo{}
		}
		// Merge UsedServers (bounded 16, deduped, redacted).
		if len(src.MCP.UsedServers) > 0 {
			dst.MCP.UsedServers = mergeMCPServerListBounded(src.MCP.UsedServers, dst.MCP.UsedServers, maxMergedMCPServers)
		}
		// Merge ConfiguredServers: host-reported names (e.g. Pi) take priority over workspace .mcp.json.
		// If a legacy count-only host payload already reported an authoritative ServerCount larger than
		// .mcp.json's subset, preserve the authoritative count without overwriting with the smaller subset.
		if len(dst.MCP.ConfiguredServers) == 0 && len(src.MCP.ConfiguredServers) > 0 {
			preserveLegacyHostCount := dst.MCP.ServerCount > 0 && len(src.MCP.ConfiguredServers) < dst.MCP.ServerCount
			if !preserveLegacyHostCount {
				dst.MCP.ConfiguredServers = mergeMCPServerListBounded(src.MCP.ConfiguredServers, nil, maxMergedMCPServers)
				if dst.MCP.ServerCount < len(dst.MCP.ConfiguredServers) {
					dst.MCP.ServerCount = len(dst.MCP.ConfiguredServers)
				}
			}
		}
		if dst.MCP.ServerCount == 0 && src.MCP.ServerCount > 0 {
			dst.MCP.ServerCount = src.MCP.ServerCount
		}
		if src.MCP.ErrorCount > dst.MCP.ErrorCount {
			dst.MCP.ErrorCount = src.MCP.ErrorCount
		}
	}
	if src.Env != nil {
		if dst.Env == nil {
			dst.Env = &hud.EnvInfo{}
		}
		if src.Env.SandboxKnown {
			dst.Env.SandboxKnown = true
			dst.Env.SandboxOn = src.Env.SandboxOn
		}
		if src.Env.RuleFiles > 0 {
			dst.Env.RuleFiles = src.Env.RuleFiles
		}
		if src.Env.HookCount > 0 {
			dst.Env.HookCount = src.Env.HookCount
		}
	}
	if src.Memory != nil {
		m := *src.Memory
		dst.Memory = &m
	}
	if src.Session != nil {
		if dst.Session == nil {
			dst.Session = &hud.SessionMeta{}
		}
		if src.Session.Compactions > 0 {
			dst.Session.Compactions = src.Session.Compactions
		}
		if dst.Session.Title == "" && src.Session.Title != "" {
			dst.Session.Title = src.Session.Title
		}
	}
	if len(src.Custom) > 0 {
		if dst.Custom == nil {
			dst.Custom = make(map[string]string, len(src.Custom))
		}
		for k, v := range src.Custom {
			dst.Custom[k] = v
		}
	}
}

var (
	_ port.RenderUseCase               = (*RenderService)(nil)
	_ port.RenderWithMetaUseCase       = (*RenderService)(nil)
	_ port.DeferredCommitRenderUseCase = (*RenderService)(nil)
)
