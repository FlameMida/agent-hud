package port_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/port"
)

func validBaseJournal(hosts []string, includeDaemon bool, purgeCache, purgeConfig, purgePi, purgeBin, purgeAll bool) port.UninstallJournal {
	req := port.UninstallJournalRequest{
		Hosts:          hosts,
		PurgeCache:     purgeCache,
		PurgeConfig:    purgeConfig,
		PurgePiPackage: purgePi,
		PurgeBinary:    purgeBin,
		PurgeAll:       purgeAll,
	}
	return port.UninstallJournal{
		SchemaVersion: 1,
		RunID:         "0123456789abcdef0123456789abcdef",
		StartedAtUnix: 1700000000,
		UpdatedAtUnix: 1700000010,
		Request:       req,
		Steps:         port.BuildInitialUninstallJournalSteps(req, includeDaemon),
	}
}

func TestUninstallJournalValidationPositiveThreeResumeAndNegativeMatrix(t *testing.T) {
	const validReqID = "abcdef0123456789abcdef0123456789"

	t.Run("positive_matrix", func(t *testing.T) {
		// 1. Single / subset / all hosts + various purge combos + with/without daemon.
		combos := []struct {
			name          string
			hosts         []string
			includeDaemon bool
			requireDaemon bool
			cache         bool
			cfg           bool
			pi            bool
			bin           bool
			all           bool
		}{
			{"single_host_no_purge_with_daemon", []string{"claude"}, true, true, false, false, false, false, false},
			{"single_host_no_daemon_optional", []string{"pi"}, false, false, false, false, false, false, false},
			{"subset_hosts_partial_purge", []string{"claude", "codex"}, true, true, true, true, false, false, false},
			{"all_hosts_purge_all", []string{"claude", "agy", "pi", "codex"}, true, true, false, false, false, false, true},
			{"all_hosts_explicit_all_flags", []string{"claude", "agy", "pi", "codex"}, true, false, true, true, true, true, true},
			{"subset_binary_only", []string{"agy", "pi"}, false, false, false, false, true, true, false},
		}
		for _, tc := range combos {
			t.Run(tc.name, func(t *testing.T) {
				j := validBaseJournal(tc.hosts, tc.includeDaemon, tc.cache, tc.cfg, tc.pi, tc.bin, tc.all)
				if err := port.ValidateUninstallJournal(j, tc.requireDaemon); err != nil {
					t.Fatalf("expected valid journal for %s, got: %v", tc.name, err)
				}
			})
		}

		// 2. Three-resume progression: in_progress+BinaryDeleteAttempted -> failed -> blocked_by_prior_failure -> done.
		for _, st := range []string{"in_progress", "failed", "blocked_by_prior_failure", "manual_required", "done"} {
			j := validBaseJournal([]string{"claude", "agy", "pi", "codex"}, true, false, false, false, false, true)
			binIdx := len(j.Steps) - 1
			j.Steps[binIdx].Status = st
			j.Steps[binIdx].BinaryDeleteAttempted = true
			if st == "done" {
				j.Steps[binIdx].BinaryRemoved = true
			}
			if err := port.ValidateUninstallJournal(j, true); err != nil {
				t.Fatalf("purge.binary status=%s with BinaryDeleteAttempted=true should be valid, got: %v", st, err)
			}
		}

		// 3. BinaryRemoved=true preserved across in_progress -> skipped (on resume) -> done.
		for _, st := range []string{"in_progress", "skipped", "failed", "blocked_by_prior_failure", "manual_required", "done"} {
			j := validBaseJournal([]string{"claude"}, true, false, false, false, true, false)
			binIdx := len(j.Steps) - 1
			j.Steps[binIdx].Status = st
			j.Steps[binIdx].BinaryDeleteAttempted = true
			j.Steps[binIdx].BinaryRemoved = true
			if err := port.ValidateUninstallJournal(j, true); err != nil {
				t.Fatalf("purge.binary status=%s with BinaryRemoved=true should be valid, got: %v", st, err)
			}
		}

		// 4. Legacy V1 journal omitting optional slices/fields + completed daemon step keeping valid latch triple.
		legacy := port.UninstallJournal{
			SchemaVersion: 1,
			RunID:         "legacy-v1-run",
			Request: port.UninstallJournalRequest{
				Hosts:      []string{"claude", "pi"},
				PurgeCache: true,
			},
			Steps: []port.UninstallJournalStep{
				{ID: "host.claude", Phase: "phase_a", Target: "claude", Status: "partial_foreign_preserved"},
				{ID: "host.pi", Phase: "phase_a", Target: "pi", Status: "done", PiRestoreAction: "replaced_source"},
				{
					ID:                     "daemon.shutdown",
					Phase:                  "phase_a",
					Target:                 "daemon",
					Status:                 "done",
					ShutdownRequestID:      validReqID,
					DaemonInstanceID:       "inst-completed",
					DaemonInstancePID:      4242,
					UnresolvedFlushFailure: false,
				},
				{ID: "purge.cache", Phase: "phase_b", Target: "cache", Status: "done"},
			},
		}
		if err := port.ValidateUninstallJournal(legacy, true); err != nil {
			t.Fatalf("legacy V1 journal with completed daemon triple must be accepted: %v", err)
		}

		// 5. Active daemon latch (UnresolvedFlushFailure=true) in in_progress or failed with valid triple.
		for _, st := range []string{"in_progress", "failed"} {
			j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
			j.Steps[1].Status = st
			j.Steps[1].ShutdownRequestID = validReqID
			j.Steps[1].DaemonInstanceID = "inst-A"
			j.Steps[1].DaemonInstancePID = 1234
			j.Steps[1].UnresolvedFlushFailure = true
			if err := port.ValidateUninstallJournal(j, true); err != nil {
				t.Fatalf("active daemon latch status=%s must be accepted: %v", st, err)
			}
		}
	})

	t.Run("negative_matrix", func(t *testing.T) {
		cases := []struct {
			name          string
			requireDaemon bool
			mutate        func() port.UninstallJournal
			wantSubstr    string
		}{
			{
				name:          "wrong_schema_version",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.SchemaVersion = 2
					return j
				},
			},
			{
				name:          "empty_run_id",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.RunID = "   "
					return j
				},
			},
			{
				name:          "empty_hosts",
				requireDaemon: false,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, false, false, false, false, false, false)
					j.Request.Hosts = nil
					return j
				},
			},
			{
				name:          "duplicate_or_noncanonical_hosts",
				requireDaemon: false,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude", "pi"}, false, false, false, false, false, false)
					j.Request.Hosts = []string{"pi", "claude"}
					return j
				},
			},
			{
				name:          "empty_steps",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps = nil
					return j
				},
			},
			{
				name:          "reordered_phase_b",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, true)
					// Swap purge.cache and purge.binary.
					j.Steps[2], j.Steps[6] = j.Steps[6], j.Steps[2]
					return j
				},
			},
			{
				name:          "duplicate_step",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, true, false, false, false, false)
					j.Steps = append(j.Steps, j.Steps[2])
					return j
				},
			},
			{
				name:          "missing_required_daemon_step",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					return validBaseJournal([]string{"claude"}, false, true, false, false, false, false)
				},
			},
			{
				name:          "renamed_daemon_step",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[1].ID = "daemon.stop"
					return j
				},
			},
			{
				name:          "invalid_status_manual_required_on_host",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[0].Status = "manual_required"
					return j
				},
			},
			{
				name:          "invalid_status_partial_foreign_on_daemon",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[1].Status = "partial_foreign_preserved"
					return j
				},
			},
			{
				name:          "non_binary_step_with_binary_checkpoint",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, true, false, false, false, false)
					j.Steps[2].Status = "done"
					j.Steps[2].BinaryDeleteAttempted = true
					return j
				},
			},
			{
				name:          "binary_removed_without_delete_attempted",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, true, false)
					j.Steps[2].Status = "done"
					j.Steps[2].BinaryDeleteAttempted = false
					j.Steps[2].BinaryRemoved = true
					return j
				},
			},
			{
				name:          "binary_checkpoint_on_pending_status",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, true, false)
					j.Steps[2].Status = "pending"
					j.Steps[2].BinaryDeleteAttempted = true
					return j
				},
			},
			{
				name:          "non_daemon_step_with_daemon_latch_fields",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[0].ShutdownRequestID = validReqID
					return j
				},
			},
			{
				name:          "half_baked_latch_triple_unresolved_pid_zero",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[1].Status = "in_progress"
					j.Steps[1].ShutdownRequestID = validReqID
					j.Steps[1].DaemonInstanceID = "inst-A"
					j.Steps[1].DaemonInstancePID = 0
					j.Steps[1].UnresolvedFlushFailure = true
					return j
				},
				wantSubstr: "daemon_flush_unverified",
			},
			{
				name:          "half_baked_latch_triple_resolved_missing_instance",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[1].Status = "done"
					j.Steps[1].ShutdownRequestID = validReqID
					j.Steps[1].DaemonInstanceID = ""
					j.Steps[1].DaemonInstancePID = 1234
					j.Steps[1].UnresolvedFlushFailure = false
					return j
				},
			},
			{
				name:          "unresolved_flush_failure_on_done_status",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[1].Status = "done"
					j.Steps[1].ShutdownRequestID = validReqID
					j.Steps[1].DaemonInstanceID = "inst-A"
					j.Steps[1].DaemonInstancePID = 1234
					j.Steps[1].UnresolvedFlushFailure = true
					return j
				},
			},
			{
				name:          "invalid_shutdown_request_id_non_hex",
				requireDaemon: true,
				mutate: func() port.UninstallJournal {
					j := validBaseJournal([]string{"claude"}, true, false, false, false, false, false)
					j.Steps[1].Status = "failed"
					j.Steps[1].ShutdownRequestID = "not-a-valid-hex-request-id!!"
					j.Steps[1].DaemonInstanceID = "inst-A"
					j.Steps[1].DaemonInstancePID = 1234
					j.Steps[1].UnresolvedFlushFailure = true
					return j
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := port.ValidateUninstallJournal(tc.mutate(), tc.requireDaemon)
				if err == nil {
					t.Fatalf("case %s: expected validation error, got nil", tc.name)
				}
				if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("case %s: error %q missing expected substring %q", tc.name, err.Error(), tc.wantSubstr)
				}
			})
		}
	})
}
