# Lifecycle, push, computer and build services (FEN-1166)

Group 5, 2026-12-07 (UTC+8). This completes the five-group Fenbase reuse plan on
top of groups 1–4. All methods use the existing SCRAM/HBA connection and recheck
workspace grants and principal epochs. The central server does not execute tool
commands, browsers or builds locally.

## Mobile push

`push.register`, `push.remove`, `push.list` and `push.notify` reuse
`internal/board`'s `PushDevice`, `Notification`, `RegisterPushDevice`,
`RemovePushDevice`, `PushDeviceNames` and `Notify` (including `PushSend` and
`PushURL`). Device handles are stored under each authenticated user's private
`servicescope.Scope.Home/board/push-devices.json`, never in the workspace-shared
board storage, so workspace members cannot read or modify each other's phones.
`push.list` omits opaque handles.

Canonical pending approvals (`request.pending`), terminal turns
(`turn.completed`) and completed board thread reports (`CompleteWithKey`)
trigger asynchronous best-effort push delivery to the authorized owner,
deduplicated by canonical event key so replays and resumed devices do not emit
duplicate notifications. The external Cloudflare Worker APNs delivery boundary
and credentials remain unchanged.

## Browser and computer surfaces

`computer.start`, `computer.status`, `computer.done` and `computer.action`
integrate `internal/board`'s `ComputerMessage` lifecycle (`PostComputer`,
`PostComputerForThread`, `FinishComputer`, `ComputerState`) with Fenbase's
remote execution boundary (`executeOperation`).

- `computer.start` requires the workspace owner, validates `http(s)` URLs
  without embedded credentials, posts an active computer card to the workspace
  board when initialized (retiring prior active surfaces), and optionally
  dispatches `fennec-terminal computer start` to the remote workspace endpoint.
- `computer.status` reads surface state and reconciles with `board.ComputerState`.
- `computer.done` marks the surface `done` or `failed` in both Fenbase state and
  the workspace board.
- `computer.action` and MCP `computer_action` validate actions against the
  existing `internal/computer` subcommand allowlist (`tabs`, `open`, `nav`,
  `wait`, `snapshot`, `click`, `fill`, `select`, `press`, `eval`, `screenshot`,
  `upload`, `download`, `close-tab`, `desktop`) and execute exclusively on the
  remote workspace endpoint via `executeOperation` with `operation_id`
  deduplication. No browser process runs in the central server.

## Archive, fork, retention, backup and idle unload

`fenbase.Store` implements `agentservice.SessionLifecycle` (`Archive`,
`Unarchive`, `Delete`) and adds `Fork`. `agentservice.AdapterCapabilities`
advertises `Archive: true`, `Delete: true`, and `Fork: true` for Codex adapters
(`codex`, `codex-desktop`); unsupported adapters explicitly reject fork.

- **`session.archive` / `session.unarchive` / `session.delete`**: Archiving
  requires the session owner, rejects active/uncertain jobs, unloads any running
  host cleanly, records `ArchivedAt`, appends `session.archived`, and releases
  eligible idle connected workspace leases when no active sessions or jobs
  remain. Archived history remains readable through `session.attach` and
  `trajectory.export`; starting or sending input requires `session.unarchive`,
  which restores `stopped` state with native provenance intact. Deletion refuses
  running sessions or unresolved/uncertain executions and removes both state and
  session storage.
- **`session.fork`**: Records `ParentID`, `ForkSequence` and `ForkTurn`, copies
  canonical trajectory events `1..boundary` into the child's own `trajectory.log`
  (expiring any `request.pending` so a fork cannot answer the parent's native
  callbacks), and appends `session.forked`. Parent `home/` credential files are
  never copied, workspace files are not snapshotted, and subsequent parent
  retention or deletion cannot break a fork.
- **Idle unload, memory limits and eviction (`lifecycle.status`, `Config.Lifecycle`)**:
  `maintainLifecycle` unloads hosts idle past `idle_unload_seconds` and evicts
  least-recently-active hosts when `max_active_hosts` or `max_host_memory_mb`
  (Linux `/proc/<pid>/statm` RSS) is exceeded. Eviction strictly skips any host
  with an active turn, pending/uncertain approval, or active/uncertain job.
- **Retention (`session.retention`, `retention.run`)**: Archived sessions older
  than `archive_retention_days` are purged unless pinned by `retain_until` or
  holding active/uncertain jobs.
- **Backup and restore (`backup.create`, `backup.list`, `backup.inspect`, `backup.restore`)**:
  Reuses `internal/cloudarchive.Export`, `Inspect` and `ImportWithOptions` with
  a scoped `BoardRoot` for workspace board/knowledge/attachments, bundled with
  workspace session metadata and `trajectory.log` files in a SHA-256 verified
  zstd tar archive. User credential homes and secrets are excluded. Restore
  verifies all checksums before mutating state and skips already-existing
  sessions without touching live hosts.

## Build dispatch and scheduling

`build.plan`, `build.dispatch`, `build.stats`, `worker.metrics` and MCP
`build_dispatch` reuse `internal/placement` (`Decide`, `Rank`, `HasRoom`,
`ReservedRoom`, `Record`, `Append`, `Read`, `Stats`) and
`internal/builddispatch.ExitDeferred` (75).

- Candidate workers are assembled from the workspace's connected worker (with
  reported `os` and `tailnet.Metrics`), paired machine, and ready Runta leases.
  The central server passes empty cloud metrics/OS to `placement.Decide` so
  builds are never placed locally on the central server.
- When all compatible workers are busy, `build.plan` and `build.dispatch` return
  `deferred: true` with `exit_code: 75` without running the command; `--reserve`
  semantics (`reserve: true` with explicit `worker`) reuse
  `placement.ReservedRoom` and prepend `FENNEC_BUILD_ADMISSION=reserved`.
- Dispatched builds run through group 4's `executeOperation` (requiring
  `operation_id`, enforcing `max_jobs_per_user`, generation fencing and audit)
  and record placement decisions in the user's scoped ledger via
  `placement.Append` / `placement.Read` / `placement.Stats`.

## Validation and remaining scope

Regression fixtures in `fenbase/lifecycle_test.go` cover archive/unarchive/delete
and history readability, fork lineage and parent-deletion isolation, secret
exclusion, idle/eviction protection of active turns and pending approvals,
retention pinning, backup/restore checksums, per-user push isolation and
canonical deduplication, computer surface lifecycle and action allowlisting, and
build placement admission/deferral/reserved lanes. Per the feature-thread policy,
formatting, whitespace and static import-cycle checks were performed without
compiling, running tests or polling CI.
