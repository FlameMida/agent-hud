package app

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

var (
	reValidSyncScope  = regexp.MustCompile(`^agy(-[0-9a-f]{12})?$`)
	syncBackoffStages = []int64{60, 120, 300, 600}
)

// SyncService orchestrates fail-closed, kernel-flock-guarded pricing catalog and Agy quota sync.
type SyncService struct {
	cfgStore       port.ConfigStore
	catalogStore   port.PricingCatalogStore
	pricingFetcher port.PricingCatalogFetcher
	stateStore     port.SyncStateStore
	quotaStore     port.QuotaSnapshotStore
	quotaFetcher   port.QuotaUsageFetcher
	nowFn          func() time.Time
}

// NewSyncService constructs a SyncService strictly over outbound ports.
func NewSyncService(
	cfgStore port.ConfigStore,
	catalogStore port.PricingCatalogStore,
	pricingFetcher port.PricingCatalogFetcher,
	stateStore port.SyncStateStore,
	quotaStore port.QuotaSnapshotStore,
	quotaFetcher port.QuotaUsageFetcher,
	nowFn func() time.Time,
) *SyncService {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SyncService{
		cfgStore:       cfgStore,
		catalogStore:   catalogStore,
		pricingFetcher: pricingFetcher,
		stateStore:     stateStore,
		quotaStore:     quotaStore,
		quotaFetcher:   quotaFetcher,
		nowFn:          nowFn,
	}
}

func syncBackoffSec(failures int) int64 {
	if failures <= 0 {
		return syncBackoffStages[0]
	}
	idx := failures - 1
	if idx >= len(syncBackoffStages) {
		idx = len(syncBackoffStages) - 1
	}
	return syncBackoffStages[idx]
}

// Sync executes the strict priority decision table for `agent-hud sync`:
//  1. Argument validation (exit 2)
//  2. Fail-closed offline / config error check (exit 0, offline:true)
//  3. Target filtering
//  4. Per-target config gate & tool check
//  5. Kernel *.flock singleflight -> re-read config inside lock -> pre-auth cooldown check -> external sync -> state update
func (s *SyncService) Sync(ctx context.Context, req port.SyncRequest) (port.SyncReport, int, error) {
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target == "" {
		target = "all"
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))

	// 1. Argument validation (exit 2).
	if target != "all" && target != "quota" && target != "pricing" {
		return port.SyncReport{}, 2, errors.New("invalid --target (expected all, quota, or pricing)")
	}
	if req.Background && req.Force {
		return port.SyncReport{}, 2, errors.New("--background and --force cannot be combined")
	}
	if target == "pricing" && scope != "" {
		return port.SyncReport{}, 2, errors.New("--scope cannot be used with --target pricing")
	}
	if scope != "" && !reValidSyncScope.MatchString(scope) {
		return port.SyncReport{}, 2, errors.New("invalid --scope token")
	}

	// 2. Fail-closed config & offline policy check (never bypassed by --force).
	prof, pol := s.evaluatePolicy(req)
	if pol.Offline {
		reason := pol.Reason
		if reason == "" {
			reason = "offline"
		}
		return port.SyncReport{
			OK:      true,
			Offline: true,
			Pricing: port.SyncPricingReport{Status: "skipped", Reason: reason},
			Quota:   port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: reason},
		}, 0, nil
	}

	rep := port.SyncReport{
		OK:      true,
		Offline: false,
		Pricing: port.SyncPricingReport{Status: "skipped", Reason: "not_requested"},
		Quota:   port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "not_requested"},
	}

	now := s.nowFn().UTC()

	// 3. Pricing target.
	if target == "all" || target == "pricing" {
		pRep, wentOffline := s.syncPricing(ctx, req, prof, pol, now)
		if wentOffline {
			return port.SyncReport{
				OK:      true,
				Offline: true,
				Pricing: port.SyncPricingReport{Status: "skipped", Reason: pRep.Reason},
				Quota:   port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: pRep.Reason},
			}, 0, nil
		}
		rep.Pricing = pRep
	}

	// 4. Agy Quota target.
	if target == "all" || target == "quota" {
		qRep, wentOffline := s.syncAgyQuota(ctx, req, scope, prof, pol, now)
		if wentOffline {
			return port.SyncReport{
				OK:      true,
				Offline: true,
				Pricing: rep.Pricing,
				Quota:   port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: qRep.Reason},
			}, 0, nil
		}
		rep.Quota = qRep
	}

	// 5. Final OK & exit code determination.
	switch target {
	case "pricing":
		if rep.Pricing.Status == "failed" {
			rep.OK = false
			return rep, 1, nil
		}
		return rep, 0, nil
	case "quota":
		if rep.Quota.Status == "failed" || rep.Quota.Reason == "agy_not_installed" {
			rep.OK = false
			return rep, 1, nil
		}
		return rep, 0, nil
	default: // "all"
		if rep.Pricing.Status == "failed" || rep.Quota.Status == "failed" {
			rep.OK = false
			return rep, 1, nil
		}
		return rep, 0, nil
	}
}

func (s *SyncService) evaluatePolicy(req port.SyncRequest) (config.Profile, config.EffectiveNetworkPolicy) {
	var prof config.Profile
	var loadErr error
	if s.cfgStore != nil {
		prof, _, loadErr = s.cfgStore.LoadEffective(req.CWD, strings.TrimSpace(req.ConfigPath))
	}
	pol := config.ResolveEffectiveNetworkPolicy(prof, config.Profile{}, req.HostID, req.Env, req.Offline, loadErr)
	return prof, pol
}

func (s *SyncService) syncPricing(ctx context.Context, req port.SyncRequest, prof config.Profile, pol config.EffectiveNetworkPolicy, now time.Time) (port.SyncPricingReport, bool) {
	if !req.Force && !pol.PricingAutoRefresh {
		return port.SyncPricingReport{Status: "skipped", Reason: "disabled_by_config"}, false
	}
	if s.pricingFetcher == nil || s.catalogStore == nil {
		return port.SyncPricingReport{Status: "skipped", Reason: "unavailable"}, false
	}

	// Kernel flock singleflight.
	var unlock func()
	if s.stateStore != nil {
		var acq bool
		var lockErr error
		unlock, acq, lockErr = s.stateStore.TryLock("pricing.flock")
		if lockErr != nil {
			if errors.Is(lockErr, port.ErrUninstallInProgress) {
				return port.SyncPricingReport{Status: "failed", Reason: "uninstall_in_progress", Error: "uninstall_in_progress"}, false
			}
			return port.SyncPricingReport{Status: "failed", Reason: "lock_error", Error: "lock_error"}, false
		}
		if !acq {
			return port.SyncPricingReport{Status: "skipped", Reason: "already_running"}, false
		}
		defer unlock()
	}

	// Re-read original config source inside lock to guarantee fail-closed consistency.
	prof, pol = s.evaluatePolicy(req)
	if pol.Offline {
		reason := pol.Reason
		if reason == "" {
			reason = "offline"
		}
		return port.SyncPricingReport{Status: "skipped", Reason: reason}, true
	}
	if !req.Force && !pol.PricingAutoRefresh {
		return port.SyncPricingReport{Status: "skipped", Reason: "disabled_by_config"}, false
	}

	nowUnix := now.Unix()
	effProf := prof.WithHostOverride(req.HostID)
	refreshHours := effProf.PricingRefreshHoursValue()

	// Check backoff / freshness inside lock.
	var prevState port.SyncState
	if s.stateStore != nil {
		prevState, _ = s.stateStore.LoadState("pricing")
	}
	if !req.Force {
		if prevState.NextAllowedUnix > 0 && nowUnix < prevState.NextAllowedUnix {
			if cat, ok := s.catalogStore.Load(); ok {
				return port.SyncPricingReport{
					Status:        "cached",
					Source:        cat.Source,
					Models:        len(cat.Models),
					UpdatedAtUnix: cat.UpdatedAtUnix,
					Reason:        "cooldown",
				}, false
			}
			return port.SyncPricingReport{Status: "skipped", Reason: "backoff"}, false
		}
		if !s.catalogStore.IsStale(now, refreshHours) {
			if cat, ok := s.catalogStore.Load(); ok {
				return port.SyncPricingReport{
					Status:        "cached",
					Source:        cat.Source,
					Models:        len(cat.Models),
					UpdatedAtUnix: cat.UpdatedAtUnix,
					Reason:        "fresh",
				}, false
			}
		}
	}

	cat, err := s.pricingFetcher.Fetch(ctx)
	if err != nil {
		failures := prevState.FailureCount + 1
		backoff := syncBackoffSec(failures)
		if s.stateStore != nil {
			_ = s.stateStore.SaveState("pricing", port.SyncState{
				Target:          "pricing",
				LastSuccessUnix: prevState.LastSuccessUnix,
				LastAttemptUnix: nowUnix,
				NextAllowedUnix: nowUnix + backoff,
				FailureCount:    failures,
				LastStatus:      "failed",
				LastReason:      "fetch_failed",
			})
		}
		return port.SyncPricingReport{
			Status: "failed",
			Reason: "fetch_failed",
			Error:  "fetch_failed",
		}, false
	}

	if err := s.catalogStore.Save(cat); err != nil {
		failures := prevState.FailureCount + 1
		backoff := syncBackoffSec(failures)
		if s.stateStore != nil {
			_ = s.stateStore.SaveState("pricing", port.SyncState{
				Target:          "pricing",
				LastSuccessUnix: prevState.LastSuccessUnix,
				LastAttemptUnix: nowUnix,
				NextAllowedUnix: nowUnix + backoff,
				FailureCount:    failures,
				LastStatus:      "failed",
				LastReason:      "save_failed",
			})
		}
		return port.SyncPricingReport{
			Status: "failed",
			Reason: "save_failed",
			Error:  "save_failed",
		}, false
	}

	if s.stateStore != nil {
		_ = s.stateStore.SaveState("pricing", port.SyncState{
			Target:          "pricing",
			LastSuccessUnix: nowUnix,
			LastAttemptUnix: nowUnix,
			NextAllowedUnix: nowUnix + int64(refreshHours)*3600,
			FailureCount:    0,
			LastStatus:      "updated",
			LastModels:      len(cat.Models),
			LastSource:      cat.Source,
		})
	}
	return port.SyncPricingReport{
		Status:        "updated",
		Source:        cat.Source,
		Models:        len(cat.Models),
		UpdatedAtUnix: cat.UpdatedAtUnix,
	}, false
}

func (s *SyncService) syncAgyQuota(ctx context.Context, req port.SyncRequest, scope string, prof config.Profile, pol config.EffectiveNetworkPolicy, now time.Time) (port.SyncQuotaReport, bool) {
	if !req.Force && !pol.AgyAutoSync {
		return port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "disabled_by_config"}, false
	}
	if s.quotaFetcher == nil || !s.quotaFetcher.IsInstalled() {
		return port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "agy_not_installed"}, false
	}

	// Single cache-domain kernel flock for all Agy sync operations (known and unknown scope alike).
	var unlock func()
	if s.stateStore != nil {
		var acq bool
		var lockErr error
		unlock, acq, lockErr = s.stateStore.TryLock("quota-agy.flock")
		if lockErr != nil {
			if errors.Is(lockErr, port.ErrUninstallInProgress) {
				return port.SyncQuotaReport{Status: "failed", Host: "agy", Reason: "uninstall_in_progress", Error: "uninstall_in_progress"}, false
			}
			return port.SyncQuotaReport{Status: "failed", Host: "agy", Reason: "lock_error", Error: "lock_error"}, false
		}
		if !acq {
			return port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "already_running"}, false
		}
		defer unlock()
	}

	// Re-read original config source inside lock to guarantee fail-closed consistency.
	prof, pol = s.evaluatePolicy(req)
	if pol.Offline {
		reason := pol.Reason
		if reason == "" {
			reason = "offline"
		}
		return port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: reason}, true
	}
	if !req.Force && !pol.AgyAutoSync {
		return port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "disabled_by_config"}, false
	}

	nowUnix := now.Unix()
	effProf := prof.WithHostOverride(req.HostID)
	cooldownSec := int64(effProf.AgySyncCooldownSecValue())

	// Pre-auth cooldown/backoff check inside lock BEFORE invoking `agy login --status`!
	// Known scope checks quota-<scope>.json; unknown scope checks quota-agy-last.json.
	stateKey := "quota-agy-last"
	if scope != "" && scope != "agy" {
		stateKey = "quota-" + scope
	}
	var prevState port.SyncState
	var hasPrev bool
	if s.stateStore != nil {
		prevState, hasPrev = s.stateStore.LoadState(stateKey)
	}
	if !req.Force && hasPrev && prevState.NextAllowedUnix > 0 && nowUnix < prevState.NextAllowedUnix {
		status := "cached"
		reason := "cooldown"
		if prevState.LastStatus == "failed" {
			status = "skipped"
			reason = "backoff"
		}
		return port.SyncQuotaReport{
			Status:         status,
			Host:           "agy",
			ScopeLabel:     redactScopeLabel(scope),
			Buckets:        prevState.LastBuckets,
			ObservedAtUnix: prevState.LastObservedUnix,
			Reason:         reason,
		}, false
	}

	// Execute pre-check -> usage --json -> post-check.
	res, err := s.quotaFetcher.FetchAgyQuota(ctx, scope, now)
	if err != nil {
		reason := res.Reason
		if reason == "" {
			reason = "fetch_failed"
		}
		failures := prevState.FailureCount + 1
		backoff := syncBackoffSec(failures)
		failState := port.SyncState{
			Target:           "quota",
			ScopeKey:         redactScopeLabel(scope),
			LastSuccessUnix:  prevState.LastSuccessUnix,
			LastAttemptUnix:  nowUnix,
			NextAllowedUnix:  nowUnix + backoff,
			FailureCount:     failures,
			LastStatus:       "failed",
			LastReason:       reason,
			LastBuckets:      prevState.LastBuckets,
			LastObservedUnix: prevState.LastObservedUnix,
		}
		if s.stateStore != nil {
			_ = s.stateStore.SaveState("quota-agy-last", failState)
			if scope != "" && scope != "agy" {
				_ = s.stateStore.SaveState("quota-"+scope, failState)
			}
			if res.ScopeKey != "" && res.ScopeKey != scope {
				_ = s.stateStore.SaveState("quota-"+res.ScopeKey, failState)
			}
		}
		return port.SyncQuotaReport{
			Status:     "failed",
			Host:       "agy",
			ScopeLabel: redactScopeLabel(scope),
			Reason:     reason,
			Error:      reason,
		}, false
	}

	resolvedScope := res.ScopeKey
	if resolvedScope == "" {
		resolvedScope = scope
	}
	if resolvedScope == "" {
		resolvedScope = "agy"
	}

	// Persist authoritative buckets into v2 arbitrated QuotaSnapshotStore.
	if s.quotaStore != nil && len(res.Buckets) > 0 {
		obsUnix := res.ObservedAtUnix
		if obsUnix <= 0 {
			obsUnix = nowUnix
		}
		if arb, ok := s.quotaStore.(port.ArbitratedQuotaSnapshotStore); ok {
			obs := make([]hud.QuotaObservation, 0, len(res.Buckets))
			for _, b := range res.Buckets {
				obs = append(obs, hud.QuotaObservation{
					BucketID:       b.ID,
					Label:          b.Label,
					SourceKind:     hud.QuotaSourceAuthoritative,
					ObservedAtUnix: obsUnix,
					SavedAtUnix:    nowUnix,
					ResetSource:    b.ResetSource,
					ResetAtUnix:    b.ResetAtUnix,
					ResetInSec:     b.ResetInSec,
					ResetText:      b.ResetText,
					UsedPct:        b.Ratio.UsedPct,
					HasPct:         b.Ratio.HasPct,
					Used:           b.Ratio.Used,
					Limit:          b.Ratio.Limit,
					HasLimit:       b.Ratio.HasLimit,
					LeftText:       b.Ratio.LeftText,
					Unit:           b.Ratio.Unit,
				})
			}
			_, _ = arb.SaveArbitrated(resolvedScope, obs, now)
		} else {
			_ = s.quotaStore.Save(resolvedScope, res.Buckets, now)
		}
	}

	// Update BOTH quota-agy-last.json and quota-<resolvedScope>.json inside the lock!
	okState := port.SyncState{
		Target:           "quota",
		ScopeKey:         redactScopeLabel(resolvedScope),
		LastSuccessUnix:  nowUnix,
		LastAttemptUnix:  nowUnix,
		NextAllowedUnix:  nowUnix + cooldownSec,
		FailureCount:     0,
		LastStatus:       "updated",
		LastBuckets:      len(res.Buckets),
		LastObservedUnix: res.ObservedAtUnix,
	}
	if s.stateStore != nil {
		_ = s.stateStore.SaveState("quota-agy-last", okState)
		if resolvedScope != "" && resolvedScope != "agy" {
			_ = s.stateStore.SaveState("quota-"+resolvedScope, okState)
		}
	}

	return port.SyncQuotaReport{
		Status:         "updated",
		Host:           "agy",
		ScopeLabel:     redactScopeLabel(resolvedScope),
		Buckets:        len(res.Buckets),
		ObservedAtUnix: res.ObservedAtUnix,
	}, false
}

func redactScopeLabel(scope string) string {
	s := strings.TrimSpace(scope)
	if s == "" {
		return ""
	}
	return layout.RedactSensitive(s)
}

var _ port.SyncUseCase = (*SyncService)(nil)
