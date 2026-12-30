package port

import (
	"fmt"
	"strings"
)

var canonicalJournalHosts = []string{"claude", "agy", "pi", "codex"}

func canonicalJournalHostIndex(h string) int {
	for i, c := range canonicalJournalHosts {
		if h == c {
			return i
		}
	}
	return -1
}

func plannedJournalPurgeTargets(eff UninstallJournalRequest) []string {
	var out []string
	if eff.PurgeCache || eff.PurgeAll {
		out = append(out, "cache")
	}
	if eff.PurgePiPackage || eff.PurgeAll {
		out = append(out, "pi_package")
	}
	if eff.PurgeConfig || eff.PurgeAll {
		out = append(out, "config")
	}
	if eff.PurgeAll {
		out = append(out, "data_residuals")
	}
	if eff.PurgeBinary || eff.PurgeAll {
		out = append(out, "binary")
	}
	return out
}

// BuildInitialUninstallJournalSteps generates the canonical ordered step list for an
// UninstallJournalRequest. Shared as the single source of truth between UninstallService
// and ValidateUninstallJournal.
func BuildInitialUninstallJournalSteps(eff UninstallJournalRequest, includeDaemon bool) []UninstallJournalStep {
	steps := make([]UninstallJournalStep, 0, len(eff.Hosts)+6)
	for _, h := range eff.Hosts {
		steps = append(steps, UninstallJournalStep{
			ID:                      "host." + h,
			Phase:                   "phase_a",
			Target:                  h,
			Status:                  "pending",
			AffectedPaths:           []string{},
			PreservedPaths:          []string{},
			ExpectedRestoredSources: []string{},
		})
	}
	if includeDaemon {
		steps = append(steps, UninstallJournalStep{
			ID:                      "daemon.shutdown",
			Phase:                   "phase_a",
			Target:                  "daemon",
			Status:                  "pending",
			AffectedPaths:           []string{},
			PreservedPaths:          []string{},
			ExpectedRestoredSources: []string{},
		})
	}
	for _, pt := range plannedJournalPurgeTargets(eff) {
		steps = append(steps, UninstallJournalStep{
			ID:                      "purge." + pt,
			Phase:                   "phase_b",
			Target:                  pt,
			Status:                  "pending",
			AffectedPaths:           []string{},
			PreservedPaths:          []string{},
			ExpectedRestoredSources: []string{},
		})
	}
	return steps
}

func isValidJournalShutdownRequestID(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) < 16 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

func isValidHostStepStatus(st string) bool {
	switch st {
	case "pending", "in_progress", "done", "skipped", "partial_foreign_preserved", "failed", "blocked_by_prior_failure":
		return true
	default:
		return false
	}
}

func isValidDaemonStepStatus(st string) bool {
	switch st {
	case "pending", "in_progress", "done", "skipped", "failed", "blocked_by_prior_failure":
		return true
	default:
		return false
	}
}

func isValidPurgeStepStatus(st string) bool {
	switch st {
	case "pending", "in_progress", "done", "skipped", "failed", "blocked_by_prior_failure", "manual_required":
		return true
	default:
		return false
	}
}

func isValidBinaryCheckpointStatus(st string) bool {
	switch st {
	case "in_progress", "done", "skipped", "failed", "manual_required", "blocked_by_prior_failure":
		return true
	default:
		return false
	}
}

// ValidateUninstallJournal verifies structural and semantic consistency of a persisted
// UninstallJournal without performing any filesystem I/O.
// When requireDaemonStep is true, the journal must include the canonical daemon.shutdown step;
// when false, either presence or absence of daemon.shutdown is accepted if the rest of the
// step sequence matches BuildInitialUninstallJournalSteps exactly.
func ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error {
	if j.SchemaVersion != 1 {
		return fmt.Errorf("unsupported uninstall journal schemaVersion %d (want 1)", j.SchemaVersion)
	}
	if strings.TrimSpace(j.RunID) == "" {
		return fmt.Errorf("uninstall journal missing runId")
	}

	if len(j.Request.Hosts) == 0 {
		return fmt.Errorf("uninstall journal has empty hosts list")
	}
	prevHostIdx := -1
	for _, h := range j.Request.Hosts {
		idx := canonicalJournalHostIndex(h)
		if idx < 0 {
			return fmt.Errorf("uninstall journal contains unsupported host %q", h)
		}
		if idx <= prevHostIdx {
			return fmt.Errorf("uninstall journal hosts must be unique and in canonical order, got %v", j.Request.Hosts)
		}
		prevHostIdx = idx
	}

	if len(j.Steps) == 0 {
		return fmt.Errorf("uninstall journal has empty steps")
	}

	daemonCount := 0
	for _, st := range j.Steps {
		if st.ID == "daemon.shutdown" {
			daemonCount++
		}
	}
	if daemonCount > 1 {
		return fmt.Errorf("uninstall journal contains duplicate daemon.shutdown steps")
	}
	hasDaemonStep := daemonCount == 1
	if requireDaemonStep && !hasDaemonStep {
		return fmt.Errorf("uninstall journal missing required daemon.shutdown step")
	}

	expected := BuildInitialUninstallJournalSteps(j.Request, hasDaemonStep)
	if len(j.Steps) != len(expected) {
		return fmt.Errorf("uninstall journal step count %d does not match expected %d", len(j.Steps), len(expected))
	}

	for i, st := range j.Steps {
		exp := expected[i]
		if st.ID != exp.ID || st.Phase != exp.Phase || st.Target != exp.Target {
			return fmt.Errorf("uninstall journal step[%d] = (%s, %s, %s), want (%s, %s, %s)",
				i, st.ID, st.Phase, st.Target, exp.ID, exp.Phase, exp.Target)
		}

		switch {
		case strings.HasPrefix(st.ID, "host."):
			if !isValidHostStepStatus(st.Status) {
				return fmt.Errorf("uninstall journal step %s has invalid status %q", st.ID, st.Status)
			}
		case st.ID == "daemon.shutdown":
			if !isValidDaemonStepStatus(st.Status) {
				return fmt.Errorf("uninstall journal step %s has invalid status %q", st.ID, st.Status)
			}
		case strings.HasPrefix(st.ID, "purge."):
			if !isValidPurgeStepStatus(st.Status) {
				return fmt.Errorf("uninstall journal step %s has invalid status %q", st.ID, st.Status)
			}
		}

		// Binary checkpoint fields belong exclusively to purge.binary.
		if st.ID != "purge.binary" {
			if st.BinaryDeleteAttempted || st.BinaryRemoved {
				return fmt.Errorf("uninstall journal step %s must not carry binary checkpoint fields", st.ID)
			}
		} else {
			if st.BinaryRemoved && !st.BinaryDeleteAttempted {
				return fmt.Errorf("uninstall journal step purge.binary has binaryRemoved=true without binaryDeleteAttempted=true")
			}
			if (st.BinaryDeleteAttempted || st.BinaryRemoved) && !isValidBinaryCheckpointStatus(st.Status) {
				return fmt.Errorf("uninstall journal step purge.binary has binary checkpoint in invalid status %q", st.Status)
			}
		}

		// Pi restore fields belong exclusively to host.pi.
		if st.ID != "host.pi" {
			if strings.TrimSpace(st.PiRestoreAction) != "" || len(st.ExpectedRestoredSources) > 0 {
				return fmt.Errorf("uninstall journal step %s must not carry Pi restore fields", st.ID)
			}
		}

		// Daemon latch triple belongs exclusively to daemon.shutdown.
		if st.ID != "daemon.shutdown" {
			if st.ShutdownRequestID != "" || st.DaemonInstanceID != "" || st.DaemonInstancePID != 0 || st.UnresolvedFlushFailure {
				return fmt.Errorf("uninstall journal step %s must not carry daemon shutdown latch fields", st.ID)
			}
		} else {
			allEmpty := st.ShutdownRequestID == "" && st.DaemonInstanceID == "" && st.DaemonInstancePID == 0
			allValid := isValidJournalShutdownRequestID(st.ShutdownRequestID) &&
				strings.TrimSpace(st.DaemonInstanceID) != "" &&
				st.DaemonInstancePID > 0
			if st.UnresolvedFlushFailure {
				if st.Status != "in_progress" && st.Status != "failed" {
					return fmt.Errorf("daemon_flush_unverified: uninstall journal daemon.shutdown has unresolvedFlushFailure=true with invalid status %q", st.Status)
				}
				if !allValid {
					return fmt.Errorf("daemon_flush_unverified: uninstall journal daemon.shutdown has incomplete or invalid latch triple (requestId=%q instanceId=%q pid=%d)",
						st.ShutdownRequestID, st.DaemonInstanceID, st.DaemonInstancePID)
				}
			} else {
				if !allEmpty {
					if !allValid || st.Status == "pending" {
						return fmt.Errorf("uninstall journal daemon.shutdown has incomplete or invalid shutdown triple (status=%q requestId=%q instanceId=%q pid=%d)",
							st.Status, st.ShutdownRequestID, st.DaemonInstanceID, st.DaemonInstancePID)
					}
				}
			}
		}
	}

	return nil
}
