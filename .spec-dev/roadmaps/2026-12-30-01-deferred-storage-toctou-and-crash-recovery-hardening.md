# Deferred Initiative: Storage TOCTOU, Crash-Recovery & Multi-Target Isolation Hardening

**Status**: Deferred Backlog (split out from `2026-12-29-02-cobra-cli-and-human-output` on 2026-12-30)
**Full Pre-Split Design Snapshot**: Git commit `deb77269e91ca46e44d54fce623486aaaba47689` (`git show deb7726:.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/cobra-cli-and-human-output-design.md` and `git show deb7726:.spec-dev/2026-12-29-02-cobra-cli-and-human-output/plan/cobra-cli-and-human-output-plan.md`)

## 1. Why This Was Split Out

During independent pre-implementation reviews of `2026-12-29-02-cobra-cli-and-human-output` (originally scoped to Cobra CLI governance, dual-stream 5-language human Presenter, and Agy context-length default-on fix), service-layer truth checks progressively expanded into a full OS-level adversarial filesystem TOCTOU, crash-recovery, and multi-target uninstall isolation rewrite.

By Round 61, independent review confirmed **0 Blockers and 0 Majors** across Cobra CLI, 5-language auto-detection, dual-stream Presenter, and Agy context-length matching, while all remaining findings (6 Majors, 7 Minors) resided exclusively in this storage/crash-recovery subsystem. Per user decision (Option A), this hardening work is preserved here as an independent follow-up initiative so the CLI/Presenter/Agy delivery can converge cleanly and ship first.

## 2. Preserved Deferred Workstreams (Available in `deb7726`)

1. **Cross-Platform Non-Blocking Directory & File-Identity Primitives (`internal/adapter/outbound/storage/paths`)**:
   - `FileIdentity` (Unix full-width `(dev, ino)` + Windows 128-bit `FILE_ID_INFO` via `GetFileInformationByHandleEx`, fail-closed on unsupported volumes).
   - `PinnedDir`, `PinnedSubdir`, `PinnedRegularFile`, `PinnedSymlink`, `ReadBoundedRegularFileNoBlock`, `ReadRegularFileNoFollow`, `HashRegularFileNoFollow`, `WriteFileAtomicAndPin`, `ReplaceVerifiedRegularFilePinned`, `MoveFileNoReplaceBetweenPinnedDirs`, and Windows native 5-arg `openChildRelativeNoFollowWindows` (`NtCreateFile` + `FileAttributeTagInfo`).
   - Full-lifetime kernel exclusive token locks (`paths.go`), `reclaimStaleTokenLockInPinnedDir`, and `ProtectedLifecycleLockPaths`.
2. **Daemon Socket & Cache-Root Pinning / Cross-Cache Isolation (`internal/adapter/inbound/daemon`, `internal/adapter/outbound/storage/cache`, `internal/adapter/outbound/pricing`, `internal/adapter/outbound/sync`, `adapters/pi/client.ts`)**:
   - Persistent `sock+".flock"` kernel lease, `ResolveSocketParent`, `RemoveStaleSocketWithLease`, 16-byte nonce self-connect verification, Darwin `netstat` / Linux `/proc/net/unix` checks, raw control-character pre-trim rejection across Go and Pi TS client.
   - `ReceiptRootPin` reference-counted binding across all 11 cache-domain components (`CostLedger`, `SessionSnapshotStore` + `.hmac.key.lock`, `QuotaSnapshotStore`, `CostStateStore`, `FileCache`, `HookEventStore`, `*CacheLeaseAcquirer`, `pricing.CatalogStore`, `update.StateStore`, `sync.BackgroundTrigger`, `sync.BackgroundUpdateTrigger`), bounded shutdown step budgets (`StopPeriodicFlushBounded`), and platform non-reap detached process observers (`proc_wait_{linux,darwin,other_unix}.go`).
   - `HelloResponse.CacheDirHash`, `DaemonReceiptRootValidator`, `DaemonReceiptRootScoped`, `WithExpectedCacheDir`, `WithLatchedDaemonTarget`.
3. **Config, Sync, Quota & Update Size/FIFO & Stage-Transaction Hardening (`jsonc`, `i18n`, `pricing`, `sync`, `update`, `settings`)**:
   - Non-blocking FIFO/symlink protection and symmetric byte caps (`4 MiB` JSONC/pricing/host settings, `2 MiB` custom i18n, `1 MiB` sync/quota/update states) + explicit `prevUndoErr` propagation in `jsonc`.
   - `port.StageTransaction` / `StageTransactionStarter` / `StageTransactionDirStarter`, pre-probe executable continuity verification, `ExecPostApplyRunner` publish-lock continuity, and `CheckedSyncStateStore` / `CheckedUpdateStateStore`.
4. **POSIX Managed Symlink 4-Lock Three-Checkpoint Hardening (`paths/path_common.go`)**:
   - `normalizePOSIXHomePath`, 4-lock (`L1a SH -> L1b SH -> publish.flock EX -> path-home.lock EX`) baseline pinning, `PinnedSymlink`, and Checkpoint 1A/1B/2 + checked rollback recovery.
5. **Pi Package Activation Transaction & Multi-Target Uninstall Isolation (`settings`, `paths/manifest_leaf.go`, `paths/uninstall_cleaner.go`, `app/uninstall_service.go`, `adapters/pi/commands.ts`)**:
   - Two-phase `CleanManifestOwnedDir` / `BeginManifestCleanupWithHooks` / `CommitAndGC` (`.cleanup-meta.json`) and persistent `pi-package.tx.json` + `PiActivationTxRecoverer`.
   - Target-scoped `wire-state`/`backups` slots, `dep-watch`, `HostCollisionPreflighter`, `HostMutationPreflighter`, `OtherTargetDependencyInspector`, `TargetScopedHostFinalizer`, `LegacyResumeJournalSaver` (`1 MiB` steady-state / `16 MiB` legacy resume), and Pi `40 MiB` interactive uninstall buffer/preflight handling.

## 3. Open Design Issues Recorded at Split Point (Round 61 Baseline)

When resuming this deferred initiative from commit `deb7726`, address these 6 Majors and 7 Minors first (and prefer conservative fail-closed boundaries over expanding state machines):

- **Majors**:
  1. `R61-M01`: Historical pre-upgrade `replaced_source` retry edge cases (`skipped/false` overwrite on second old-version `--resume`, Phase B still `pending` after crash, mixed managed+custom `--purge-pi-package`).
  2. `R61-M02`: Skipped-host `dep-watch` creation when logical settings path / `HOME` changed prior to upgrade resume.
  3. `R61-M03`: Ordering between `PiActivationTxRecoverer` (under `L1a EX`) and authoritative purge dependency snapshot (unselected Pi rollback restoring a managed Pi-package reference after Phase A/B dependency check ran).
  4. `R61-M04`: Persisting original parent-directory identity across crash in `BackupTx`/`SettingsTx` (hard link to published file in replaced directory preserves file identity).
  5. `R61-M05`: POSIX `Linkat+Unlinkat` fallback unlinking a replacement source after successful linking.
  6. `R61-M06`: Interaction between `ErrPublishedOwnershipLost` and Pi's mandatory rollback state machine.
- **Minors**:
  - `R61-m01` (Plan vs Apply exit contract in preflight regression), `R61-m02` (Pi interactive uninstall HUD disconnect on preflight failure), `R61-m03` (manual reconciliation advice broadening uninstall scope), `R61-m04` (deleted deferred backups remaining in final `PreservedPaths`), `R61-m05` (`dep-watch` 64 KiB cap with `OriginalPATH` omitted), `R61-m06` (asymmetric barrier in two-writer `pi-package.lock` test), `R61-m07` (distinct predicates for `localPath` dir vs `localPath/package.json` regular file).
