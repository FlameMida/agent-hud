package config

import "strings"

// EffectiveNetworkPolicy decouples fail-closed network permissions from visual display configuration.
type EffectiveNetworkPolicy struct {
	Offline            bool   `json:"offline"`
	PricingAutoRefresh bool   `json:"pricingAutoRefresh"`
	AgyAutoSync        bool   `json:"agyAutoSync"`
	Reason             string `json:"reason,omitempty"`
}

func isEnvOfflineTruthy(env map[string]string) bool {
	if len(env) == 0 {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(env["AGENT_HUD_OFFLINE"]))
	switch v {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func hostOverrideOf(p Profile, hostID string) Profile {
	if hostID == "" || len(p.HostOverrides) == 0 {
		return Profile{}
	}
	if ov, ok := p.HostOverrides[hostID]; ok && ov != nil {
		return *ov
	}
	return Profile{}
}

func boolPtrTrue(p *bool) bool  { return p != nil && *p }
func boolPtrFalse(p *bool) bool { return p != nil && !*p }

// ResolveEffectiveNetworkPolicy computes the effective fail-closed network policy from global
// and workspace profiles, host override, environment, explicit request offline flag, and any load error.
//
// Invariants:
//   - Any loadErr != nil (including ErrWorkspaceConfigInvalid, ErrConfigRecoveredFromUndo,
//     or os.ErrNotExist on explicit --config) forces Offline=true (zero HTTP, zero agy sync).
//   - Tightening is strictly monotonic across env, request, global root, global hostOverride,
//     workspace root, and workspace hostOverride: a workspace can NEVER relax a global restriction.
func ResolveEffectiveNetworkPolicy(global, workspace Profile, hostID string, env map[string]string, reqOffline bool, loadErr error) EffectiveNetworkPolicy {
	if loadErr != nil {
		return EffectiveNetworkPolicy{
			Offline:            true,
			PricingAutoRefresh: false,
			AgyAutoSync:        false,
			Reason:             "config_error_fail_closed",
		}
	}

	gHost := hostOverrideOf(global, hostID)
	wHost := hostOverrideOf(workspace, hostID)

	var offlineReason string
	switch {
	case isEnvOfflineTruthy(env):
		offlineReason = "env_offline"
	case reqOffline:
		offlineReason = "request_offline"
	case boolPtrTrue(global.Behavior.Offline) || boolPtrTrue(gHost.Behavior.Offline):
		offlineReason = "global_config_offline"
	case boolPtrTrue(workspace.Behavior.Offline) || boolPtrTrue(wHost.Behavior.Offline):
		offlineReason = "workspace_config_offline"
	}
	if offlineReason != "" {
		return EffectiveNetworkPolicy{
			Offline:            true,
			PricingAutoRefresh: false,
			AgyAutoSync:        false,
			Reason:             offlineReason,
		}
	}

	pricingAllow := !boolPtrFalse(global.Pricing.AutoRefresh) &&
		!boolPtrFalse(gHost.Pricing.AutoRefresh) &&
		!boolPtrFalse(workspace.Pricing.AutoRefresh) &&
		!boolPtrFalse(wHost.Pricing.AutoRefresh)

	agyAllow := !boolPtrFalse(global.Quota.AgyAutoSync) &&
		!boolPtrFalse(gHost.Quota.AgyAutoSync) &&
		!boolPtrFalse(workspace.Quota.AgyAutoSync) &&
		!boolPtrFalse(wHost.Quota.AgyAutoSync)

	return EffectiveNetworkPolicy{
		Offline:            false,
		PricingAutoRefresh: pricingAllow,
		AgyAutoSync:        agyAllow,
	}
}
