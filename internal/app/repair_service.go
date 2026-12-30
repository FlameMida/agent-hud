package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

// OrphanSweepReport summarizes orphan temp/lock files cleaned by an injected sweeper.
type OrphanSweepReport struct {
	RemovedTemp        int
	RemovedLocks       int
	Skipped            int
	IncompleteDomains  int
	BinaryBlockReason  string
	BinaryBlockMessage string
}

// OrphanSweeperFn safely removes stale orphan temporary files and confirmed dead locks.
type OrphanSweeperFn func(now time.Time) OrphanSweepReport

type corruptConfigRestorer interface {
	RestoreCorruptFromUndo(now time.Time) (string, error)
}

type hooksOnlyEnsurer interface {
	EnsureHooksOnly(host, binaryPath string) error
}

type managedSkillEnsurer interface {
	EnsureManagedSkillOnly(host string) (port.SkillSyncResult, error)
}

// RepairService executes safe, idempotent self-heal actions with per-action post-condition verification.
// It never implies --replace, never overwrites foreign/unknown third-party host configurations,
// never auto-wires unselected hosts, and never spawns an idle companion daemon.
type RepairService struct {
	version       string
	binaryPath    string
	cfgStore      port.ConfigStore
	settingsStore port.HostSettingsStore
	doctorSvc     port.DoctorUseCase
	daemonCtrl    port.DaemonController
	pathCfg       port.PathConfigurator
	pathEnv       map[string]string
	sweepOrphans  OrphanSweeperFn
	nowFn         func() time.Time
}

// NewRepairService constructs a RepairService implementing port.RepairUseCase.
func NewRepairService(
	version string,
	binaryPath string,
	cfgStore port.ConfigStore,
	settingsStore port.HostSettingsStore,
	doctorSvc port.DoctorUseCase,
	daemonCtrl port.DaemonController,
	sweepOrphans OrphanSweeperFn,
) *RepairService {
	return &RepairService{
		version:       version,
		binaryPath:    binaryPath,
		cfgStore:      cfgStore,
		settingsStore: settingsStore,
		doctorSvc:     doctorSvc,
		daemonCtrl:    daemonCtrl,
		sweepOrphans:  sweepOrphans,
		nowFn:         time.Now,
	}
}

// SetNowFn injects a deterministic clock for tests.
func (s *RepairService) SetNowFn(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// SetPathConfigurator injects a PathConfigurator (and optional env map) for conservative managed symlink repair.
func (s *RepairService) SetPathConfigurator(pc port.PathConfigurator, env ...map[string]string) {
	if s == nil {
		return
	}
	s.pathCfg = pc
	if len(env) > 0 {
		s.pathEnv = env[0]
	}
}

var _ port.RepairUseCase = (*RepairService)(nil)

func (s *RepairService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

// Repair runs ordered idempotent repairs and verifies concrete post-conditions via DoctorService.
func (s *RepairService) Repair(ctx context.Context, hostFilter string, cwd string) (port.RepairReport, error) {
	filter := strings.ToLower(strings.TrimSpace(hostFilter))
	if filter == "" {
		filter = "all"
	}

	var hostsToCheck []string
	switch filter {
	case "all":
		hostsToCheck = []string{"claude", "agy", "pi", "codex"}
	case "claude", "agy", "pi", "codex":
		hostsToCheck = []string{filter}
	default:
		return port.RepairReport{}, fmt.Errorf("invalid host filter %q (expected claude, agy, pi, codex, or all)", hostFilter)
	}

	now := s.now()
	actions := make([]port.RepairAction, 0, len(hostsToCheck)+4)

	// 1. Safe orphan temporary file, interrupted publish transaction, and dead lock sweep.
	actions = append(actions, s.repairOrphans(now))

	// 1b. Conservative repair of registered managed PATH symlink (never modifies shell rc or registry).
	if s.pathCfg != nil {
		actions = append(actions, s.repairPathSymlink(ctx))
	}

	// 2. Corrupt global config.jsonc recovery from validated config.undo.jsonc.
	actions = append(actions, s.repairGlobalConfig(cwd, now))

	// 3. --host-scoped repairs for already-owned or legacy-owned host bindings only.
	for _, h := range hostsToCheck {
		actions = append(actions, s.repairHost(h, cwd)...)
	}

	// 4. Companion daemon stale socket cleanup or version-arbitrated safe shutdown (never spawns idle daemon).
	actions = append(actions, s.repairDaemon(ctx))

	// 5. Read-only post-repair verification via DoctorService.
	var postReport port.DoctorReport
	if s.doctorSvc != nil {
		var err error
		postReport, err = s.doctorSvc.Diagnose(ctx, filter, cwd)
		if err != nil {
			return port.RepairReport{}, err
		}
	} else {
		postReport = port.DoctorReport{
			BinaryVersion: s.version,
			ConfigValid:   true,
			SmokeRenderOK: true,
			OK:            true,
		}
	}

	verifyPostConditions(actions, postReport)

	hasFailed := false
	for _, a := range actions {
		if a.Status == "failed" {
			hasFailed = true
			break
		}
	}

	return RedactRepairReport(port.RepairReport{
		OK:         !hasFailed && postReport.OK,
		Actions:    actions,
		PostReport: postReport,
	}), nil
}

func (s *RepairService) repairOrphans(now time.Time) port.RepairAction {
	if s.sweepOrphans == nil {
		return port.RepairAction{
			ID:      "orphans.sweep",
			Target:  "runtime",
			Status:  "skipped",
			Message: "orphan sweeper not configured",
		}
	}
	rep := s.sweepOrphans(now)
	if strings.TrimSpace(rep.BinaryBlockReason) != "" {
		msg := strings.TrimSpace(rep.BinaryBlockMessage)
		if msg == "" {
			msg = rep.BinaryBlockReason
		}
		if rep.RemovedTemp > 0 || rep.RemovedLocks > 0 {
			msg = fmt.Sprintf("%s (also removed %d temp file(s) and %d stale lock(s) in other domains)", msg, rep.RemovedTemp, rep.RemovedLocks)
		}
		return port.RepairAction{
			ID:      "orphans.sweep",
			Target:  "runtime",
			Status:  "failed",
			Message: msg,
		}
	}
	if rep.RemovedTemp > 0 || rep.RemovedLocks > 0 {
		msg := fmt.Sprintf("removed %d orphan temp file(s) and %d stale lock(s)", rep.RemovedTemp, rep.RemovedLocks)
		if rep.IncompleteDomains > 0 {
			msg = fmt.Sprintf("%s; orphan sweep incomplete (%d domain(s) skipped)", msg, rep.IncompleteDomains)
		}
		return port.RepairAction{
			ID:      "orphans.sweep",
			Target:  "runtime",
			Status:  "fixed",
			Message: msg,
		}
	}
	if rep.IncompleteDomains > 0 {
		return port.RepairAction{
			ID:      "orphans.sweep",
			Target:  "runtime",
			Status:  "skipped",
			Message: fmt.Sprintf("orphan sweep incomplete (%d domain(s) skipped due to lock contention or inaccessible directory)", rep.IncompleteDomains),
		}
	}
	return port.RepairAction{
		ID:      "orphans.sweep",
		Target:  "runtime",
		Status:  "skipped",
		Message: "no stale temp files or dead locks found",
	}
}

func (s *RepairService) repairPathSymlink(ctx context.Context) port.RepairAction {
	rep, err := s.pathCfg.RepairManagedSymlinkIfOwned(ctx, s.pathEnv)
	if err != nil || rep.Action == "failed" {
		detail := strings.TrimSpace(rep.Error)
		if detail == "" && err != nil {
			detail = err.Error()
		}
		reason := strings.TrimSpace(rep.Reason)
		var msg string
		switch {
		case reason != "" && detail != "":
			if strings.HasPrefix(detail, reason+":") {
				msg = detail
			} else {
				msg = reason + ": " + detail
			}
		case detail != "":
			msg = detail
		default:
			msg = reason
		}
		return port.RepairAction{
			ID:      "path.symlink",
			Target:  "path",
			Status:  "failed",
			Message: msg,
		}
	}
	if rep.Action == "installed" || rep.SymlinkAction == "created" || rep.SymlinkAction == "repaired" {
		return port.RepairAction{
			ID:      "path.symlink",
			Target:  "path",
			Status:  "fixed",
			Message: fmt.Sprintf("repaired registered managed symlink (%s)", rep.SymlinkAction),
		}
	}
	msg := strings.TrimSpace(rep.Reason)
	if msg == "" {
		if rep.Action == "up_to_date" {
			msg = "managed symlink is healthy"
		} else {
			msg = "skipped managed symlink repair"
		}
	}
	return port.RepairAction{
		ID:      "path.symlink",
		Target:  "path",
		Status:  "skipped",
		Message: msg,
	}
}

func (s *RepairService) repairGlobalConfig(cwd string, now time.Time) port.RepairAction {
	if s.cfgStore == nil {
		return port.RepairAction{
			ID:      "config.recover",
			Target:  "global",
			Status:  "skipped",
			Message: "config store not configured",
		}
	}
	_, _, loadErr := s.cfgStore.LoadEffective(cwd, "")
	if loadErr == nil {
		return port.RepairAction{
			ID:      "config.recover",
			Target:  "global",
			Status:  "skipped",
			Message: "configuration is valid",
		}
	}
	restorer, ok := s.cfgStore.(corruptConfigRestorer)
	if !ok {
		return port.RepairAction{
			ID:      "config.recover",
			Target:  "global",
			Status:  "failed",
			Message: fmt.Sprintf("config store does not support undo recovery: %v", loadErr),
		}
	}
	backupPath, rErr := restorer.RestoreCorruptFromUndo(now)
	if rErr != nil {
		return port.RepairAction{
			ID:      "config.recover",
			Target:  "global",
			Status:  "failed",
			Message: rErr.Error(),
		}
	}
	if backupPath == "" {
		// Global config.jsonc itself is valid; loadErr originated from workspace .agent-hud.jsonc,
		// which doctor --fix never overwrites with global undo.
		return port.RepairAction{
			ID:      "config.recover",
			Target:  "workspace",
			Status:  "failed",
			Message: fmt.Sprintf("workspace configuration invalid (preserved untouched): %v", loadErr),
		}
	}
	return port.RepairAction{
		ID:      "config.recover",
		Target:  "global",
		Status:  "fixed",
		Message: fmt.Sprintf("restored global config from undo (corrupt original backed up to %s)", backupPath),
	}
}

func (s *RepairService) repairHost(host string, cwd string) []port.RepairAction {
	if s.settingsStore == nil {
		return []port.RepairAction{{
			ID:      "host." + host,
			Target:  host,
			Status:  "skipped",
			Message: "host settings store not configured",
		}}
	}

	// Always re-inspect live disk state (never rely solely on wire-state records).
	st, err := s.settingsStore.Inspect(host)
	if err != nil {
		return []port.RepairAction{{
			ID:      "host." + host,
			Target:  host,
			Status:  "failed",
			Message: fmt.Sprintf("inspect %s settings: %v", host, err),
		}}
	}

	appendWireStateAndStandaloneSkill := func(out []port.RepairAction, includeStandaloneSkill bool) []port.RepairAction {
		if strings.TrimSpace(st.WireStateError) != "" {
			out = append(out, port.RepairAction{
				ID:      "host." + host + ".wire_state",
				Target:  host,
				Status:  "failed",
				Message: "corrupt_wire_state: " + st.WireStateError,
			})
		}
		if includeStandaloneSkill && host != "pi" {
			switch st.SkillStatus {
			case "foreign_preserved":
				out = append(out, port.RepairAction{
					ID:      "host." + host + ".skill",
					Target:  host,
					Status:  "skipped",
					Message: fmt.Sprintf("skipped managed SKILL.md for %s (foreign_preserved)", host),
				})
			case "error":
				msg := strings.TrimSpace(st.SkillError)
				if msg == "" {
					msg = fmt.Sprintf("failed to inspect managed SKILL.md for %s", host)
				}
				out = append(out, port.RepairAction{
					ID:      "host." + host + ".skill",
					Target:  host,
					Status:  "failed",
					Message: msg,
				})
			}
		}
		return out
	}

	// Strictly protect foreign and unknown non-empty third-party configurations (doctor --fix never implies --replace).
	if st.ForeignOwner || st.Ownership == "foreign" || st.Ownership == "unknown" {
		owner := st.Ownership
		if owner == "" {
			owner = "foreign"
		}
		out := []port.RepairAction{{
			ID:      "host." + host,
			Target:  host,
			Status:  "skipped",
			Message: fmt.Sprintf("protected %s configuration (%s); doctor --fix never replaces third-party owners", host, owner),
		}}
		return appendWireStateAndStandaloneSkill(out, true)
	}

	// Never auto-wire unselected/unwired hosts, but preserve standalone foreign/error Skill & corrupt wire-state visibility.
	if st.Ownership != "owned" {
		out := []port.RepairAction{{
			ID:      "host." + host,
			Target:  host,
			Status:  "skipped",
			Message: fmt.Sprintf("%s is not wired; doctor --fix does not auto-wire unselected hosts", host),
		}}
		return appendWireStateAndStandaloneSkill(out, true)
	}

	switch host {
	case "pi":
		lowerMsg := strings.ToLower(st.StatusMessage)
		needsRepair := !st.Wired ||
			strings.Contains(lowerMsg, "legacy") ||
			strings.Contains(lowerMsg, "corrupted") ||
			strings.Contains(lowerMsg, "missing")
		if !needsRepair {
			out := []port.RepairAction{{
				ID:      "host.pi",
				Target:  "pi",
				Status:  "skipped",
				Message: "pi extension wiring and embedded package are healthy",
			}}
			return appendWireStateAndStandaloneSkill(out, false)
		}
		res, wErr := s.settingsStore.WireWithOptions("pi", s.binaryPath, port.WireOptions{
			Replace: false,
			CWD:     cwd,
		})
		if wErr != nil {
			out := []port.RepairAction{{
				ID:      "host.pi",
				Target:  "pi",
				Status:  "failed",
				Message: wErr.Error(),
			}}
			return appendWireStateAndStandaloneSkill(out, false)
		}
		out := []port.RepairAction{{
			ID:      "host.pi",
			Target:  "pi",
			Status:  "fixed",
			Message: fmt.Sprintf("migrated and verified pi extension package (%s)", res.Command),
		}}
		return appendWireStateAndStandaloneSkill(out, false)

	case "claude", "agy":
		out := make([]port.RepairAction, 0, 3)
		if st.Wired && !st.HooksWired {
			ensurer, ok := s.settingsStore.(hooksOnlyEnsurer)
			if !ok {
				out = append(out, port.RepairAction{
					ID:      "host." + host + ".hooks",
					Target:  host,
					Status:  "failed",
					Message: "settings store does not support hooks-only repair",
				})
			} else {
				targetBin := s.preferredBinaryForHost(st.Command)
				if hErr := ensurer.EnsureHooksOnly(host, targetBin); hErr != nil {
					out = append(out, port.RepairAction{
						ID:      "host." + host + ".hooks",
						Target:  host,
						Status:  "failed",
						Message: hErr.Error(),
					})
				} else {
					out = append(out, port.RepairAction{
						ID:      "host." + host + ".hooks",
						Target:  host,
						Status:  "fixed",
						Message: fmt.Sprintf("installed missing official hooks for %s", host),
					})
				}
			}
		} else {
			out = append(out, port.RepairAction{
				ID:      "host." + host,
				Target:  host,
				Status:  "skipped",
				Message: fmt.Sprintf("%s statusLine and hooks are healthy", host),
			})
		}
		if skillAct, ok := s.repairHostSkill(host, st); ok {
			out = append(out, skillAct)
		}
		return appendWireStateAndStandaloneSkill(out, false)

	default:
		msg := fmt.Sprintf("%s wiring is healthy", host)
		if !st.Wired && st.StatusMessage != "" {
			msg = st.StatusMessage
		}
		out := []port.RepairAction{{
			ID:      "host." + host,
			Target:  host,
			Status:  "skipped",
			Message: msg,
		}}
		if host == "codex" {
			if skillAct, ok := s.repairHostSkill(host, st); ok {
				out = append(out, skillAct)
			}
		}
		return appendWireStateAndStandaloneSkill(out, false)
	}
}

func (s *RepairService) repairHostSkill(host string, st port.HostWireStatus) (port.RepairAction, bool) {
	// Surface read-only Skill diagnostics BEFORE the !st.Wired write-guard so partially-enabled
	// owned hosts (e.g. Codex with MCP enabled but status_line disabled) never swallow Skill errors.
	switch st.SkillStatus {
	case "error":
		msg := strings.TrimSpace(st.SkillError)
		if msg == "" {
			msg = fmt.Sprintf("failed to inspect managed SKILL.md for %s", host)
		}
		return port.RepairAction{
			ID:      "host." + host + ".skill",
			Target:  host,
			Status:  "failed",
			Message: msg,
		}, true
	case "foreign_preserved":
		return port.RepairAction{
			ID:      "host." + host + ".skill",
			Target:  host,
			Status:  "skipped",
			Message: fmt.Sprintf("skipped managed SKILL.md for %s (foreign_preserved)", host),
		}, true
	}
	if !st.Wired {
		return port.RepairAction{}, false
	}
	switch st.SkillStatus {
	case "missing", "outdated_managed":
		ensurer, ok := s.settingsStore.(managedSkillEnsurer)
		if !ok {
			return port.RepairAction{
				ID:      "host." + host + ".skill",
				Target:  host,
				Status:  "failed",
				Message: "settings store does not support managed skill repair",
			}, true
		}
		res, err := ensurer.EnsureManagedSkillOnly(host)
		if err != nil {
			return port.RepairAction{
				ID:      "host." + host + ".skill",
				Target:  host,
				Status:  "failed",
				Message: err.Error(),
			}, true
		}
		if res.Updated {
			return port.RepairAction{
				ID:      "host." + host + ".skill",
				Target:  host,
				Status:  "fixed",
				Message: fmt.Sprintf("synchronized managed SKILL.md for %s", host),
			}, true
		}
		return port.RepairAction{
			ID:      "host." + host + ".skill",
			Target:  host,
			Status:  "skipped",
			Message: fmt.Sprintf("managed SKILL.md for %s (%s)", host, res.Status),
		}, true
	case "skipped_opt_out":
		return port.RepairAction{
			ID:      "host." + host + ".skill",
			Target:  host,
			Status:  "skipped",
			Message: fmt.Sprintf("skipped managed SKILL.md for %s (%s)", host, st.SkillStatus),
		}, true
	default:
		return port.RepairAction{}, false
	}
}

func (s *RepairService) preferredBinaryForHost(statusLineCmd string) string {
	tok := firstCommandToken(statusLineCmd)
	if tok != "" {
		trimmed := strings.TrimRight(tok, `/\`)
		base := trimmed
		if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 {
			base = trimmed[idx+1:]
		}
		low := strings.ToLower(base)
		if low == "agent-hud" || low == "agent-hud.exe" {
			return tok
		}
	}
	return s.binaryPath
}

func firstCommandToken(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	var b strings.Builder
	inSingle := false
	inDouble := false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				b.WriteByte(ch)
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				inDouble = false
			} else if ch == '\\' && i+1 < len(cmd) && (cmd[i+1] == '"' || cmd[i+1] == '\\') {
				i++
				b.WriteByte(cmd[i])
			} else {
				b.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case ' ', '\t', '\r', '\n':
			return b.String()
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '\\':
			if i+1 < len(cmd) && (cmd[i+1] == '\'' || cmd[i+1] == '"' || cmd[i+1] == ' ') {
				i++
				b.WriteByte(cmd[i])
			} else {
				b.WriteByte(ch)
			}
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func (s *RepairService) repairDaemon(ctx context.Context) port.RepairAction {
	if s.daemonCtrl == nil {
		return port.RepairAction{
			ID:      "daemon.recycle",
			Target:  "daemon",
			Status:  "skipped",
			Message: "daemon controller not configured",
		}
	}
	res, err := s.daemonCtrl.ShutdownIfOutdated(ctx, s.version)
	if err != nil {
		return port.RepairAction{
			ID:      "daemon.recycle",
			Target:  "daemon",
			Status:  "failed",
			Message: err.Error(),
		}
	}
	msg := strings.TrimSpace(res.Message)
	switch res.Action {
	case "shutdown", "removed_stale_socket":
		if msg == "" {
			msg = res.Action
		}
		return port.RepairAction{
			ID:      "daemon.recycle",
			Target:  "daemon",
			Status:  "fixed",
			Message: msg,
		}
	case "skipped", "not_running":
		if msg == "" {
			msg = "no companion daemon action needed"
		}
		return port.RepairAction{
			ID:      "daemon.recycle",
			Target:  "daemon",
			Status:  "skipped",
			Message: msg,
		}
	default:
		if msg == "" {
			msg = "companion daemon repair failed"
		}
		return port.RepairAction{
			ID:      "daemon.recycle",
			Target:  "daemon",
			Status:  "failed",
			Message: msg,
		}
	}
}

func verifyPostConditions(actions []port.RepairAction, post port.DoctorReport) {
	hostByID := make(map[string]port.HostCheck, len(post.Hosts))
	for _, h := range post.Hosts {
		hostByID[h.Host] = h
	}

	for i := range actions {
		a := &actions[i]
		if a.Status != "fixed" {
			continue
		}
		switch a.ID {
		case "path.symlink":
			if post.Binary != nil && post.Binary.ManagedSymlinkStatus != "ok" {
				a.Status = "failed"
				a.Message = fmt.Sprintf("%s (post-check failed: managedSymlinkStatus=%s)", a.Message, post.Binary.ManagedSymlinkStatus)
			}
		case "config.recover":
			if !post.ConfigValid {
				a.Status = "failed"
				a.Message = fmt.Sprintf("%s (post-check failed: %s)", a.Message, post.ConfigError)
			}
		case "host.pi":
			hc, ok := hostByID["pi"]
			lower := strings.ToLower(hc.StatusMessage)
			if !ok || !hc.Wired || strings.Contains(lower, "legacy") || strings.Contains(lower, "corrupted") {
				a.Status = "failed"
				a.Message = fmt.Sprintf("%s (post-check failed: wired=%v %s)", a.Message, hc.Wired, hc.StatusMessage)
			}
		case "host.claude.hooks", "host.agy.hooks":
			hc, ok := hostByID[a.Target]
			if !ok || !hc.Wired || !hc.HooksWired {
				a.Status = "failed"
				a.Message = fmt.Sprintf("%s (post-check failed: wired=%v hooksWired=%v)", a.Message, hc.Wired, hc.HooksWired)
			}
		case "host.claude.skill", "host.agy.skill", "host.codex.skill":
			hc, ok := hostByID[a.Target]
			if !ok || hc.SkillStatus != "installed_managed" {
				a.Status = "failed"
				a.Message = fmt.Sprintf("%s (post-check failed: skillStatus=%s)", a.Message, hc.SkillStatus)
			}
		case "daemon.recycle":
			if post.Daemon != nil && (post.Daemon.StaleSocket || post.Daemon.VersionMismatch) {
				a.Status = "failed"
				a.Message = fmt.Sprintf("%s (post-check failed: running=%v stale=%v versionMismatch=%v)", a.Message, post.Daemon.Running, post.Daemon.StaleSocket, post.Daemon.VersionMismatch)
			}
		}
	}
}
