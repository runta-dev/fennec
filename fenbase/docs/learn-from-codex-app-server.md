# What Fenbase should learn from Codex app-server (FEN-1143)

Research date: 2026-12-07 (UTC+8). Research only; this report changes no runtime,
protocol, credentials, or deployment. Recommendations are inputs to FEN-1140
and groups 2–5 of [the reuse audit](reuse-gap.md), not implemented features.

## Conclusion and evidence boundaries

The owner's observation is correct: Codex app-server is already a central host
for multiple threads. Its useful contribution is not merely a long-running
process. It separates durable thread identity, loaded runtimes, subscribers,
turns, items, pending client requests, and storage. Fenbase should adopt these
boundaries while retaining its own tenant authorization and remote execution.

The highest product return is a consistent session lifecycle and structured,
recoverable client contract. Pooling Codex threads is a substantial subsequent
memory opportunity, but sharing a process before isolating credentials and tool
routing would make the service less safe. Fenbase already has durable event
sequence numbers and cursor replay; replacing that with Codex notifications
would discard a useful existing property.

This is a source audit, not a new benchmark or a claim about every installed
Codex version:

- **Codex source:** `openai/codex` commit
  `66f3af35d5e18e41631233ac3ba71e31c6907561`, committed
  2026-12-07 15:24:01 (UTC+8), fetched during this investigation. `C:` below means
  a path under that repository's `codex-rs/`. In this revision, storage and
  transport have dedicated crates outside `app-server`; studying only that
  directory would miss important behavior. Inspect the named symbols at this
  commit, rather than assuming paths or semantics from older documentation.
- **Fennec comparison:** committed snapshot
  `a79e86048de93b7a749c5221cc9934ff634db73a`. `F:` means a repository-relative
  path at that commit. The snapshot includes FEN-1137. FEN-1140 and FEN-1142
  were editing the shared checkout concurrently; their unfinished changes are
  deliberately excluded from capability claims. The baseline was read from a
  separate `git archive` extraction. Missing capabilities here must be checked
  against FEN-1140's final implementation before creating follow-up work.
- **Design versus implementation:** `F:fenbase/DESIGN.md` describes shared hosts
  and broader ambitions; `F:fenbase/harness.go:startHost` still starts a native
  process for each Fenbase session. Native host probes do not prove that the
  production Fenbase host manager already pools those sessions.
- **Memory evidence:** FEN-949,
  `F:scripts/bench/agent-idle/results/2026-12-04/{README.md,tables.md,raw.json}`,
  measured Codex 0.172.0 at about 4.6 MiB RSS / 4.5 MiB PSS median incremental
  cost per extra short session in a shared host. This is a historical idle
  measurement, not a limit on long histories, active turns, or the audited
  source revision. Fenbase's own probes are in `F:fenbase/benchmarks/README.md`.

## Recommendations ordered by expected benefit

Ordering considers correctness, product reach, and avoiding later rework, not
just memory savings. Implementation prerequisites can precede a higher-ranked
feature. Each numbered entry gives the upstream mechanism, the current local
counterpart, and the decision.

| Rank | Decision | Outcome | Delivery group |
| --- | --- | --- | --- |
| 1 | Adopt boundaries; adapt API | Durable sessions independent of connections and host residency | 1 interfaces, 2 behavior |
| 2 | Adopt model; reuse Fennec parsers | One structured history for all clients and agents | 2 |
| 3 | Adapt, preserving Fenbase replay | Reconnect without gaps or duplicate side effects | 2 |
| 4 | Adopt with tenant ownership | Recoverable approvals with one authoritative resolution | 2 protocol, 3 forms |
| 5 | Adapt strictly by security scope | Shared native hosts without sharing another user's authority | 1 interfaces, 2 Codex pool |
| 6 | Adopt scheduling distinctions | Cancel one turn without killing sibling sessions | 2, 4–5 capacity |
| 7 | Adopt configuration contracts | Explicit provider/account provenance and safe resume | 1 |
| 8 | Adopt schema discipline | Versioned, capability-aware clients and adapters | 1 interfaces, 2 rollout |
| 9 | Adopt storage abstraction | Fast paginated history and deterministic recovery | 2, 5 retention |
| 10 | Adapt fork/archive semantics | Branch history and reclaim resources without data loss | 2 contracts, 5 lifecycle |
| 11 | Do not copy the trust or execution boundary | Multi-user, multi-workspace, multi-agent control plane | All groups |

### 1. Separate durable session, loaded runtime, and client subscription

**Codex.** `C:app-server/src/request_processors/thread_processor.rs`
(`thread_start`, `thread_resume`, `thread_fork`, `thread_read`, archive handlers)
uses `C:core/src/thread_manager.rs` for live runtimes and
`C:thread-store/src/{store,lib}.rs` for durable thread operations.
`C:app-server-protocol/src/protocol/v2/thread.rs:ThreadResumeParams` distinguishes
rejoining a loaded thread from cold loading stored history. A running thread is
rejoined rather than recreated; an optional rollout path must agree with it.
`C:app-server/src/thread_state.rs:ThreadStateManager` tracks connections by
thread. `thread/unsubscribe` is distinct from archive and turn interruption.
`C:app-server/src/request_processors/thread_lifecycle.rs` can unload a thread
that is idle and has no subscribers: lack of subscribers is not itself a rule
to kill an active turn.

**Fenbase.** `F:fenbase/server.go:dispatch` already distinguishes create, start,
attach, detach, input and stop. `F:fenbase/store.go:Session` persists the native
ID, and startup marks previously starting/running sessions stopped.
`F:fenbase/harness.go` combines native runtime ownership with one session;
`Stop` kills its process group. There is no public turn identity or separate
unload/fork/archive contract. FEN-1137's
`F:internal/runtime/app_server_sessions.go` lists native threads and attaches
with `codex --remote unix://... resume <id>`; it is a useful existing adapter,
not a completed Fenbase bridge. Its `stopCodexAppServerSession` currently calls
`thread/archive`, which is specifically not a universal definition of stop.

**Decision: adopt the separation, adapt the API.** Define persisted session
metadata, a runtime handle, and a subscription handle separately in shared Go
services. Retain Fenbase's stable session ID and map it to native thread IDs.
Specify start/resume, interrupt-turn, detach, unload, archive and delete as
different operations. Return session state plus current turn and pending
requests when attaching. Preserve the FEN-1137 native TUI path as a consumer;
do not route every existing client through a new terminal emulator.

### 2. Treat turns and items as the client contract, not native stdout lines

**Codex.** `C:app-server-protocol/src/protocol/common.rs` declares
`turn/started`, `turn/completed`, `item/started`, `item/completed`, and typed
delta notifications. `protocol/v2/{turn,item}.rs` defines turn status, typed
items, and identifiers on notifications such as `item/agentMessage/delta`.
`C:app-server/src/bespoke_event_handling.rs` maps core events into the public
model; `C:app-server-protocol/src/protocol/{thread_history,item_builders}.rs`
builds history. The live stream and history reconstruction have deliberate
projections instead of requiring every client to understand internal events.

**Fenbase.** `F:fenbase/harness.go:read` persists redacted native output lines as
`harness.output`/`harness.stderr`; `F:fenbase/store.go:Event` adds sequence, time,
kind and data. `F:fenbase/execution.go` adds tool request/result records. This is
a useful audit envelope but not a normalized conversation. Existing
`F:internal/transcript/{transcript,event,codex,claude,agy,kimi,pi,cursor}.go`
already parses multiple native histories; reuse it instead of another parser
family.

**Decision: adopt the model, extend existing parsers.** Keep the raw redacted
record for diagnosis, and project stable session/turn/item IDs, text deltas,
tool state, usage, errors and terminal status into a versioned event vocabulary.
Store the relationship between raw native IDs and canonical IDs. A completed
item snapshot must replace its partial rendering; replayed deltas must not
append text twice. Adapters should explicitly report unsupported item kinds,
not pretend ACP, Claude stream-json and Codex have identical semantics.
This lets CLI, Desktop, mobile and board consumers share one interpretation.

### 3. Make attach atomic; distinguish history recovery from event delivery

**Codex.** `C:app-server/src/thread_state.rs:ThreadListenerCommand` sends a
running-thread resume through the listener, coordinating its response with
subscription. In `request_processors/thread_lifecycle.rs`,
`handle_pending_thread_resume_request` assembles live history, replaces any
previous resume replay, returns the response, and replays outstanding server
requests. `C:app-server/src/outgoing_message.rs` orders these replays using
connection write receipts. `request_processors/thread_replay_tests.rs` covers
stalled replay, replacement, lost write receipts and unsubscribe.

This is **not** a general durable notification replay protocol. At this pinned
revision `ThreadResumeParams` has history/pagination options, not a public
last-acknowledged sequence for replaying every notification. Resume history,
history pagination cursors and pending approval replay have different meanings.
A local socket write receipt is also not a durable client acknowledgement.

`C:app-server-transport/src/transport/mod.rs` bounds its transport channel
(128) and rejects overloaded incoming requests with code `-32001` when it can
send a reply. The WebSocket outbound queue in `transport/websocket.rs` has a
separate, much larger bound (32,768 messages). `C:app-server/src/transport.rs`
disconnects slow connections configured for disconnect-on-full, while optional
search partials may be dropped and other routes may await capacity. These are
different policies, not one universal queue or proof of a total memory limit.

**Fenbase.** `F:fenbase/store.go:{AppendEvent,Events}` already provides durable
per-session sequences. `F:fenbase/server.go:streamEvents` polls every 100 ms,
reads up to 32 events per attached session and advances its send cursor;
`session.attach` accepts `after`. `trajectory.export` pages 128 events.
`peer.send` has a write mutex and ten-second deadline.
`F:fenbase/client.go:read` closes on event-channel overflow instead of silently
discarding required events. However, the client does not automatically
reconnect/resubscribe or persist a consumed cursor. Attach registration and
the background sender are not a specified snapshot/high-watermark handoff.
`session.input` records input before writing it to the host, without a durable
idempotency key proving whether a disconnected request reached the agent.

**Decision: adapt, keeping the stronger existing log.** Introduce an attach
barrier: capture a snapshot and high-watermark, send the response, replay events
after the client's durable cursor, then continue live delivery in order.
Clients deduplicate by session/sequence and advance their durable cursor only
after applying an event. Define retention expiry and snapshot fallback. Keep
RPC request IDs separate from durable operation IDs; on reconnect inspect an
uncertain input/tool operation before retrying it. Do not promise exactly-once
remote execution merely because a WebSocket reply was received.

Bound queues by bytes as well as message count, reserve capacity for replies
and terminal events, and disconnect a slow subscriber without blocking other
sessions. Replay required events; coalesce only explicitly replaceable progress.
Reuse policy from `F:internal/launcher/reconnect.go`,
`F:internal/terminalstream/{mailbox,window,write_scheduler}.go` and
`F:internal/board/{watch,replica}.go`, with a Fenbase-specific adapter.

### 4. Model approvals as owned, recoverable server requests

**Codex.** `C:app-server-protocol/src/protocol/common.rs` declares command,
file-change and permission approval requests. The command/file payloads and
decisions are in `protocol/v2/item.rs`.
`C:app-server/src/outgoing_message.rs` stores pending callbacks, replays
thread requests, and removes a callback when a response resolves it; later
responses cannot resolve it again. Human-command approvals require capable
recipients. Identity-verification requests have additional connection/identity
ownership checks and are not interchangeable with replayable approvals.
`C:app-server/src/request_processors/thread_lifecycle.rs:resolve_pending_server_request`
notifies subscribers when a pending request is resolved.

**Fenbase.** `F:fenbase/harness.go:clientRequest` handles native requests itself;
ACP permission requests default to cancellation except recognized Fenbase MCP
tool allow-once choices. There is no general public pending-approval/respond
API. `F:fenbase/server.go:controllers` arbitrates session input, which is not
approval ownership. `F:internal/board/{forms,question}.go` and
`F:internal/formvault/` already supply product form infrastructure.

**Decision: adopt, with stronger authorization and persistence.** Persist a
pending request ID, session/turn/item, request kind, permitted responder scope,
creation/deadline, and resolution state. Route forms through the existing board
services in group 3. Resolve with compare-and-set, recheck grants and account
epoch, and notify all subscribers of the winner. Reconnection must restore
pending requests; turn cancellation must expire them. Distinguish a recoverable
stored request from a native callback lost in a crashed host: do not answer an
old process generation's callback in a new process. Keep secrets out of the
trajectory and never treat workspace membership alone as authority to approve
every operation. Codex's pending callback map is not proof of crash-durable
approval decisions; Fenbase needs to supply that durability explicitly.

### 5. Pool runtimes only inside a compatible security and configuration scope

**Codex.** `C:core/src/thread_manager.rs` holds multiple threads and shares
services such as auth, models and MCP management. The per-thread listener and
subscription state live in `C:app-server/src/thread_state.rs`.
This is the topology behind the memory opportunity, rather than one CLI
frontend plus one backend process per visible session.

**Fenbase.** `F:fenbase/harness.go:startHost` indexes `server.hosts` by session,
creates a session-specific home and MCP token, and starts a confined command.
`F:fenbase/confine.go` and `sandbox_linux.go` enforce filesystem/process
boundaries; `F:fenbase/mcp.go` and `server.go:tokenSession` bind remote tools to
the session. The design's sharing probes therefore cannot be implemented by
simply pointing all sessions at one user's existing app-server socket.

**Decision: adapt in stages.** Keep session management outside the native host
and introduce a host interface capable of multiplexing. Initially pool only
within the same user, workspace, harness executable/version, credential
identity/revision, and compatible sandbox/configuration fingerprint. Bind every
native thread and tool request back to the authorized Fenbase session; never
reuse one session's MCP token for siblings. Configuration changes either create
a new pool generation or use an adapter-proven safe update path. Unsupported
agents retain a per-session process. Start with Codex, whose multi-thread
contract and FEN-1137 attach path are already understood.

The isolation cost is intentional. Expand a pool's scope only after a separate
security design and measured benefit. A crash/OOM of a shared host affects all
threads inside that host; async tasks provide concurrency, not process crash
isolation. Track affected session IDs, fence the old generation, and resume
from durable state without resubmitting unknown tool work.

### 6. Serialize mutations per session and cancel turns independently

**Codex.** `C:app-server/src/request_serialization.rs` keys queues by thread,
thread path, process or global operation, with exclusive/shared-read access.
`C:app-server-protocol/src/protocol/v2/turn.rs` separates `turn/start`,
`turn/steer` with an expected turn ID, and `turn/interrupt` with thread/turn IDs.
`request_processors/turn_processor.rs` and `turn_interrupt_tests.rs` coordinate
interrupt acknowledgement with the intended turn's terminal event.
`C:app-server/src/turn_admission.rs` closes admission during shutdown and pauses
runtime changes. Its active counter is a drain mechanism, **not** a per-tenant
CPU, memory or maximum-active-turn quota. Some internal listener/serialization
queues are unbounded; bounded transport alone does not bound the process.

**Fenbase.** `F:fenbase/server.go` has one controller per session and workspace
locks; `F:fenbase/harness.go:Input` forwards a native prompt and `Stop` sends
SIGKILL to the whole process group. `F:fenbase/execution.go` allows one attached
worker per workspace, rejects a busy worker, times out execution and reports
unknown outcomes on disconnect. Existing file/output limits are not host
memory quotas; see `F:fenbase/README.md` for current limits.

**Decision: adopt keyed ordering and independent cancellation.** Allow unrelated
sessions to proceed concurrently; serialize conflicting session mutations and
keep file-commit locks scoped to the workspace. Specify behavior for a second
input during an active turn: queue, reject, or explicitly steer, rather than
leaving it to a native protocol accident. Map interrupt to each adapter's turn
cancel operation, retaining host kill as escalation. Propagate cancellation to
worker jobs with a job/generation token and settle late results explicitly.

Add bounded admission per user/workspace/host for active turns, queued inputs,
resident threads and output bytes. Integrate remote placement and process limits
with `F:internal/placement/`, `internal/builddispatch/` and Fenbase leases;
do not mistake Codex's drain primitive for a scheduler. A shared host crash
must not terminate the Fenbase control plane or unrelated host pools.

### 7. Expose effective configuration and account state, not credential files

**Codex.** `C:app-server/src/request_processors/account_processor.rs` implements
account login/cancel/logout and account state using an auth manager.
`C:app-server/src/config_manager_service.rs` reads configuration layers and
checks `expected_version` on writes, reporting conflicting or read-only layers.
`config_manager_service_model_providers.rs` produces safe provider summaries
and shares editability rules with writes. Resume reconciles persisted settings
and explicit overrides; `request_processors/persisted_resume_settings_tests.rs`
documents precedence cases. `C:app-server-transport/src/connection_auth.rs`
captures an authentication-owner generation to invalidate stale remote work.

**Fenbase.** `F:fenbase/server.go:Config`, `harness.go:HarnessConfig` and
`profile.go` supply launch profiles, generated configuration and environment.
SCRAM identity and epoch checking already live in `F:fenbase/{auth,server}.go`.
The baseline lacks the shared provider/account lifecycle identified in
reuse-gap sections B/C. Fennec already has native credential management,
Magpie configuration and login in `F:internal/setup/` and `internal/account/`;
FEN-1140 is extracting that functionality now.

**Decision: adopt contracts, reuse Fennec implementations.** In group 1, persist
an opaque account/provider reference and effective configuration revision with
resume provenance. Supply version-checked configuration edits and redacted
effective values with their source/locked status. Account changes invalidate
cached auth and incompatible pooled hosts; refresh or logout must not change
another tenant's active session. Reuse native login/Magpie setup behind scoped
interfaces, rather than embedding Codex's account handler or copying its
single-home layout. Distinguish Fenbase login, model-provider login and worker
authorization: none substitutes for the others.

### 8. Generate and negotiate protocol contracts; do not rename the wire format

**Codex.** `C:app-server-protocol/src/rpc.rs` defines a JSON-RPC-shaped
request/response/notification/error envelope, explicitly omitting the required
JSON-RPC 2.0 `jsonrpc` field. It should not be described as a fully conforming
generic JSON-RPC 2.0 endpoint. `protocol/common.rs` maps typed methods and
events; `protocol/v1.rs` defines `initialize` with client information,
experimental capabilities and notification opt-outs. Its response reports
server/platform information, not a universal negotiated integer protocol
version. Most newer typed operations use `protocol/v2/`; that module name is
not a network version handshake.

`C:app-server-protocol/src/{export,precomputed_exports}.rs` and
`C:cli/src/main.rs` support TypeScript/JSON Schema export commands.
Experimental annotations and initialization filtering are part of the contract.
`C:app-server/README.md` even documents that old servers ignore newer thread-list
ID filters: missing results alone cannot establish support or deletion.

**Fenbase.** `F:fenbase/server.go:Message` has `v`, `id`, `type`, workspace,
session, data and a string error. It enforces version 1 and dispatches strings
into a shared request struct. `F:fenbase/harness.go:initialize` opts the Codex
adapter into experimental APIs. Fennec's existing control contract is in
`F:internal/control/protocol.go`; replacing all client protocols would duplicate
the compatibility work identified in reuse-gap section D.

**Decision: adopt schema and capability discipline.** Preserve existing client
adapters and define typed Fenbase methods, events and machine-readable errors
from a single contract. Generate/review schemas and fixture messages; advertise
supported features, event schema version and adapter version during handshake.
Negotiate approval, pagination, fork and interrupt capabilities explicitly.
Pin supported native versions and schema fixtures; enable experimental Codex
features only when required and verified. Treat an unknown field or method as
a compatibility case, not evidence that the operation succeeded. Avoid a wire
format migration merely to look like Codex.

### 9. Separate persistence from transport and materialize paginated history

**Codex.** `C:thread-store/src/lib.rs` makes the thread ID the durable handle;
storage resolves it to files or another backend. The local implementation uses
`C:rollout/src/recorder.rs` and `policy.rs`,
`C:thread-store/src/local/live_writer.rs`, and
`local/thread_history_materialization.rs` for rollout persistence and SQLite
history projections. It does not just save every outgoing JSON-RPC frame.
The pinned version supports paginated turns/items and rollout lineage; the
resume API can exclude full turns and bootstrap a recent page. Do not assume
all revisions use exactly one self-contained JSONL file per conversation.
`C:app-server/src/daemon_thread_recovery.rs` consumes a saved set of persistent
root thread IDs and restores them through cold resume in the background.
This is runtime recovery, not replay of arbitrary shell side effects.

**Fenbase.** `F:fenbase/store.go` stores state and trajectories in framed logs
with version, sequence and CRC. Writes sync to disk; recovery truncates an
incomplete trailing record and rejects corrupt complete records. Startup
changes running/starting sessions to stopped. `Events` scans the trajectory
under the store mutex when it needs history; it is not indexed seeking by
cursor. `AppendEvent` also holds that mutex during durable append. Growing
histories and many subscribers can therefore contend even if host memory is low.

**Decision: adopt the interface and projection, keep proven durability.** Put
session metadata and event/history access behind tenant-scoped store APIs.
Index sequence offsets and materialize turn/item pages; use a bounded recent
tail plus persisted history. Remove whole-history reads and cross-session I/O
from the global store lock through carefully ordered per-session writers.
Keep checksums, corruption handling and durable acknowledgement guarantees;
batching is a separate measured change, not permission to silently lose fsync.
Record native resume files/configuration as private adapter state, separate from
the canonical client history. Define crash recovery of interrupted turns and
unknown jobs before enabling automatic runtime restoration.

### 10. Fork and archive are durable lifecycle operations, not file tricks

**Codex.** `C:app-server/src/request_processors/thread_processor.rs` handles
fork/archive/unarchive and prepares runtimes before removal.
`C:core/src/thread_manager.rs` models fork history boundaries;
`C:thread-store/src/local/paginated_fork.rs` prepares a lineage-bound fork with
a protected source reservation. `local/archive_thread.rs` coordinates writer
locks, rollout moves and stored metadata; `local/unarchive_thread.rs` reverses
the lifecycle. The app server also handles spawned descendants. Fork is a new
thread identity derived from a history boundary, not simply a second client
attaching to the original thread. Archive is reversible and differs from delete.

**Fenbase.** The public switch in `F:fenbase/server.go:dispatch` has no
fork/archive/unarchive. `F:fenbase/store.go:Session` has runtime state but no
explicit archive timestamp or parent/boundary. Existing external archival
work belongs to `F:internal/cloudarchive/`; FEN-1137's native archive call does
not supply Fenbase-level retention or multi-agent fork behavior.

**Decision: adapt.** Persist parent session and canonical turn/item boundary,
delegate native fork only to supported adapters, and make unsupported fork an
explicit capability result. Never copy a native home with account secrets into
another workspace as a fork. Define whether workspace files are shared or
separately snapshotted; conversation fork alone must not imply a filesystem
snapshot. Archive should stop/unload as policy requires, preserve readable
history and resume state, and release eligible compute leases. Add retention,
backup and deletion rules in group 5. Do not copy Codex's descendant archival
policy onto Fennec board threads without defining the product relationship.

### 11. Keep Fenbase's trust, execution and agent boundaries

**Codex.** The audited revision is more capable than a bare localhost process:
`C:app-server-transport/src/transport/{websocket,remote_control/mod}.rs`
contains WebSocket authorization and remote-control infrastructure;
`connection_auth.rs` invalidates connections on auth-owner changes. Config
and thread APIs also understand workspace-related state. Nevertheless,
`C:app-server/README.md` explicitly describes `currentAccountOnly` as local
history discovery filtering: direct thread-ID access remains available, and
API-key logins can see all local history. That filter is not tenant ACL.
`C:app-server/src/command_exec.rs` and core tool execution also have local-host
capabilities, even though other Codex deployment paths can support remoting.

**Fenbase.** `F:fenbase/{auth,server,store}.go` establishes SCRAM/HBA, auth epoch,
workspace owner/GRANT and immutable workspace IDs. `F:fenbase/{confine,
sandbox_linux,network_linux}.go` restricts central harnesses.
`F:fenbase/{execution,cloud_execution,leases,mcp}.go` separates tool execution
on workers/Runta from session hosting and applies file results. Ten harness
profiles have different protocols and supported lifecycle features. This is
the product's essential difference, not incidental glue.

**Decision: do not copy single-principal assumptions or local execution.**
Authorize every session read/mutation, subscription, approval and tool result
against the current user/workspace grant; filter before pagination and replay.
Never use a supplied cwd, native thread ID or rollout path as authorization.
Keep worker enrollment, leases, routing, file conflicts and unknown-outcome
handling in Fenbase/Fennec services. Reuse `internal/localssh/`,
`internal/runta/` and `internal/placement/` rather than importing Codex's
remote-control implementation as another machine-management stack.
Keep Go service interfaces and per-agent adapters; do not make Rust Codex core
or Codex-specific account/form/project concepts mandatory for every agent.
Fenbase still has workspaces, not a new user-visible project layer.

## Concrete inputs to the five refactoring groups

These are proposed contract/implementation changes, not instructions to edit
FEN-1140's in-flight files. Fit them to its final shared packages; do not create
a second catalog, account service, transcript library or connection manager.

| Group | Concrete additions | Existing integration points | Verification when implemented |
| --- | --- | --- | --- |
| **1 / FEN-1140** | Scoped session/store/runtime interfaces; opaque credential references and revisions; immutable effective-config/resume provenance; host compatibility key; adapter capability descriptor. Leave full pooling and new client events to group 2. | `fenbase/{harness,profile,server,store}.go`; shared extraction from `internal/agent`, `internal/agentcmd`, `internal/setup`, `internal/account` | Two users with identical native thread IDs cannot collide; grant revocation blocks queued work; account/config change cannot alter another session; old single-user Fennec behavior remains. |
| **2 / Sessions and trajectory** | Separate attach/resume/interrupt/unload; normalized turn/item projection; atomic snapshot + cursor subscription; durable operation IDs and uncertainty lookup; bounded subscriber queues; pending-request protocol; capability/schema fixtures; indexed history; first scoped Codex host pool. | `fenbase/{server,client,harness,store}.go`; `internal/runtime/{app_server,app_server_sessions}.go`; `internal/transcript/`; `internal/launcher/reconnect.go`; existing control adapters | Two clients see one turn without duplicates; reconnect midway through a delta and an approval; disconnect after accepted input before reply; slow client cannot stall another; interrupt one pooled thread while another runs; old supported native versions fail unsupported features explicitly. |
| **3 / Board, forms and Fennec orchestration** | Bind board run IDs to canonical session/turn IDs; render pending approvals using existing forms; persist one winning decision; expire requests on cancel/revocation; consume canonical lifecycle events for owner wakeups. | `internal/board/{runs,forms,question,threads}.go`; `internal/threadrunner/`; `internal/agents/owner/`; `internal/formvault/` | Two devices answering the same request execute only one resolution; restart exposes unresolved work without answering a stale native callback; duplicate terminal events do not start duplicate owner runs. |
| **4 / Machines, leases and operations** | Propagate turn cancellation and generation fencing to worker jobs; reconcile unknown outcomes; expose pool/session/turn/job correlation; per-scope admission and resource accounting; persist resume artifacts through existing file/preview boundaries. | `fenbase/{execution,cloud_execution,leases,files}.go`; `internal/{placement,localssh,runta,telemetry,preview,syncengine}/` | Worker disconnect after execution cannot cause blind re-execution; late results from an old generation cannot mutate a replacement job; saturated user does not starve another; native local tools remain confined. |
| **5 / Archives, push and scheduling** | Explicit archive/unarchive/delete and supported fork; retention and backup; safe idle unload with cold resume; host memory limits and eviction policy; mobile push from canonical pending/terminal state; build placement uses existing admission. | `fenbase/{store,harness,leases}.go`; `internal/cloudarchive/`; `internal/builddispatch/`; `internal/board/push.go` | Archived history remains readable; restore preserves native provenance and permissions; parent retention cannot break a fork; eviction does not lose approvals or uncertain work; resumed device sees one notification/decision state. |

For group 2, implement canonical events and reconnect correctness before
expanding pooling. Use the existing native process-per-session mode as the
compatibility fallback. Measure resident/active memory, startup and resume
latency, queue bytes, replay lag, storage-lock wait and crash blast radius with
pinned harness versions. FEN-949's idle marginal cost is a useful motivation,
not an acceptance threshold for a production multi-tenant service.

## Research checks and remaining uncertainty

The named upstream implementation, protocol types and selected tests were read;
tests were not run. Local baseline functions and the FEN-1130/FEN-1137/FEN-1138/
FEN-1140/FEN-949 records were compared. No accounts, live sessions, workers or
deployments were changed. Only this report is intended for the Git commit.

Actual installed native binaries may lag the audited upstream commit. Their
generated schemas and targeted adapter fixtures must establish compatibility
when implementing these proposals. Multi-agent pooling security, active-load
capacity, crash recovery of external side effects and cross-machine latency
remain engineering work; this investigation does not claim to have measured
or solved them.
