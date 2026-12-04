# FEN-939: behavior-preserving audit follow-up

Source: FEN-935, `docs/audit-overdesign.md`, originally `4ee5caa6`.
Implementation started from main `4015dc5f`, including FEN-937's delivery journal,
idempotency keys and pending-work changes. Those mechanisms are unchanged.

## Implemented

Counts below are added/deleted physical lines, including affected tests and
existing documentation, excluding this report and status annotations in the
original audit. A net reduction is deleted minus added.

| Item | Change | Added | Deleted | Net reduction |
| --- | --- | ---: | ---: | ---: |
| #13 | Explicit daemon shutdown; retire the current drain RPC | 18 | 51 | 33 |
| #40, installer/manifest | Remove unreachable exact-version installation and write-only cloud manifest | 13 | 267 | 254 |
| #39, constant only | Remove unused `FixRootAfter` and its obsolete description | 1 | 6 | 5 |
| #27, switches and unused sound RPC | Keep production rendering paths and the live native sound player | 38 | 374 | 336 |
| #32 | Full-archive updates; remove the empty component publishing/reassembly pipeline | 81 | 2,164 | 2,083 |
| #21, Zig only | One `.zig-version`, preserving version 0.16.0 | 16 | 8 | -8 |
| **Total** | | **167** | **2,870** | **2,703** |

### #13: daemon handover

- The LaunchAgent explicitly grants 60 seconds to exit. SIGTERM rejects new
  operations with `daemon_restarting`, drains the relay and ChatGPT bridge in
  parallel, then cancels the daemon. The relay retains its 45-second limit.
- Remove the current daemon's `daemon.drain` handler, its special server budget
  and the duplicate synchronization around RPC-triggered versus signal-triggered
  drain. The relay and ChatGPT drain implementations remain necessary.
- Keep one upgrade compatibility call: when the retiring LaunchAgent lacks the
  new explicit timeout, ask that **old** daemon to drain before bootout. Removing
  this call during the first upgrade could let launchd kill existing transfers
  after its old short timeout. New registrations use SIGTERM alone.
- **Retain restart markers and the existing client policy.** Code review exposed
  a behavior change in the audit's proposed unconditional connection retries: a
  genuinely absent daemon would now stall an ordinary call for up to 60 seconds
  instead of failing promptly. The existing `TestClientFailsFastWhenDaemonNotRestarting`
  captures that contract. Marker removal and the client rewrite were withdrawn,
  not shipped with a changed test expectation. This item is only partially done.
- Extend the LaunchAgent test to require the explicit timeout. Existing restart
  and drain tests remain; no tests were executed in this thread.

### #40: dead installer and cloud manifest

Delete `InstallAgents`, `AgentInstallScript`, `installAgentSet`, their aggregate
failure type, the unused unsupported-distribution error/branch and their obsolete
tests. The live `EnsureAgentScript` still preserves an installed agent, installs
the publisher's latest version only when missing, uses the installation lock and
verifies the staged binary before publishing its symlinks. Its unreachable pinned
version branches are removed; the concurrency test now exercises the live path.
Keep `exactVersion`, which is still used to validate model plugins.

Delete `SyncAgentManifest` and its preparation step. Nothing in the repository
reads the cloud `agents.json`; this removes one SSH command per full preparation.
Existing files can stay on disk without a migration or runtime cleanup.

### #27: production rendering and sound

Remove `old_idle`, `no_native`, `no_cull`, `no_cache` and `gpui_caret`, their
`/tmp` polling, release stubs, atomics and obsolete alternatives. Cached panes,
native animation/carets, culling and the existing two-second attention interval
remain the production paths. The culling benchmark measures the retained path.

Remove the uncalled `desktop.notice.sound` RPC and Go/afplay implementation.
The Desktop Rust sound player, its preferences and Focus behavior remain intact.
Keep the shared Sand Step WAV used by Desktop, iOS and packaging, and its asset
identity test. Modal blur, window-show timing and native overlays are unchanged.

### #32: empty component pipeline

Delete `cmd/release-components`, component manifests, tree digest/clone machinery,
component planning/staging and their component-only tests. Build/package/verify
and nightly publishing no longer produce or require component assets. Building
into an existing app directory removes its stale `components.json` before signing.

Updates retain the full ZIP, SHA-256 verification, signature/signer checks,
prepared installation, progress and download fallback. Existing installation tests
now use full-archive fixtures and still check the installed version and binary.
Older updater compatibility is preserved: the previous `FetchComponents` returns
nil when the manifest asset is absent, and its `PlanUpdate` chooses the full ZIP.

### #21 and #39: limited cleanup

Zig installation, cache keys and paths in the archive workflow, macOS check,
development installer and telemetry check read `.zig-version`. Explicit `ZIG`
overrides remain usable. No compiler/runtime upgrade is included.

`FixRootAfter` had no reader. Removing it does not alter the recurring-failure
normalizer or any FEN-937 behavior. Data migrations remain, as explained below.

## Skipped or retained after checking the proposed change

These entries are not marked implemented. The original audit's line estimates
and "zero risk" labels are hypotheses, not evidence that a live path can go away.

| Item | Reason for retaining the remaining path |
| --- | --- |
| #12 | `confirmReceipt` already consumes `started` and `turn`. In the pinned herdr-core, `Sent.started` is optional and derives from reported `working`; Cursor can report no status. `draft_wait` in `input.rs` is a timeout for human keystrokes, not a receipt for a TUI's pasted/queued draft. Dropping screen confirmation/Enter recovery without an upstream signal can lose a request or submit twice. Changing question delivery from dialog keys to an ordinary follow-up also changes how the user answers a live question. Leave the FEN-937 delivery journal untouched. |
| #39 migrations | `DropTags` replicates removals to peer boards; `migrateGoal` preserves and converts old project notes. This checkout cannot establish the report's prerequisite that all users' and offline peers' boards are clean. Deleting migration support could retain old tags or omit an old project's agenda. Only the unused constant is removed. |
| #40 terminal patch | R2 download is conditional on a release-shaped version. Development/unpublished binaries still use the SSH patch/upload path. Removing it changes real preparation transfer size and time; R2 is not a universal replacement. |
| #40 serve scaffold | `fennec serve` remains a documented CLI command in `cli.go` that serves a read-only development preview. Removing it changes an explicitly exposed command and its preview, even though its connection status is a scaffold. |
| #40 iOS secrets | The empty key disables new production secret ingestion, but Swift's password-field rendering is not gated on that key and persisted/fixture forms can still render it. Do not turn those fields into ordinary text fields or change historical-form rendering. The full form-vault retirement also appears under decision-gated #44. |
| #15 | The live batch controller has reserved admission, multiple slots, stagger and preemption. Replacing it with a serial loop changes which intermediate builds become installable and delivery latency; it is not unused metrics code alone. |
| #23 | The cleaners own different machine directories and retention rules, including build snapshots and QA artifacts. Collapsing them without a shared ownership/active-artifact contract changes which diagnostic and rollback files remain available. |
| #20 | iOS can connect independently of Mac preparation. Removing capability and old-reader fallbacks without establishing the minimum deployed iOS/cloud versions can make an existing client's sessions unreadable. The report explicitly conditions this on iOS keeping up. |
| #29 | Patrol error normalization and deterministic-turn classification overlap FEN-937's running/stalled decision path. Herdr stale-holder errors and remote SSH errors still arrive through text-bearing interfaces; replacing them with local Go error types alone loses recovery cases. |
| #11 | The transfer fallbacks are live, not dead: the audit records seven uses. Removing them changes whether an installation succeeds when block delta cannot be used. JSON install results and revision-selected tools should be migrated together with the retained installer protocol, not by dropping fallback delivery. |
| #14 | Delivery and batch services currently update their own checkout. Pinning it changes when pipeline fixes reach the machines; deleting per-tick refresh without a replacement explicit rollout can strand fixes. No running deployment policy was changed. |
| #21 remaining | Rust is currently selected by the runner/stable workflow and Node's floating major differs from the image pin. Choosing new pins changes the toolchain used to produce artifacts; only the existing identical Zig pin was consolidated. Go image/toolchain and Node/Rust versions remain unchanged. |
| #35 | The cloud timer, build workflow in another repository and R2 publication form the deployed release chain. Removing the timer/status workflow before migrating that chain can stop or duplicate the nightly download. No release schedule or publication behavior was changed. |
| #37 | Existing process shutdown, signature checks and readiness output are consumed by delivery scripts. A new readiness command must preserve the existing build-ID and runtime-readiness checks and migrate consumers; removing either check changes which installed app is reported ready. Marker writes remain for the retained #13 client contract. |
| #16 | The proposal explicitly resets some Desktop preferences and drops aliases kept for older clients. That changes saved appearance/settings and compatibility, so the settings consolidation is excluded from this behavior-preserving batch. |
| #18 | Removing the local preparation cache changes repeated preparation/authentication work; hashing all daemon code would invalidate it for unrelated UI changes, contrary to its current scoped contract. Existing script/content fingerprints and the orchestration schema stay intact. |
| #19 | `/v1/models` supplies models but is not a replacement for every per-agent configuration/credential mutation. Removing private-file writes before the corresponding structured mutation interface exists changes agent routing/sign-in behavior. |
| #26 | Subscription and per-thread queue replacement changes update ordering, cancellation and polling visibility. The iOS request paths also sit next to FEN-937's reply/delivery changes. No live refresh or send ordering was changed. |
| #27 remaining | Flat scrims visibly change modal appearance. First-frame presentation changes the current window reveal timing; collapsing native overlays can change motion/caret behavior. The live Rust sound preferences are preserved. |
| #28 | Moving displayed-event dedupe/latency to the receiver requires matching telemetry ingestion changes and changes reported latency values; emitting a new event alone would lose existing measurements. No client-only telemetry schema migration was made. |
| #31 | Onboarding and get-started wrappers currently perform ordered synchronous updates around panel handlers. An event-bus migration must preserve those login/preparation transitions and all native action producers together; simply deleting the wrappers removes visible onboarding updates. This is retained as a coordinated UI refactor, not counted as a dead-code deletion. |
| #33 | The SSH pools cover different transports and lane lifecycles. Removing either changes warm/cold command latency and reconnection behavior. Replacing them with ControlMaster is a transport change, not an equivalent unused implementation deletion. |
| #34 | Dropping the legacy wakeup backfill removes visible heatmap history. The no-op logic is also owned by FEN-938. |
| #41 | The capacity monitor publishes the actual traffic budget used by the broker. Removing it together with the broker changes live throttling/interactive contention and crosses into the FEN-911/#44 decision set. |
| #42 | The seal binds signature verification to the exact private tree until a later Apply. Replacing it with a single earlier codesign call changes rejection of a candidate modified between preparation and installation; immediate verify-and-rename would also change when installation occurs. Keep the integrity/transaction contract. |
| #43 | The personal machine defaults and lease rules select real build/delivery targets. Changing them without migrating the installed unit environments and existing leases can reroute or duplicate work. No machine selection or lease lifetime changed. |

User exclusions remain untouched: #1/#10/#22/#36 (FEN-936), #3/#4 (FEN-937),
#5 (FEN-938), #6 (awaiting FEN-926), and decision-gated #2/#7/#8/#9/#17/#24/
#25/#30/#38 plus #44, including iOS Mermaid.

## Review and delivery

Reviewed references to removed symbols, full-archive fallback in the old updater,
retained runtime callers and the resulting diff. Applied gofmt; checked shell
syntax and whitespace. No tests, compilation, CI polling, app installation or
machine deployment is used as a completion gate, per the request and repository
policy. Added/adapted tests are for the shared nightly suite. Native macOS behavior
is not claimed to have been exercised in this thread.
