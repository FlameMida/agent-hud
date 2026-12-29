package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/mcp"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/agydb"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	gitcol "github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/sysmem"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	pricingadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	syncadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/sync"
	updateadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/update"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	stdinFirstByteTimeout = 250 * time.Millisecond
	stdinTotalTimeout     = 350 * time.Millisecond
	renderTotalTimeout    = 850 * time.Millisecond
	maxStdinBytes         = 4 << 20 // 4 MiB
	gitCmdTimeout         = 200 * time.Millisecond
	quotaSnapshotTTL      = 5 * time.Minute
)

// Version is overridden at build time via -ldflags.
var Version = "2.1.0"

// Deps holds explicitly injected use cases for the CLI inbound adapter.
type Deps struct {
	Render            port.RenderUseCase
	Preview           port.PreviewUseCase
	Config            port.ConfigUseCase
	Init              port.InitUseCase
	Uninstall         port.UninstallUseCase
	Doctor            port.DoctorUseCase
	Repair            port.RepairUseCase
	Wire              port.WireUseCase
	Inspect           port.InspectUseCase
	Sync              port.SyncUseCase
	Path              port.PathUseCase
	Update            port.UpdateUseCase
	PathConfigurator  port.PathConfigurator
	BinaryInstaller   port.BinaryInstaller
	Translator        port.Translator
	ConfigStore       port.ConfigStore
	Ledger            port.LedgerStore
	CostState         port.CostStateStore
	SWRFlusher        port.Flusher
	QueueFlushers     []port.Flusher
	Flushers          []port.Flusher
	PersistenceErrors port.PersistenceErrorRecorder
	IsTTY             func(in io.Reader, out io.Writer) bool
	RunStudio         func(ctx context.Context, deps tui.Deps, opts tui.StudioOptions, in io.Reader, out io.Writer) (bool, error)
	RunWizard         func(ctx context.Context, deps tui.Deps, opts tui.WizardOptions, in io.Reader, out io.Writer) (tui.WizardResult, error)
	RunInspect        func(ctx context.Context, deps tui.Deps, opts tui.InspectOptions, in io.Reader, out io.Writer) error
}

// RunnerOption customizes the shared dependency graph built by NewDefaultRunnerWithOptions.
type RunnerOption func(*runnerOptions)

type runnerOptions struct {
	pathConfigurator  port.PathConfigurator
	pathOpts          []paths.PathOption
	binaryOpts        []paths.BinaryOption
	cleanerOpts       []paths.UninstallCleanerOption
	updateFetcherOpts []updateadapter.FetcherOption
	trustedExePath    string
}

// WithTrustedExecutablePath overrides the startup executable path captured by background sync and update triggers.
func WithTrustedExecutablePath(exePath string) RunnerOption {
	return func(o *runnerOptions) { o.trustedExePath = exePath }
}

// WithUpdateFetcherOptions appends FetcherOption overrides for HTTPFetcher constructed by NewDefaultRunnerWithOptions.
func WithUpdateFetcherOptions(opts ...updateadapter.FetcherOption) RunnerOption {
	return func(o *runnerOptions) { o.updateFetcherOpts = append(o.updateFetcherOpts, opts...) }
}

// WithPathConfigurator injects a shared PathConfigurator across all CLI services.
func WithPathConfigurator(pc port.PathConfigurator) RunnerOption {
	return func(o *runnerOptions) { o.pathConfigurator = pc }
}

// WithPathOptions appends PathOption overrides for the shared PathManager constructed by NewDefaultRunnerWithOptions.
func WithPathOptions(opts ...paths.PathOption) RunnerOption {
	return func(o *runnerOptions) { o.pathOpts = append(o.pathOpts, opts...) }
}

// WithBinaryOptions appends BinaryOption overrides for BinaryManager constructed by NewDefaultRunnerWithOptions.
func WithBinaryOptions(opts ...paths.BinaryOption) RunnerOption {
	return func(o *runnerOptions) { o.binaryOpts = append(o.binaryOpts, opts...) }
}

// WithUninstallCleanerOptions appends UninstallCleanerOption overrides for UninstallCleaner.
func WithUninstallCleanerOptions(opts ...paths.UninstallCleanerOption) RunnerOption {
	return func(o *runnerOptions) { o.cleanerOpts = append(o.cleanerOpts, opts...) }
}

// Runner dispatches agent-hud CLI subcommands.
type Runner struct {
	deps Deps
}

// NewRunner constructs a CLI runner with injected use cases.
func NewRunner(deps Deps) *Runner {
	return &Runner{deps: deps}
}

type renderPipeline struct {
	cfgStore            *jsonc.Store
	fileCache           *cache.FileCache
	ledger              *cache.CostLedger
	costState           *cache.CostStateStore
	pricingCatalog      *pricingadapter.CatalogStore
	costResolver        *app.CostResolver
	quotaSnap           *cache.QuotaSnapshotStore
	sessionSnap         port.SessionSnapshotStore
	hookStore           *cache.HookEventStore
	updStateStore       *updateadapter.StateStore
	syncTrigger         *syncadapter.BackgroundTrigger
	updateTrigger       *syncadapter.BackgroundUpdateTrigger
	collectors          []port.Collector
	agyConvRootResolver port.AgyConvRootResolver
	renderSvc           *app.RenderService
	builder             *layout.Builder
	emitter             port.TargetEmitter
	uiEmitter           port.TargetEmitter
	tr                  port.Translator
	swrFlusher          port.Flusher
	queueFlushers       []port.Flusher
	flushers            []port.Flusher
	persistenceErrors   port.PersistenceErrorRecorder
}

// buildRenderPipeline is the unified render assembly shared by NewDefaultRunner and newFastRenderRunner.
// When longLived is true (daemon/mcp), it performs startup orphan sweeping and mounts SWRCoordinator,
// AsyncCommitQueue, AsyncSessionSnapshotStore, and non-blocking in-memory CostLedger hot-path updates.
func buildRenderPipeline(env map[string]string, singleHost string, longLived bool, trustedExeOverride ...string) *renderPipeline {
	hosts := make(map[string]port.HostNormalizer, 4)
	switch strings.ToLower(strings.TrimSpace(singleHost)) {
	case "claude":
		hosts["claude"] = claude.NewNormalizer()
	case "agy":
		hosts["agy"] = agy.NewNormalizer()
	case "pi":
		hosts["pi"] = pi.NewNormalizer()
	case "codex":
		hosts["codex"] = codex.NewNormalizer()
	default:
		hosts["claude"] = claude.NewNormalizer()
		hosts["agy"] = agy.NewNormalizer()
		hosts["pi"] = pi.NewNormalizer()
		hosts["codex"] = codex.NewNormalizer()
	}

	cfgDir := paths.ConfigDir(env)
	cacheDir := paths.CacheDir(env)
	dataDir := paths.DataDir(env)

	if longLived {
		_ = paths.SweepOrphans(paths.SweepDirs{
			CacheDir:  cacheDir,
			DataDir:   dataDir,
			ConfigDir: cfgDir,
		}, time.Now())
	}

	emitter := ansi.NewEmitter()
	uiEmitter := uitree.NewEmitter()
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	ledger.SetPolicyVerifier(cfgStore)
	costState := cache.NewCostStateStore(cacheDir)
	pricingCatalog := pricingadapter.NewCatalogStore(cacheDir)
	costResolver := app.NewCostResolver(pricingCatalog, costState, ledger)
	costResolver.SetCacheLeaseAcquirer(paths.NewCacheLeaseAcquirer(cacheDir))
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, quotaSnapshotTTL)
	hookStore := cache.NewHookEventStore(cacheDir)
	diskSessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	exeOverride := ""
	if len(trustedExeOverride) > 0 {
		exeOverride = trustedExeOverride[0]
	}
	trustedExe := syncadapter.ResolveCurrentTrustedExecutable(exeOverride, os.Executable)
	syncTrigger := syncadapter.NewBackgroundTrigger(trustedExe, env)
	updateTrigger := syncadapter.NewBackgroundUpdateTrigger(trustedExe, env)
	updStateStore := updateadapter.NewStateStore(cacheDir)
	var sessionSnap port.SessionSnapshotStore = diskSessionSnap
	var swrFlusher port.Flusher
	var queueFlushers []port.Flusher
	var flushers []port.Flusher
	builder := layout.NewBuilder(tr)

	collectors := []port.Collector{
		gitcol.NewCollector(fileCache, gitCmdTimeout),
		transcript.NewCollector(fileCache, transcript.WithEnv(env)),
		agydb.NewCollector(fileCache, agydb.WithEnv(env)),
		workspace.NewCollector(fileCache),
		sysmem.NewCollector(fileCache),
	}

	agyConvRootResolver := func(_ map[string]string) (string, bool) {
		cliDir := paths.AgyCLIConfigDir(env)
		if cliDir == "" {
			return "", false
		}
		rawConv := filepath.Join(cliDir, "conversations")
		if canon, err := paths.ResolveCanonicalTarget(rawConv); err == nil && canon != "" {
			return canon, true
		}
		return filepath.Clean(rawConv), true
	}

	stagingFactory := func() port.StagingCacheStore {
		return cache.NewStagingCacheStore(fileCache)
	}

	if longLived {
		persistenceTracker := app.NewPersistenceErrorTracker(64)
		ledger.SetInMemoryHotPath(true)
		ledger.SetPersistenceErrorRecorder(persistenceTracker)
		costResolver.SetPersistenceErrorRecorder(persistenceTracker)
		asyncSnap := cache.NewAsyncSessionSnapshotStore(diskSessionSnap, time.Now)
		asyncSnap.SetPersistenceErrorRecorder(persistenceTracker)
		sessionSnap = asyncSnap
		swr := app.NewSWRCoordinator(collectors, time.Now)
		commitQueue := app.NewAsyncCommitQueue(context.Background(), 64)
		commitQueue.SetPersistenceErrorRecorder(persistenceTracker)
		swrFlusher = swr
		// Drain commitQueue BEFORE closing asyncSnap so commitQueue's saveSnap() is flushed;
		// always invoke asyncSnap.Close even if commitQueue timed out so no late drainKey can spawn.
		queueFlushers = []port.Flusher{app.FlusherFunc(func(ctx context.Context) error {
			err1 := commitQueue.FlushContext(ctx)
			err2 := asyncSnap.Close(ctx)
			if err1 != nil {
				return err1
			}
			return err2
		})}

		renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, emitter, tr)
		renderSvc.SetCustomSegmentRunner(custom.NewRunner(fileCache))
		renderSvc.SetNamedEmitter("uitree", uiEmitter)
		renderSvc.SetSessionSnapshotStore(sessionSnap)
		renderSvc.SetHookEventStore(hookStore)
		renderSvc.SetSWRCoordinator(swr)
		renderSvc.SetCostResolver(costResolver)
		renderSvc.SetSyncTrigger(syncTrigger)
		renderSvc.SetUpdateSupport(Version, updStateStore, updateTrigger)
		renderSvc.SetCommitQueue(commitQueue)
		renderSvc.SetStagingFactory(stagingFactory)
		renderSvc.SetAgyConvRootResolver(agyConvRootResolver)
		renderSvc.SetPersistenceErrorRecorder(persistenceTracker)

		return &renderPipeline{
			cfgStore:            cfgStore,
			fileCache:           fileCache,
			ledger:              ledger,
			costState:           costState,
			pricingCatalog:      pricingCatalog,
			costResolver:        costResolver,
			quotaSnap:           quotaSnap,
			sessionSnap:         sessionSnap,
			hookStore:           hookStore,
			updStateStore:       updStateStore,
			syncTrigger:         syncTrigger,
			updateTrigger:       updateTrigger,
			collectors:          collectors,
			agyConvRootResolver: agyConvRootResolver,
			renderSvc:           renderSvc,
			builder:             builder,
			emitter:             emitter,
			uiEmitter:           uiEmitter,
			tr:                  tr,
			swrFlusher:          swrFlusher,
			queueFlushers:       queueFlushers,
			flushers:            flushers,
			persistenceErrors:   persistenceTracker,
		}
	}

	renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, emitter, tr)
	renderSvc.SetCustomSegmentRunner(custom.NewRunner(fileCache))
	renderSvc.SetNamedEmitter("uitree", uiEmitter)
	renderSvc.SetSessionSnapshotStore(sessionSnap)
	renderSvc.SetHookEventStore(hookStore)
	renderSvc.SetCostResolver(costResolver)
	renderSvc.SetSyncTrigger(syncTrigger)
	renderSvc.SetUpdateSupport(Version, updStateStore, updateTrigger)
	renderSvc.SetStagingFactory(stagingFactory)
	renderSvc.SetAgyConvRootResolver(agyConvRootResolver)

	return &renderPipeline{
		cfgStore:            cfgStore,
		fileCache:           fileCache,
		ledger:              ledger,
		costState:           costState,
		pricingCatalog:      pricingCatalog,
		costResolver:        costResolver,
		quotaSnap:           quotaSnap,
		sessionSnap:         sessionSnap,
		hookStore:           hookStore,
		updStateStore:       updStateStore,
		syncTrigger:         syncTrigger,
		updateTrigger:       updateTrigger,
		collectors:          collectors,
		agyConvRootResolver: agyConvRootResolver,
		renderSvc:           renderSvc,
		builder:             builder,
		emitter:             emitter,
		uiEmitter:           uiEmitter,
		tr:                  tr,
		swrFlusher:          swrFlusher,
		queueFlushers:       queueFlushers,
		flushers:            flushers,
	}
}

// NewDefaultRunner constructs the full hexagonal dependency graph from env (shared by main and tests).
func NewDefaultRunner(env map[string]string) *Runner {
	return NewDefaultRunnerWithOptions(env)
}

// NewDefaultRunnerWithOptions constructs the full hexagonal dependency graph with optional shared overrides
// so BinaryManager, PathService, InitService, DoctorService, RepairService, UninstallCleaner, and WizardModel
// share a single PathConfigurator instance.
func NewDefaultRunnerWithOptions(env map[string]string, opts ...RunnerOption) *Runner {
	var cfg runnerOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	p := buildRenderPipeline(env, "", false, cfg.trustedExePath)
	binPath := paths.StableBinaryPath(env)
	settingsStore := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, Version),
	)

	previewSvc := app.NewPreviewService(p.cfgStore, p.builder, p.emitter, p.tr)
	previewSvc.SetNamedEmitter("uitree", p.uiEmitter)
	configSvc := app.NewConfigService(p.cfgStore)
	configSvc.SetPreviewUseCase(previewSvc)
	sockPath := paths.RuntimeSocketPath(env)
	cacheDir := paths.CacheDir(env)
	dataDir := paths.DataDir(env)
	cfgDir := paths.ConfigDir(env)

	pathMgr := cfg.pathConfigurator
	if pathMgr == nil {
		pathMgr = paths.NewPathManager(cfg.pathOpts...)
	}
	pathSvc := app.NewPathService(pathMgr)

	binOpts := make([]paths.BinaryOption, 0, len(cfg.binaryOpts)+1)
	binOpts = append(binOpts, paths.WithBinaryPathConfigurator(pathMgr))
	binOpts = append(binOpts, cfg.binaryOpts...)
	binMgr := paths.NewBinaryManager(binOpts...)
	updStateStore := p.updStateStore
	if updStateStore == nil {
		updStateStore = updateadapter.NewStateStore(cacheDir)
	}
	doctorSvc := app.NewDoctorService(Version, p.cfgStore, p.renderSvc, settingsStore)
	doctorSvc.SetBinaryInspector(binMgr, env)
	doctorSvc.SetUpdateStateStore(updStateStore)
	doctorSvc.SetDaemonProber(daemonProberFunc(func(ctx context.Context) (port.DaemonCheck, error) {
		return daemon.Probe(ctx, sockPath, 150*time.Millisecond)
	}))
	daemonCtrl := daemon.NewController(sockPath, cacheDir)
	repairSvc := app.NewRepairService(
		Version,
		binPath,
		p.cfgStore,
		settingsStore,
		doctorSvc,
		daemonCtrl,
		func(now time.Time) app.OrphanSweepReport {
			sw := paths.SweepOrphans(paths.SweepDirs{
				CacheDir:  cacheDir,
				DataDir:   dataDir,
				ConfigDir: cfgDir,
			}, now)
			return app.OrphanSweepReport{
				RemovedTemp:        sw.RemovedTemp,
				RemovedLocks:       sw.RemovedLocks,
				Skipped:            sw.Skipped,
				BinaryBlockReason:  sw.BinaryBlockReason,
				BinaryBlockMessage: sw.BinaryBlockMessage,
			}
		},
	)
	repairSvc.SetPathConfigurator(pathMgr, env)
	wireSvc := app.NewWireService(settingsStore, binPath)
	initSvc := app.NewInitService(Version, binMgr, p.cfgStore, configSvc, settingsStore, doctorSvc)
	initSvc.SetPathConfigurator(pathMgr)
	cleanerOpts := append([]paths.UninstallCleanerOption{paths.WithUninstallPathConfigurator(pathMgr)}, cfg.cleanerOpts...)
	cleaner := paths.NewUninstallCleaner(env, cleanerOpts...)
	uninstallSvc := app.NewUninstallService(Version, settingsStore, daemonCtrl, cleaner, binMgr)

	roCache := cache.NewReadOnlyCacheStore(p.fileCache)
	roCollectors := make([]port.Collector, 0, len(p.collectors))
	for _, col := range p.collectors {
		if sc, ok := col.(port.CacheScopedCollector); ok {
			roCollectors = append(roCollectors, sc.WithCacheStore(roCache))
		} else {
			roCollectors = append(roCollectors, col)
		}
	}
	inspectSvc := app.NewInspectService(p.sessionSnap, roCollectors, p.ledger, p.quotaSnap)
	inspectSvc.SetReadOnlyCacheStore(roCache)
	inspectSvc.SetHookEventStore(p.hookStore)
	inspectSvc.SetConfigStore(p.cfgStore)
	inspectSvc.SetTranslator(p.tr)
	inspectSvc.SetCostResolver(p.costResolver)
	inspectSvc.SetAgyConvRootResolver(p.agyConvRootResolver)

	pricingFetcher := pricingadapter.NewFetcher()
	syncStateStore := syncadapter.NewStateStore(cacheDir)
	agyFetcher := syncadapter.NewAgyQuotaFetcher(
		syncadapter.WithCacheDir(cacheDir),
		syncadapter.WithEnv(env),
	)
	syncSvc := app.NewSyncService(p.cfgStore, p.pricingCatalog, pricingFetcher, syncStateStore, p.quotaSnap, agyFetcher, time.Now)

	updFetcher := updateadapter.NewHTTPFetcher(cfg.updateFetcherOpts...)
	updVerifier := updateadapter.NewArchiveVerifier()
	updPostApply := updateadapter.NewPostApplyRunner()
	updateSvc := app.NewUpdateService(
		Version,
		p.cfgStore,
		updFetcher,
		updVerifier,
		binMgr,
		updStateStore,
		updPostApply,
		pathMgr,
		settingsStore,
		daemonCtrl,
		time.Now,
	)

	return NewRunner(Deps{
		Render:           p.renderSvc,
		Preview:          previewSvc,
		Config:           configSvc,
		Init:             initSvc,
		Uninstall:        uninstallSvc,
		Doctor:           doctorSvc,
		Repair:           repairSvc,
		Wire:             wireSvc,
		Inspect:          inspectSvc,
		Sync:             syncSvc,
		Path:             pathSvc,
		Update:           updateSvc,
		PathConfigurator: pathMgr,
		BinaryInstaller:  binMgr,
		Translator:       p.tr,
		ConfigStore:      p.cfgStore,
		Ledger:           p.ledger,
		CostState:        p.costState,
		SWRFlusher:       p.swrFlusher,
		QueueFlushers:    p.queueFlushers,
		Flushers:         p.flushers,
		IsTTY:            isInteractiveTTY,
		RunStudio:        tui.RunStudio,
		RunWizard:        tui.RunWizard,
		RunInspect:       tui.RunInspect,
	})
}

// newFastRenderRunner constructs only the minimal dependency graph needed for hot-path
// `render`, `daemon`, and `mcp` commands (skipping preview/config/doctor/wire/inspect/settings).
func newFastRenderRunner(env map[string]string, singleHost string, longLived bool) *Runner {
	p := buildRenderPipeline(env, singleHost, longLived)
	return NewRunner(Deps{
		Render:            p.renderSvc,
		Translator:        p.tr,
		ConfigStore:       p.cfgStore,
		Ledger:            p.ledger,
		CostState:         p.costState,
		SWRFlusher:        p.swrFlusher,
		QueueFlushers:     p.queueFlushers,
		Flushers:          p.flushers,
		PersistenceErrors: p.persistenceErrors,
	})
}

// renderFlags is the flag set runRender parses. extractHostFlag parses the
// same definition, so the fast runner's pre-parse cannot drift from the real
// one: both stop at the first non-flag argument, at `--`, and at the first
// unknown flag, exactly as flag.Parse does, and both let the last parsed
// occurrence win.
type renderFlags struct {
	fs     *flag.FlagSet
	host   *string
	width  *int
	config *string
	locale *string
	format *string
}

func newRenderFlags() *renderFlags {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return &renderFlags{
		fs:     fs,
		host:   fs.String("host", "claude", "host identifier (claude|agy|pi|codex)"),
		width:  fs.Int("width", 0, "override terminal width"),
		config: fs.String("config", "", "override config path"),
		locale: fs.String("locale", "", "override locale"),
		format: fs.String("format", "", "output format (ansi|uitree)"),
	}
}

// extractHostFlag resolves the render command's --host the way runRender will,
// so that the fast runner preloads the same single normalizer the command will
// look up. It returns "" for an unrecognized value so the caller falls back to
// the full normalizer set instead of guessing wrong. No --host at all means the
// flag default, "claude".
func extractHostFlag(args []string) string {
	rf := newRenderFlags()
	_ = rf.fs.Parse(args)
	return normalizeHostID(*rf.host)
}

// normalizeHostID maps a --host value to the host identifier the render
// service keys its normalizer map by, or "" when the value names no host.
func normalizeHostID(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	switch host {
	case "claude", "agy", "pi", "codex":
		return host
	}
	return ""
}

// Run executes the CLI command with default dependencies constructed from env.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-v", "version":
			_, _ = fmt.Fprintf(stdout, "agent-hud %s\n", Version)
			return 0
		case "render":
			return newFastRenderRunner(env, extractHostFlag(args[1:]), false).Run(ctx, args, stdin, stdout, stderr, env)
		case "hook":
			return runHook(ctx, args[1:], stdin, stdout, env)
		case "daemon":
			return newFastRenderRunner(env, "", true).Run(ctx, args, stdin, stdout, stderr, env)
		case "mcp":
			return newFastRenderRunner(env, "codex", true).Run(ctx, args, stdin, stdout, stderr, env)
		case "sync":
			return NewDefaultRunner(env).Run(ctx, args, stdin, stdout, stderr, env)
		}
	}
	return NewDefaultRunner(env).Run(ctx, args, stdin, stdout, stderr, env)
}

// Run executes the parsed command against the configured use cases.
func (r *Runner) Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud <render|hook|preview|init|setup|config|inspect|-p|sync|path|update|wire|unwire|uninstall|doctor|daemon|mcp> [flags]")
		return 2
	}

	switch args[0] {
	case "--version", "-v", "version":
		_, _ = fmt.Fprintf(stdout, "agent-hud %s\n", Version)
		return 0
	case "render":
		return r.runRender(ctx, args[1:], stdin, stdout, env)
	case "hook":
		return runHook(ctx, args[1:], stdin, stdout, env)
	case "preview":
		return r.runPreview(ctx, args[1:], stdout, stderr, env)
	case "init":
		return r.runInit(ctx, args[1:], stdout, stderr, env)
	case "setup":
		return r.runSetup(ctx, args[1:], stdin, stdout, stderr, env)
	case "config":
		return r.runConfig(ctx, args[1:], stdin, stdout, stderr, env)
	case "inspect", "-p":
		return r.runInspect(ctx, args[1:], stdin, stdout, stderr, env)
	case "sync":
		return r.runSync(ctx, args[1:], stdout, stderr, env)
	case "path":
		return r.runPath(ctx, args[1:], stdout, stderr, env)
	case "update":
		return r.runUpdate(ctx, args[1:], stdout, stderr, env)
	case "doctor":
		return r.runDoctor(ctx, args[1:], stdout, stderr, env)
	case "wire":
		return r.runWire(ctx, args[1:], stdout, stderr, env)
	case "unwire":
		return r.runUnwire(ctx, args[1:], stdout, stderr, env)
	case "uninstall":
		return r.runUninstall(ctx, args[1:], stdout, stderr, env)
	case "daemon":
		return r.runDaemon(ctx, args[1:], stderr, env)
	case "mcp":
		return r.runMCP(ctx, args[1:], stdin, stdout, stderr, env)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command: %s\n", args[0])
		return 2
	}
}

func (r *Runner) runRender(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, env map[string]string) (exitCode int) {
	// Hard contract: render MUST always return exit code 0 within bounded time even on panic or stalled stdin.
	defer func() {
		_ = recover()
		exitCode = 0
	}()

	renderCtx, cancel := context.WithTimeout(ctx, renderTotalTimeout)
	defer cancel()

	rf := newRenderFlags()
	_ = rf.fs.Parse(args)

	rawStdin := readStdinBounded(renderCtx, stdin, stdinFirstByteTimeout, stdinTotalTimeout, maxStdinBytes)
	cwd := ""
	effEnv := env
	if *rf.locale != "" {
		effEnv = make(map[string]string, len(env)+1)
		for k, v := range env {
			effEnv[k] = v
		}
		effEnv["AGENT_HUD_LOCALE"] = *rf.locale
	}
	if effEnv != nil {
		cwd = effEnv["PWD"]
	}

	if r.deps.Render == nil {
		return 0
	}
	explicitCfg := strings.TrimSpace(*rf.config)
	out, err := r.deps.Render.Render(renderCtx, port.RenderRequest{
		HostID:              *rf.host,
		RawStdin:            rawStdin,
		Env:                 effEnv,
		WidthOverride:       *rf.width,
		ConfigPath:          explicitCfg,
		IsCLIExplicitConfig: explicitCfg != "",
		CWD:                 cwd,
		Format:              *rf.format,
	})
	if err == nil && len(out) > 0 && stdout != nil {
		_, _ = stdout.Write(out)
	}
	return 0
}

func (r *Runner) runPreview(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "claude", "host identifier (claude|agy|pi|codex)")
	width := fs.Int("width", 120, "preview width in columns")
	preset := fs.String("preset", "", "override preset name (full|compact|minimal|zen)")
	theme := fs.String("theme", "", "override theme name (default|tokyo-night|catppuccin-mocha|nord|minimal-mono|capsule)")
	locale := fs.String("locale", "", "override locale")
	hudLocale := fs.String("hud-locale", "", "override HUD short-label locale")
	icons := fs.String("icons", "", "override icon set (nerd|unicode|ascii)")
	format := fs.String("format", "ansi", "output format (ansi|uitree)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	themeVal := strings.ToLower(strings.TrimSpace(*theme))
	if themeVal != "" {
		if _, ok := config.ThemePreset(themeVal); !ok {
			_, _ = fmt.Fprintf(stderr, "invalid --theme %q (expected one of: %s)\n", *theme, strings.Join(config.ThemeNames(), ", "))
			return 2
		}
	}
	if r.deps.Preview == nil {
		_, _ = fmt.Fprintln(stderr, "preview service unavailable")
		return 1
	}

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}
	out, err := r.deps.Preview.Preview(ctx, port.PreviewRequest{
		HostID:    *host,
		Width:     *width,
		Preset:    *preset,
		Theme:     themeVal,
		Locale:    *locale,
		HUDLocale: *hudLocale,
		Icons:     *icons,
		Format:    *format,
		CWD:       cwd,
		Env:       env,
	})
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}
	if len(out) > 0 && stdout != nil {
		_, _ = stdout.Write(out)
	}
	return 0
}

func (r *Runner) tuiDeps() tui.Deps {
	return tui.Deps{
		Version:    Version,
		Binary:     r.deps.BinaryInstaller,
		Path:       r.deps.PathConfigurator,
		Config:     r.deps.Config,
		Preview:    r.deps.Preview,
		Doctor:     r.deps.Doctor,
		Wire:       r.deps.Wire,
		Inspect:    r.deps.Inspect,
		Translator: r.deps.Translator,
	}
}

func (r *Runner) checkTTY(in io.Reader, out io.Writer) bool {
	if r.deps.IsTTY != nil {
		return r.deps.IsTTY(in, out)
	}
	return isInteractiveTTY(in, out)
}

func isInteractiveTTY(in io.Reader, out io.Writer) bool {
	inFile, okIn := in.(*os.File)
	outFile, okOut := out.(*os.File)
	if !okIn || !okOut || inFile == nil || outFile == nil {
		return false
	}
	return term.IsTerminal(inFile.Fd()) && term.IsTerminal(outFile.Fd())
}

func (r *Runner) launchWizard(ctx context.Context, cwd string, noModifyPath bool, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config != nil {
		if _, err := r.deps.Config.LoadEditable(cwd, false); err != nil {
			_, _ = fmt.Fprintf(stderr, "config file is corrupted (%v); fix the JSONC syntax or run 'agent-hud config reset' before running setup wizard.\n", err)
			return 2
		}
	}
	wizFn := r.deps.RunWizard
	if wizFn == nil {
		wizFn = tui.RunWizard
	}
	res, err := wizFn(ctx, r.tuiDeps(), tui.WizardOptions{
		CWD:           cwd,
		Locale:        r.resolveConfiguredLocale(cwd, env),
		BackupDir:     filepath.Join(paths.DataDir(env), "backups"),
		Env:           env,
		NoModifyPath:  noModifyPath,
		ReducedMotion: tui.IsReducedMotion(env),
	}, stdin, stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if res.Saved && stdout != nil {
		if res.BinaryResult != nil {
			_, _ = fmt.Fprintf(stdout, "setup saved (binary=%s", res.BinaryResult.Action)
			if res.PathResult != nil {
				_, _ = fmt.Fprintf(stdout, " path=%s", res.PathResult.Action)
			}
			_, _ = fmt.Fprintln(stdout, ")")
			guidance := res.BinaryResult.PathGuidance
			if guidance == "" && res.PathResult != nil {
				guidance = res.PathResult.PathGuidance
			}
			if guidance != "" {
				redactedGuidance, _ := layout.RedactPathSensitive(guidance)
				_, _ = fmt.Fprintf(stdout, "  path guidance: %s\n", redactedGuidance)
			}
		}
	}
	if res.OpenStudio {
		return r.launchStudio(ctx, cwd, false, stdin, stdout, stderr, env)
	}
	return 0
}

func (r *Runner) launchStudio(ctx context.Context, cwd string, project bool, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	stuFn := r.deps.RunStudio
	if stuFn == nil {
		stuFn = tui.RunStudio
	}
	openWizard, err := stuFn(ctx, r.tuiDeps(), tui.StudioOptions{
		CWD:           cwd,
		Project:       project,
		Env:           env,
		ReducedMotion: tui.IsReducedMotion(env),
	}, stdin, stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if openWizard {
		return r.launchWizard(ctx, cwd, false, stdin, stdout, stderr, env)
	}
	return 0
}

func (r *Runner) runSetup(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	noModifyPath := fs.Bool("no-modify-path", false, "skip modifying symlink, shell rc files, or Windows PATH")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if !r.checkTTY(stdin, stdout) {
		_, _ = fmt.Fprintln(stderr, "agent-hud setup requires an interactive TTY; use 'agent-hud init --detect/--apply' or 'agent-hud config inspect/apply' in non-interactive environments.")
		return 2
	}
	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}
	return r.launchWizard(ctx, cwd, *noModifyPath, stdin, stdout, stderr, env)
}

func (r *Runner) runConfig(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config == nil {
		if hasJSONFlag(args) {
			writeJSONError(stdout, "unavailable", "config service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "config service unavailable")
		}
		return 1
	}
	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	// Interactive mode: `agent-hud config [--project] [--wizard] [--no-modify-path]`
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		project := false
		wizard := false
		noModifyPath := false
		for _, arg := range args {
			switch arg {
			case "--project", "-project":
				project = true
			case "--wizard", "-wizard":
				wizard = true
			case "--no-modify-path", "-no-modify-path":
				noModifyPath = true
			default:
				_, _ = fmt.Fprintf(stderr, "unknown flag %q\nusage: agent-hud config [--project] [--wizard] [--no-modify-path] | <get|set|unset|undo|reset|schema>\n", arg)
				return 2
			}
		}
		if project && wizard {
			_, _ = fmt.Fprintln(stderr, "error: --project and --wizard cannot be used together")
			return 2
		}
		if noModifyPath && !wizard {
			_, _ = fmt.Fprintln(stderr, "error: --no-modify-path requires --wizard")
			return 2
		}
		if !r.checkTTY(stdin, stdout) {
			_, _ = fmt.Fprintln(stderr, "interactive 'agent-hud config' requires a TTY; use 'agent-hud config inspect/apply' or 'agent-hud init --detect/--apply' in scripts.")
			return 2
		}
		if wizard {
			return r.launchWizard(ctx, cwd, noModifyPath, stdin, stdout, stderr, env)
		}
		ed, err := r.deps.Config.LoadEditable(cwd, project)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "config file is corrupted (%v); fix the JSONC syntax or run 'agent-hud config reset' before opening Config Studio.\n", err)
			return 2
		}
		if !project && !ed.Exists {
			return r.launchWizard(ctx, cwd, false, stdin, stdout, stderr, env)
		}
		return r.launchStudio(ctx, cwd, project, stdin, stdout, stderr, env)
	}

	sub := args[0]
	switch sub {
	case "inspect":
		return r.runConfigInspect(args[1:], stdout, stderr, env)
	case "apply":
		return r.runConfigApply(args[1:], stdin, stdout, stderr, env)
	case "themes":
		return r.runConfigThemes(args[1:], stdout, stderr)
	case "preview":
		return r.runConfigPreview(ctx, args[1:], stdout, stderr, env)
	case "undo":
		return r.runConfigUndoReset("undo", args[1:], stdout, stderr, env)
	case "reset":
		return r.runConfigUndoReset("reset", args[1:], stdout, stderr, env)
	}

	var rest []string
	project := false
	for _, arg := range args[1:] {
		if arg == "--project" || arg == "-project" {
			project = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			_, _ = fmt.Fprintf(stderr, "unknown flag %q\n", arg)
			return 2
		}
		rest = append(rest, arg)
	}

	switch sub {
	case "get":
		dotPath := ""
		if len(rest) > 1 {
			_, _ = fmt.Fprintln(stderr, "usage: agent-hud config get [path]")
			return 2
		}
		if len(rest) == 1 {
			dotPath = rest[0]
		}
		val, err := r.deps.Config.Get(cwd, dotPath)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 2
		}
		_, _ = fmt.Fprintln(stdout, val)
		return 0

	case "set":
		if err := r.deps.Config.Set(cwd, project, rest); err != nil {
			if stderr != nil {
				_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
			}
			if errors.Is(err, port.ErrUninstallInProgress) {
				return 1
			}
			return 2
		}
		return 0

	case "unset":
		if err := r.deps.Config.Unset(cwd, project, rest); err != nil {
			if stderr != nil {
				_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
			}
			if errors.Is(err, port.ErrUninstallInProgress) {
				return 1
			}
			return 2
		}
		return 0

	case "schema":
		data := r.deps.Config.Schema()
		if len(data) > 0 && stdout != nil {
			_, _ = stdout.Write(data)
		}
		return 0

	default:
		_, _ = fmt.Fprintf(stderr, "unknown config subcommand: %s\n", sub)
		return 2
	}
}

func (r *Runner) runInspect(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Inspect == nil {
		_, _ = fmt.Fprintln(stderr, "inspect service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "", "filter by host (claude|agy|pi|codex)")
	session := fs.String("session", "", "filter by session ID")
	listSessions := fs.Bool("sessions", false, "list recent cached sessions")
	asJSON := fs.Bool("json", false, "output structured JSON")
	asPlain := fs.Bool("plain", false, "output structured plain text without TUI")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	h := strings.ToLower(strings.TrimSpace(*host))
	if h != "" && h != "claude" && h != "agy" && h != "pi" && h != "codex" {
		_, _ = fmt.Fprintf(stderr, "invalid --host %q (expected claude, agy, pi, or codex)\n", *host)
		return 2
	}

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	if *listSessions {
		sessions, err := r.deps.Inspect.ListSessions(ctx)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		if *asJSON {
			if sessions == nil {
				sessions = []port.SessionSummary{}
			}
			enc, _ := json.MarshalIndent(sessions, "", "  ")
			_, _ = fmt.Fprintln(stdout, string(enc))
			return 0
		}
		if len(sessions) == 0 {
			_, _ = fmt.Fprintln(stdout, "no cached sessions")
			return 0
		}
		for _, s := range sessions {
			_, _ = fmt.Fprintf(stdout, "%s:%s\tmodel=%s\tage=%ds\tcwd=%s\n", s.HostID, s.SessionID, s.Model, s.AgeSec, s.CWD)
		}
		return 0
	}

	if *asJSON {
		rep, err := r.deps.Inspect.Inspect(ctx, port.InspectRequest{
			HostID:    h,
			SessionID: strings.TrimSpace(*session),
			CWD:       cwd,
			Env:       env,
		})
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		enc, _ := json.MarshalIndent(rep, "", "  ")
		_, _ = fmt.Fprintln(stdout, string(enc))
		return 0
	}

	if *asPlain || !r.checkTTY(stdin, stdout) {
		rep, err := r.deps.Inspect.Inspect(ctx, port.InspectRequest{
			HostID:    h,
			SessionID: strings.TrimSpace(*session),
			CWD:       cwd,
			Env:       env,
		})
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		loc := strings.TrimSpace(rep.EffectiveLocale)
		if loc == "" {
			loc = r.resolveConfiguredLocale("", env)
		}
		_, _ = fmt.Fprint(stdout, tui.FormatInspectPlain(rep, r.deps.Translator, loc))
		return 0
	}

	loc := ""
	if rep, err := r.deps.Inspect.Inspect(ctx, port.InspectRequest{
		HostID:    h,
		SessionID: strings.TrimSpace(*session),
		CWD:       cwd,
		Env:       env,
	}); err == nil {
		loc = strings.TrimSpace(rep.EffectiveLocale)
	}
	if loc == "" {
		loc = r.resolveConfiguredLocale("", env)
	}

	inspFn := r.deps.RunInspect
	if inspFn == nil {
		inspFn = tui.RunInspect
	}
	if err := inspFn(ctx, r.tuiDeps(), tui.InspectOptions{
		CWD:           cwd,
		Host:          h,
		SessionID:     strings.TrimSpace(*session),
		Locale:        loc,
		Env:           env,
		ReducedMotion: tui.IsReducedMotion(env),
	}, stdin, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func (r *Runner) resolveConfiguredLocale(cwd string, env map[string]string) string {
	configured := "auto"
	if r.deps.ConfigStore != nil {
		if prof, _, err := r.deps.ConfigStore.LoadEffective(cwd, ""); err == nil && prof.Locale != "" {
			configured = prof.Locale
		}
	}
	if r.deps.Translator != nil {
		return r.deps.Translator.ResolveLocale(configured, env)
	}
	return "en"
}

func (r *Runner) runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	wantJSON := hasJSONFlag(args)

	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	if wantJSON {
		fs.SetOutput(io.Discard)
	} else {
		fs.SetOutput(stderr)
	}
	host := fs.String("host", "all", "host filter (claude|agy|pi|codex|all)")
	cwdFlag := fs.String("cwd", "", "workspace working directory")
	asJSON := fs.Bool("json", false, "output report as JSON")
	fix := fs.Bool("fix", false, "run safe idempotent runtime repairs with post-condition verification")
	if err := fs.Parse(args); err != nil {
		if wantJSON {
			writeJSONError(stdout, "invalid_args", err.Error())
		}
		return 2
	}
	if fs.NArg() > 0 {
		msg := fmt.Sprintf("unexpected arguments: %v", fs.Args())
		if *asJSON || wantJSON {
			writeJSONError(stdout, "invalid_args", msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return 2
	}

	cwdExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "cwd" {
			cwdExplicit = true
		}
	})
	cwd := ""
	if cwdExplicit {
		if strings.TrimSpace(*cwdFlag) != "" {
			cwd = *cwdFlag
		}
	} else if env != nil && strings.TrimSpace(env["PWD"]) != "" {
		cwd = env["PWD"]
	}

	if *fix {
		if r.deps.Repair == nil {
			if *asJSON {
				writeJSONError(stdout, "unavailable", "repair service unavailable")
			} else if stderr != nil {
				_, _ = fmt.Fprintln(stderr, "repair service unavailable")
			}
			return 1
		}
		rep, err := r.deps.Repair.Repair(ctx, *host, cwd)
		if err != nil {
			if *asJSON {
				writeJSONError(stdout, "invalid_args", err.Error())
			} else if stderr != nil {
				_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
			}
			return 2
		}
		if *asJSON {
			enc, _ := json.MarshalIndent(rep, "", "  ")
			_, _ = fmt.Fprintln(stdout, string(enc))
		} else {
			r.printRepairReport(rep, cwd, stdout, env)
		}
		for _, a := range rep.Actions {
			if a.Status == "failed" {
				return 1
			}
		}
		if !rep.OK {
			return 1
		}
		return 0
	}

	if r.deps.Doctor == nil {
		if *asJSON {
			writeJSONError(stdout, "unavailable", "doctor service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "doctor service unavailable")
		}
		return 1
	}

	report, err := r.deps.Doctor.Diagnose(ctx, *host, cwd)
	if err != nil {
		if *asJSON {
			writeJSONError(stdout, "invalid_args", err.Error())
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
		}
		return 2
	}

	if *asJSON {
		enc, _ := json.MarshalIndent(report, "", "  ")
		_, _ = fmt.Fprintln(stdout, string(enc))
	} else {
		loc := r.resolveConfiguredLocale(cwd, env)
		title := "agent-hud doctor"
		summary := "All checks passed."
		if !report.OK {
			summary = "Issues found; review diagnostics below."
		}
		if r.deps.Translator != nil {
			title = r.deps.Translator.Text(loc, "doctor.title", nil)
			if report.OK {
				summary = r.deps.Translator.Text(loc, "doctor.ok", nil)
			} else {
				summary = r.deps.Translator.Text(loc, "doctor.issues_found", nil)
			}
		}
		_, _ = fmt.Fprintf(stdout, "%s (%s)\n", title, report.BinaryVersion)
		if report.Binary != nil {
			_, _ = fmt.Fprintf(stdout, "  binary: stable=%s exists=%v in_path=%v shadowed=%v",
				report.Binary.StablePath, report.Binary.StableExists, report.Binary.InPath, report.Binary.PathShadowed)
			if report.Binary.ManagedSymlinkStatus != "" {
				_, _ = fmt.Fprintf(stdout, " symlink=%s", report.Binary.ManagedSymlinkStatus)
			}
			if report.Binary.PathConfigStatus != "" {
				_, _ = fmt.Fprintf(stdout, " path_config=%s", report.Binary.PathConfigStatus)
			}
			_, _ = fmt.Fprintln(stdout)
			if report.Binary.PublishLockWarning != "" {
				_, _ = fmt.Fprintf(stdout, "  ! publish_lock_warning: %s\n", report.Binary.PublishLockWarning)
			}
			if report.Binary.PathGuidance != "" {
				_, _ = fmt.Fprintf(stdout, "  ! path_guidance: %s\n", report.Binary.PathGuidance)
			}
		}
		if report.Update != nil {
			u := report.Update
			_, _ = fmt.Fprintf(stdout, "  update: mode=%s offline=%v current=%s", u.Mode, u.Offline, u.CurrentVersion)
			if u.LatestVersion != "" {
				_, _ = fmt.Fprintf(stdout, " latest=%s available=%v", u.LatestVersion, u.UpdateAvailable)
			}
			if u.LastAction != "" {
				_, _ = fmt.Fprintf(stdout, " last_action=%s", u.LastAction)
			}
			_, _ = fmt.Fprintln(stdout)
			if u.UpdateAvailable && u.LatestVersion != "" {
				msg := fmt.Sprintf("Update available: v%s (current %s). Run `agent-hud update` to upgrade.",
					strings.TrimPrefix(u.LatestVersion, "v"), u.CurrentVersion)
				if r.deps.Translator != nil {
					if localized := r.deps.Translator.Text(loc, "doctor.update_available", map[string]any{
						"Latest":  strings.TrimPrefix(u.LatestVersion, "v"),
						"Current": u.CurrentVersion,
					}); localized != "" && localized != "doctor.update_available" {
						msg = localized
					}
				}
				_, _ = fmt.Fprintf(stdout, "  ! %s\n", msg)
			}
		}
		_, _ = fmt.Fprintf(stdout, "  config_valid: %v\n", report.ConfigValid)
		if report.ConfigError != "" {
			_, _ = fmt.Fprintf(stdout, "  config_error: %s\n", report.ConfigError)
		}
		_, _ = fmt.Fprintf(stdout, "  smoke_render: %v\n", report.SmokeRenderOK)
		for _, h := range report.Hosts {
			_, _ = fmt.Fprintf(stdout, "  host[%s]: wired=%v %s\n", h.Host, h.Wired, h.StatusMessage)
		}
		if report.Daemon != nil {
			d := report.Daemon
			if d.Running {
				_, _ = fmt.Fprintf(stdout, "  daemon: running=true pid=%d version=%s conns=%d socket=%s\n", d.PID, d.Version, d.ActiveConnections, d.SocketPath)
			} else {
				_, _ = fmt.Fprintf(stdout, "  daemon: running=false stale=%v socket=%s\n", d.StaleSocket, d.SocketPath)
			}
			if d.Warning != "" {
				_, _ = fmt.Fprintf(stdout, "  ! daemon warning: %s\n", d.Warning)
			}
		}
		for _, w := range report.SecurityWarnings {
			msg := fmt.Sprintf("security warning: blocked %s (%s)", w.BlockedKey, w.Reason)
			if r.deps.Translator != nil {
				msg = r.deps.Translator.Text(loc, "doctor.security_blocked", map[string]any{"Key": w.BlockedKey})
			}
			_, _ = fmt.Fprintf(stdout, "  ! %s\n", msg)
		}
		_, _ = fmt.Fprintln(stdout, summary)
	}

	if !report.OK {
		return 1
	}
	return 0
}

func (r *Runner) printRepairReport(rep port.RepairReport, cwd string, stdout io.Writer, env map[string]string) {
	loc := r.resolveConfiguredLocale(cwd, env)
	title := "agent-hud doctor"
	if r.deps.Translator != nil {
		title = r.deps.Translator.Text(loc, "doctor.title", nil)
	}
	_, _ = fmt.Fprintf(stdout, "%s --fix (%s)\n", title, rep.PostReport.BinaryVersion)

	fixedCount, skippedCount, failedCount := 0, 0, 0
	for _, a := range rep.Actions {
		switch a.Status {
		case "fixed":
			fixedCount++
		case "skipped":
			skippedCount++
		case "failed":
			failedCount++
		}
		_, _ = fmt.Fprintf(stdout, "  [%s] %s: %s\n", a.Status, a.ID, a.Message)
	}

	summary := fmt.Sprintf("Repair complete: %d fixed, %d skipped, %d failed.", fixedCount, skippedCount, failedCount)
	if r.deps.Translator != nil {
		if localized := r.deps.Translator.Text(loc, "doctor.fix_summary", map[string]any{
			"Fixed":   fixedCount,
			"Skipped": skippedCount,
			"Failed":  failedCount,
		}); localized != "" && localized != "doctor.fix_summary" {
			summary = localized
		}
	}
	_, _ = fmt.Fprintln(stdout, summary)
}

func (r *Runner) runWire(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Wire == nil {
		_, _ = fmt.Fprintln(stderr, "wire service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("wire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "", "host identifier (claude|agy|pi|codex)")
	replace := fs.Bool("replace", false, "back up and replace existing third-party statusLine")
	pkgDir := fs.String("package-dir", "", "local package path or source for pi wiring")
	noSkill := fs.Bool("no-skill", false, "skip installing or updating the managed SKILL.md for this host")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || strings.TrimSpace(*host) == "" {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud wire --host <claude|agy|pi|codex> [--package-dir <path>] [--replace] [--no-skill]")
		return 2
	}

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	res, err := r.deps.Wire.WireWithOptions(ctx, *host, port.WireOptions{
		Replace:    *replace,
		PackageDir: *pkgDir,
		CWD:        cwd,
		SkipSkill:  *noSkill,
	})
	if err != nil {
		if errors.Is(err, port.ErrForeignStatusLine) {
			if r.deps.Translator != nil {
				loc := r.resolveConfiguredLocale(cwd, env)
				_, _ = fmt.Fprintln(stderr, r.deps.Translator.Text(loc, "wire.conflict", map[string]any{"Host": *host}))
			} else {
				_, _ = fmt.Fprintln(stderr, err.Error())
			}
			return 3
		}
		if errors.Is(err, port.ErrUninstallInProgress) {
			if stderr != nil {
				_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
			}
			return 1
		}
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}

	_, _ = fmt.Fprintf(stdout, "wired %s (%s) -> %s\n", res.Host, res.SettingsPath, res.Command)
	if res.SkillStatus == "error" {
		_, _ = fmt.Fprintf(stderr, "warning: managed skill sync failed for %s: %s\n", res.Host, layout.RedactText(res.SkillError))
	}
	return 0
}

func (r *Runner) runUnwire(ctx context.Context, args []string, stdout, stderr io.Writer, _ map[string]string) int {
	if r.deps.Wire == nil {
		_, _ = fmt.Fprintln(stderr, "wire service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("unwire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "", "host identifier (claude|agy|pi|codex)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || strings.TrimSpace(*host) == "" {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud unwire --host <claude|agy|pi|codex>")
		return 2
	}

	res, err := r.deps.Wire.Unwire(ctx, *host)
	if err != nil {
		if errors.Is(err, port.ErrForeignStatusLine) {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 3
		}
		if errors.Is(err, port.ErrUninstallInProgress) {
			if stderr != nil {
				_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
			}
			return 1
		}
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}
	if res.RestoredBackup {
		_, _ = fmt.Fprintf(stdout, "unwired %s and restored previous statusLine: %s\n", res.Host, res.RestoredCommand)
	} else {
		_, _ = fmt.Fprintf(stdout, "unwired %s (%s)\n", res.Host, res.SettingsPath)
	}
	return 0
}

func (r *Runner) runDaemon(ctx context.Context, args []string, stderr io.Writer, env map[string]string) int {
	defaultIdle := "15s"
	if env != nil && strings.TrimSpace(env["AGENT_HUD_DAEMON_IDLE_TIMEOUT"]) != "" {
		defaultIdle = strings.TrimSpace(env["AGENT_HUD_DAEMON_IDLE_TIMEOUT"])
	}

	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sockPath := fs.String("socket", "", "IPC socket or Windows named pipe path")
	idleRaw := fs.String("idle-timeout", defaultIdle, "idle shutdown duration after last client disconnects (must be > 0)")
	if err := fs.Parse(args); err != nil {
		r.closeLongLivedDeps()
		return 2
	}
	if fs.NArg() > 0 {
		r.closeLongLivedDeps()
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}

	idleDur, err := time.ParseDuration(strings.TrimSpace(*idleRaw))
	if err != nil || idleDur <= 0 {
		r.closeLongLivedDeps()
		_, _ = fmt.Fprintf(stderr, "invalid --idle-timeout %q (must be a positive duration like 15s)\n", *idleRaw)
		return 2
	}

	resolvedSock := strings.TrimSpace(*sockPath)
	if resolvedSock == "" {
		resolvedSock = paths.RuntimeSocketPath(env)
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	rawStopPeriodicFlush := startLedgerPeriodicFlush(sigCtx, r.deps.Ledger, 30*time.Second)
	var stopPeriodicOnce sync.Once
	stopPeriodicFlush := func() {
		stopPeriodicOnce.Do(rawStopPeriodicFlush)
	}
	defer stopPeriodicFlush()

	queueFlushers := append([]port.Flusher(nil), r.deps.QueueFlushers...)
	if len(r.deps.Flushers) > 0 {
		queueFlushers = append(queueFlushers, r.deps.Flushers...)
	}

	srv := daemon.NewServer(daemon.ServerConfig{
		SocketPath:        resolvedSock,
		CacheDir:          paths.CacheDir(env),
		DataDir:           paths.DataDir(env),
		IdleTimeout:       idleDur,
		Version:           Version,
		Render:            r.deps.Render,
		Ledger:            r.deps.Ledger,
		CostState:         r.deps.CostState,
		SWRFlusher:        r.deps.SWRFlusher,
		QueueFlushers:     queueFlushers,
		PersistenceErrors: r.deps.PersistenceErrors,
		StopPeriodicFlush: stopPeriodicFlush,
		Env:               env,
	})
	if err := srv.Run(sigCtx); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func (r *Runner) runMCP(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		r.closeLongLivedDeps()
		return 2
	}
	if fs.NArg() > 0 {
		r.closeLongLivedDeps()
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	stopPeriodicFlush := startLedgerPeriodicFlush(sigCtx, r.deps.Ledger, 30*time.Second)
	defer stopPeriodicFlush()

	srv := mcp.NewServer(mcp.Options{
		Version:       Version,
		Render:        r.deps.Render,
		Ledger:        r.deps.Ledger,
		SWRFlusher:    r.deps.SWRFlusher,
		QueueFlushers: r.deps.QueueFlushers,
		Flushers:      r.deps.Flushers,
		BaseEnv:       env,
	})
	if err := srv.Serve(sigCtx, stdin, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func (r *Runner) closeLongLivedDeps() {
	drainCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if r.deps.SWRFlusher != nil {
		_ = r.deps.SWRFlusher.FlushContext(drainCtx)
	}
	for _, f := range r.deps.QueueFlushers {
		if f != nil {
			_ = f.FlushContext(drainCtx)
		}
	}
	for _, f := range r.deps.Flushers {
		if f != nil {
			_ = f.FlushContext(drainCtx)
		}
	}
}

type periodicLedgerFlusher interface {
	StartPeriodicFlush(ctx context.Context, interval time.Duration) func()
}

func startLedgerPeriodicFlush(ctx context.Context, ledger port.LedgerStore, interval time.Duration) func() {
	if p, ok := ledger.(periodicLedgerFlusher); ok {
		return p.StartPeriodicFlush(ctx, interval)
	}
	return func() {}
}

type daemonProberFunc func(ctx context.Context) (port.DaemonCheck, error)

func (f daemonProberFunc) Probe(ctx context.Context) (port.DaemonCheck, error) {
	return f(ctx)
}

type readDeadliner interface {
	SetReadDeadline(t time.Time) error
}

// readStdinBounded enforces both a first-byte deadline and a total-read deadline
// so a stalled or half-closed stdin pipe can never hang render.
func readStdinBounded(ctx context.Context, stdin io.Reader, firstByteTimeout, totalTimeout time.Duration, maxBytes int64) []byte {
	if stdin == nil {
		return nil
	}
	if dl, ok := stdin.(readDeadliner); ok {
		_ = dl.SetReadDeadline(time.Now().Add(totalTimeout))
	}

	type chunk struct {
		data []byte
		err  error
	}
	ch := make(chan chunk, 4)
	go func() {
		defer close(ch)
		var total int64
		buf := make([]byte, 4096)
		for total < maxBytes {
			n, err := stdin.Read(buf)
			if n > 0 {
				remain := maxBytes - total
				if int64(n) > remain {
					n = int(remain)
				}
				cp := make([]byte, n)
				copy(cp, buf[:n])
				total += int64(n)
				select {
				case ch <- chunk{data: cp, err: err}:
				case <-ctx.Done():
					return
				}
			} else if err != nil {
				select {
				case ch <- chunk{err: err}:
				case <-ctx.Done():
				}
				return
			}
			if err != nil {
				return
			}
		}
	}()

	firstTimer := time.NewTimer(firstByteTimeout)
	defer firstTimer.Stop()
	totalTimer := time.NewTimer(totalTimeout)
	defer totalTimer.Stop()

	var out bytes.Buffer
	gotFirst := false
	for {
		if !gotFirst {
			select {
			case c, ok := <-ch:
				if !ok {
					return out.Bytes()
				}
				gotFirst = true
				if len(c.data) > 0 {
					out.Write(c.data)
				}
				if c.err != nil {
					return out.Bytes()
				}
			case <-firstTimer.C:
				return out.Bytes()
			case <-totalTimer.C:
				return out.Bytes()
			case <-ctx.Done():
				return out.Bytes()
			}
		} else {
			select {
			case c, ok := <-ch:
				if !ok {
					return out.Bytes()
				}
				if len(c.data) > 0 {
					out.Write(c.data)
				}
				if c.err != nil {
					return out.Bytes()
				}
			case <-totalTimer.C:
				return out.Bytes()
			case <-ctx.Done():
				return out.Bytes()
			}
		}
	}
}
