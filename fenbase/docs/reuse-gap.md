# Fenbase reuse gaps (FEN-1138)

Research date: 2026-12-07 (UTC+8). The original report was documentation only.
The owner subsequently authorized the five groups. Implementation updates for
groups 1–5 appear below; the inventory retains its original comparison baseline.

## Scope and conclusion

Baseline: Fenbase v1, commit `72da9438`. Fennec comparison snapshot:
`45949ee15991b1f67e098a79e6cd029b57d0e13a` (includes FEN-1137's cloud Codex
app-server listing/attach). Paths below are repository-relative and refer to
that snapshot. Read alongside `fenbase/DESIGN.md`, `fenbase/README.md` and
`fenbase/benchmarks/README.md`; the architecture drawing describes the target,
not completed product coverage.

**Fenbase has a working session/execution kernel, but has not yet reused most
of Fennec's product services.** The production Fenbase files directly import
one existing Fennec package: `fennec/internal/runta` in `fenbase/leases.go`.
The CLI and benchmark commands import `fennec/fenbase`. This count excludes
third-party dependencies and is a source-import observation, not a claim that
every line is original. Both systems also use the root module's patched
`golang.org/x/crypto` through `go.mod`.

There is no separate Fenbase Go module: both live in module `fennec`.
Most reusable services are already Go. The main obstacles are single-user
home-directory assumptions, the existing project/board model, and the
terminal/Herdr execution contract, rather than a Go-versus-Swift rewrite.
Rust Desktop and Swift clients are consumers of these services.

The ten installed harnesses passing mock turns and remote-tool tests proves
the v1 adapter boundary. It does not prove provider login, production account
isolation, native TUI attach for every agent, full conversation resume, or
compatibility with the existing Fennec clients. No new live tests, builds,
paid leases or account operations were performed for this audit.

## Priority summary

Estimates are engineering person-days for one developer familiar with the
repository, including focused integration verification, not measured delivery
times. They exclude UI redesign, historical-data migration at scale and
external-service approvals. Rows overlap and must not be summed as a quote.
Priority is a proposed implementation order for review, not an instruction to
start migration. Detailed source locations and reuse boundaries follow.

| ID | Priority | Missing reuse / expected outcome | Approach | Estimate | Depends on |
| --- | --- | --- | --- | --- | --- |
| A | P0 | Tenant-aware service context and workspace-to-board mapping | Extract context/storage boundary; keep Fenbase grants | 3–5 | — |
| B | P0 | Agent catalog, setup and resume provenance | Extract shared metadata/config/resume core | 4–7 | A |
| C | P0 | Provider accounts, native login and Magpie configuration | Extract account/config service; inject per-user credentials | 5–9 | A, B |
| D | P0 | Sessions list/attach and client API compatibility | Reuse queries; write authorized protocol adapter | 5–10 | A, B; C for real providers |
| E | P0 | Structured transcripts and durable message synchronization | Import parsers; adapt event/storage boundaries | 4–7 | A, B |
| F | P0 | Reliable events, reconnect and uncertain mutations | Extract recovery policy; new Fenbase replay/ack adapter | 4–7 | D, E |
| G | P0 | Threads, channel, forms and owner-agent orchestration | Reuse board/owner; adapt threadrunner executor | 7–12 | A, C, D, E, F |
| H | P1 | Mac/worker enrollment, reverse SSH and placement | Extract transport/enrollment services | 5–9 | A, C, F |
| I | P1 | Runta readiness, lease transport and cloud lifecycle | Continue direct Runta reuse; extract lifecycle helpers | 3–6 | A, H boundary |
| J | P1 | Preview attachments and resumable file transfer | Reuse preview/download packages; adapt addressing | 3–5 | A, D, E |
| K | P1 | Monitors, scheduling and ingestion | Reuse board watcher/ingestion/owner services | 3–6 | G, H |
| L | P1 | Knowledge notes and Roadmap | Reuse knowledge/agenda core | 2–4 | A, G |
| M | P1 | Metrics, diagnostics, audit and usage accounting | Import telemetry; extract session/lease context | 2–4 | A; instrument each increment |
| N | P2 | Mobile push delivery | Reuse board push and existing delivery boundary | 2–3 | G, F, account/device mapping |
| O | P2 | Browser/computer surfaces, archives and build dispatch | Reuse existing services through endpoint adapters | 5–10 | H, I, J |

P0 means required for the proposed basic Fennec-like service, not that v1's
isolated server is unusable. Diagnostics should accompany P0 work even though
the full M service is listed under P1. Browser/desktop control and build
dispatch are valuable parity features, but are not dependencies of text-only
sessions.

## Capability inventory and concrete reuse boundaries

Status labels: **direct** = existing package is called; **parallel** = the
same responsibility has another implementation (not necessarily copied code);
**absent** = no corresponding Fenbase product service/API. Mixed labels are
intentional: an existing primitive is not the whole feature.

### A. Users, workspace ownership and service context

- **Fennec:** `internal/board/store.go` (`Store`, project/request objects),
  `internal/board/workspace.go`, `internal/board/replica.go`,
  `internal/account/principal.go`, `internal/cli/board_scope.go`.
- **Fenbase: parallel/new semantics.** `fenbase/store.go` owns users,
  globally named workspaces, sessions and leases; `fenbase/server.go`
  authorizes each dispatch with current grants. Fennec's project and
  home-directory namespace is not an equivalent multi-user ACL system.
- **Reuse:** extract a principal/workspace/storage-root context. Initially
  map one Fenbase workspace to one isolated board namespace/internal project
  identity; do not reintroduce a user-visible project layer. Verify every
  board path, cache, watcher and attachment lookup uses that context. Keep
  Fenbase's owner/GRANT model and immutable workspace paths. A namespace
  string alone must not be treated as authorization.

### B. Agent launch, adapters and resume

- **Fennec:** `internal/agent/{catalog,executable,versions}.go`,
  `internal/agentcmd/commands.go`, `internal/launcher/`,
  `internal/runtime/{launch,local_launch,local_resume,app_server,app_server_sessions}.go`,
  `internal/runtime/session_import*.go`, `internal/setup/`.
- **Fenbase: parallel plus new adapters.** `HarnessCatalog`, `HarnessConfig`,
  `startHost`, `initialize`, `Input` in `fenbase/harness.go`, and tool/config
  generation in `fenbase/profile.go`, maintain separate agent metadata,
  startup profiles and native session handling. The catalog repeats agent
  identity knowledge; config/home/resume responsibilities overlap existing
  setup/runtime code. They are not identical implementations.
- **Coverage:** Codex Desktop/CLI use app-server JSON-RPC; agy/Kimi/Grok/Cursor
  use ACP-shaped protocols; Claude uses stream-json control; Pi uses RPC;
  ZCode uses its native session protocol. `fenbase/opencode.go` bridges an
  isolated OpenCode HTTP sidecar to the host protocol. Codex uses
  `thread/resume`, ACP uses `session/load`, ZCode uses `session/resume`, and
  Pi retains its session file. Claude restart currently begins a new native
  conversation. Replaying Fenbase output is not native conversation resume.
- **Reuse:** extract shared agent identity/capability metadata and pure config
  builders, then reuse native-session provenance/import helpers. Keep
  protocol-specific adapters and confinement. Existing terminal launchers
  cannot simply replace `startHost`: their local execution and home access
  violate the server's remote-tools-only boundary. Pi SDK multi-session
  hosting and shared-host pooling are not already integrated reusable Fennec
  services; the SDK candidate/benchmarks are not production implementations.
  Fix Claude resume through its verified native contract, not by replaying
  user text as a new conversation.

### C. Provider accounts, Magpie and authentication

- **Fennec:** `internal/setup/native_credential_{local,sync,merge}.go`,
  `internal/setup/magpie_{config_read,config_write,credential_sync,process}.go`,
  agent-specific Magpie configuration files in `internal/setup/`,
  `internal/cli/{credential_sync,magpie_credential_sync,fen_agent_login}.go`,
  `internal/cli/control_native_{login,account,models}.go`, `internal/magpieweb/`,
  `internal/account/{account,credentials,native_login,apple_login,pairing}.go`.
- **Fenbase: parallel auth; provider lifecycle absent.** `fenbase/auth.go`
  implements SCRAM, HBA and connection-string parsing; `server.go` checks
  grants. `harness.go` injects configured files/environment, and
  `leases.go:cloudClient` reads a configured service token. These are not
  native provider sign-in, credential refresh/merge, model/account discovery,
  logout/revocation or Magpie provisioning. There is no import of setup or
  account services. Supplying a Magpie endpoint manually is not integration.
- **Reuse:** extract config and credential-merge logic with explicit roots
  and principal ownership. Wrap native login lifecycle and Magpie model
  routing in a server service; leave browser consent and OS keychain access
  at the client/credential-source boundary. Do not point all tenants at the
  daemon's home or shared environment. Keep SCRAM/HBA for the connection URI;
  separately map a Runta/Fennec identity to a Fenbase user if existing app
  login is desired. The device/Apple login backend is an external Runta
  dependency: this repository contains clients, not the entire auth server.
  Replacing SCRAM with a client login manager is not reuse.

### D. Sessions list, attach and existing client contracts

- **Fennec:** `internal/cli/{fen_sessions,session_command,control_sessions}.go`,
  `internal/controlplane/sessions.go`, `internal/launcher/attach.go`,
  `internal/runtime/{list,app_server_sessions,local_attach,attach_terminal}.go`.
  FEN-1137 already adds cloud Codex app-server listing/attach in this snapshot.
- **Fenbase: parallel basics; client compatibility absent.**
  `fenbase/server.go` implements `session.list/create/start/attach/detach/input/stop`
  and `trajectory.export`; `fenbase/client.go` and
  `fenbase/cmd/fenbase/main.go` implement its own connection client. Attach
  subscribes to recorded output and permits one input controller; it does
  not provide a terminal with resize/signals or native TUI protocol access.
- **Reuse:** extract session metadata/query logic and native-ID mapping.
  Write a server-authorized adapter for existing `sessions.*`/board callers
  or migrate callers explicitly. For Codex native TUI, bridge the native
  app-server protocol with workspace authorization; passing a `fennec://`
  URI to the current `fen attach` cannot work. FEN-1130's native Codex TUI
  probe demonstrates a possibility, not a shipped Fenbase bridge. Other
  agents' native TUI attachment remains unproven. Preserve the distinction
  between attaching to a live host, loading persisted native history, and
  reading Fenbase's trajectory.

The concrete API inventory clients currently depend on is:

| Consumer | Existing entry point | Server-facing contract that Fenbase lacks |
| --- | --- | --- |
| Menubar | `native/macos/ControlClient.swift`; `internal/cli/control.go` | Local control RPC plus account/settings/cloud/agent/session handlers; authenticated daemon lifecycle |
| Desktop | `desktop/src/control.rs`; `internal/cli/board.go` | `board.call`, session operations, change waits, transfer/preview/computer access through daemon services |
| iOS | `mobile/fennecmobile.go`, `mobile/{board,boardlist,transcript,previews,workers}.go`; `ios/Fennec/RuntaAuth.swift` | Runta auth, resident terminal/board transport, session list/stream, request changes, worker and preview access |
| CLI | `internal/cli/{fen_sessions,session_command,fen_agent_login}.go` | `fen attach`, thread-backed `fen session` commands, account/login and structured errors |

`internal/control/protocol.go` uses `method/params/result/Fault` over local
control sockets. `internal/board/http.go` exposes routes such as
`GET /v1/projects`, request/message/answer endpoints, attachment chunks and
`POST /v1/sync` over an authenticated resident connection.
`internal/terminalstream/{protocol,operations}.go` provides the resident
transport. Fenbase instead exposes a WebSocket at `/v1` with
`type/workspace/session/data` envelopes and `/mcp/` for harness tools.
Similar version numbers do not imply compatibility. The existing board
handler explicitly warns against direct ingress exposure; mount it only
behind a new authenticated, workspace-scoped adapter, never verbatim on a
public listener. Client-side OS functions should remain client-side.

### E. Trajectories, messages, storage and synchronization

- **Fennec:** `internal/transcript/{transcript,event,codex,claude,agy,kimi,pi,cursor}.go`,
  `internal/chatlog/`, `internal/board/{journal,replica,recovery,main_channel,threads}.go`,
  `internal/cli/board_replication.go`, `internal/runtime/session_import*.go`.
- **Fenbase: parallel storage; structured/product history absent.**
  `fenbase/store.go` has CRC32C append-only state and per-session events,
  sequence cursors and export. `harness.go:read` stores raw protocol lines
  and stderr. It does not supply Fennec's normalized chat view, channel
  messages, request materialized views or replica synchronization.
- **Reuse:** directly import applicable transcript parsers, extending an
  adapter where the input is live protocol messages rather than native log
  files. Reuse board journal/replica semantics for board objects after A.
  Keep native conversation files, normalized presentation and audit events
  as distinct data. Do not replace the Fenbase WAL with board replication
  blindly: board mutations use per-object Lamport versions, while session
  events have ordered sequence numbers. Define a durable event-to-view
  adapter, recovery and retention boundary; backup/compaction remains work,
  not something already covered by a file append.

### F. Events, reconnection and weak networks

- **Fennec:** `internal/board/{watch,replica}.go`,
  `internal/terminalstream/{transport,ping,window,wire_window,mailbox,write_scheduler}.go`,
  `internal/launcher/reconnect.go`, `internal/cli/resident_reconnect.go`,
  `internal/localssh/{mac_relay_health,relay_link_telemetry}.go`.
- **Fenbase: parallel minimal event transport.**
  `server.go:streamEvents` polls at 100 ms, reads 32 events per attached
  session per pass, and advances its connection cursor after sending.
  `session.attach` accepts `after`; this is a useful replay primitive.
  `client.go:read` closes on event-buffer overflow, and `Call` reports that
  mutation outcome may be unknown on disconnect. There is no automatic
  reconnect/resubscribe or durable client acknowledgement in this client.
- **Reuse:** extract backoff/cancellation/liveness policies, then implement
  Fenbase-specific replay, cursor persistence and slow-consumer handling.
  Do not import PTY credit windows as if they described structured events.
  Add an explicit mutation identity/result lookup or idempotency contract
  before retrying create/input/execute; reconnecting must not execute a tool
  twice. Board change notifications can be reused for board services;
  session event delivery needs its own matching semantics.

### G. Threads, channel, owner agent and forms

Group 3 implementation: FEN-1148, 2026-12-07 (UTC+8). The following
inventory describes the original audit baseline; the implementation and
remaining boundaries are recorded at the end of this document and in
`board-services.md`.

- **Fennec:** `internal/board/{start,runs,run_handle,threads,main_channel,question,forms}.go`,
  `internal/threadrunner/{runner,start,thread_session,patrol,reclaim,steer}.go`,
  `internal/agents/owner/{service,board,runner,dispatch,agenda_dispatch,tools}.go`,
  `internal/formvault/`.
- **Fenbase: absent.** A `Session.Owner` is a user identifier, not an owner
  agent. Session CRUD has no request queue, channel intake, review state,
  durable run claim, structured question/permission answer, owner wake,
  steering/retry/reclaim or roadmap alignment.
- **Reuse:** reuse board state transitions and owner interfaces; provide a
  Fenbase implementation of the execution boundary to threadrunner.
  `owner.Deps` and its Board interfaces are useful seams. The current runner
  observes Herdr terminals/OSC state and launches runtime commands, so
  translating host turn/tool/wait/completion events is necessary before it
  can supervise Fenbase sessions correctly. Preserve run identity versus
  session identity and review versus done; do not recreate the workflow in
  WebSocket dispatch cases. Bind form secrets to the authorized principal.

### H. Reverse SSH, connected computers and placement

- **Fennec:** `internal/localssh/{reverse_relay,mac_relay,mac_relay_lanes,relay_resident}.go`,
  `internal/sshcarrier/`, `internal/sshtransport/`, `internal/tailnet/`,
  `internal/placement/`, `internal/cli/control_computers.go`.
- **Fenbase: parallel worker primitive; enrollment/relay absent.**
  `fenbase/execution.go` registers connected workers and sends tool jobs over
  the Fenbase connection; `RunWorker` runs snapshots and returns file changes.
  This is not Fennec Mac enrollment, reverse SSH, per-device presence, trust,
  approved access, transport recovery or capability-aware placement.
- **Reuse:** extract enrollment and transport services from daemon lifecycle
  code; reuse SSH carrier/transport primitives with explicit principal and
  host trust. Adapt the Fenbase executor to the resulting endpoint registry.
  Preserve the control-versus-workload distinction: a connected client can
  be an execution endpoint, but a Runta VM need not become a control client.
  Swift OS integration stays on the Mac; server Go code cannot provide its
  keychain, launch services or device approval UI.

### I. Runta leases and cloud execution

- **Fennec:** `internal/runta/{client,owned,ssh,transport,selection,shape,delete}.go`,
  `internal/cloudstate/`, `internal/cloudtarget/`,
  `internal/cli/{cloud_computer,control_cloud,cloud_quiesce}.go`.
- **Fenbase: direct plus parallel orchestration.** `fenbase/leases.go`
  directly uses `runta.Client`, including `CreateIsolated`, `WaitReady` and
  `ConnectOwned`; `cloud_execution.go` also calls `ConnectOwned`. Thus runtime
  creation, readiness polling and authenticated SSH are already reused, not
  missing items. Fenbase's own `cloudClient`, lease reservation/reconciliation,
  worker upload and job lifecycle are separate orchestration from the Fennec
  cloud-computer controller.
- **Reuse:** continue importing those Runta primitives; extract only the
  remaining lifecycle/diagnostic helpers where semantics match. Keep the new workspace-lease
  scheduler rather than importing the desktop assumption of one selected
  shared cloud computer. Add account-scoped budget/admission/usage bindings
  and lifecycle observability. A service-token lease is not automatically
  attributable to a paying user's account. Paid VM readiness and warm-cloud
  100 ms latency were not measured in FEN-1130; local lease allocation numbers
  do not establish that outcome.

### J. Previews, attachments and file transfer

- **Fennec:** `internal/preview/{store,http,reference,inline,markup,attachment_cache}.go`,
  `internal/board/{attachments,attachments_external,previews}.go`,
  `internal/sessiondownload/{serve,fetch}.go`, `internal/syncengine/`.
- **Fenbase: parallel file primitive; preview service absent.**
  `fenbase/files.go` supplies bounded read/write, manifests, path checks and
  hash-based conflict handling; `execution.go` and `cloud_execution.go`
  exchange snapshots/results. There are no preview references, immutable
  rendered attachments, thumbnails, client caches or matching download APIs.
  v1's 8 MiB limits and lack of multi-file transaction are explicit boundaries.
- **Reuse:** import preview rendering/reference and download components with
  an authorized storage adapter. Replace home/launch-receipt lookups in
  preview registration with session-to-workspace lookup. Reuse appropriate
  transfer/chunk/retry helpers, keeping compare-and-swap conflict semantics.
  Do not install the entire Mutagen project-sync lifecycle to solve an
  attachment download: it assumes a different peer/worktree model.

### K. Monitors and ingestion

- **Fennec:** `internal/board/{watchers,watcher_ledger,wakeups,trigger}.go`,
  `internal/agents/owner/{watchers,wakes,ingestions}.go`,
  `internal/threadrunner/{watchers,triggers,ingestions}.go`,
  `internal/ingestion/{supervisor,ingestion}.go`, `internal/monitorutil/`.
- **Fenbase: absent.** A lease reconciliation ticker is not a user monitor:
  no schedules, watcher state, wake deduplication, durable outcomes or
  ingestion-triggered channel/agent work exist in the server API.
- **Reuse:** reuse stored watcher definitions, ledger and ingestion
  supervisor; adapt their execution and owner wake interfaces after G/H.
  Preserve credentials and approval boundaries for external writes. Project
  scripts in `.agent/skills/` are not reusable product services and must not
  be bundled into Fenbase as an integrations product.

### L. Knowledge notes and Roadmap

- **Fennec:** `internal/board/{knowledge,knowledge_edit,main_agenda}.go`,
  `internal/agents/owner/{knowledge,agenda,agenda_align}.go`.
- **Fenbase: absent.** Workspace files can hold Markdown but do not supply
  knowledge indexing/editing, fixed notes, pagination, agenda interpretation
  or owner-driven alignment with requests.
- **Reuse:** reuse knowledge/agenda operations within A's workspace mapping;
  retain the human-owned goals and agent-maintained working/next distinction.
  Existing HTTP paths and on-disk layout still use project IDs; adapt those
  internally instead of inventing a second Roadmap storage format.

### M. Analytics, diagnostics, audit and usage

- **Fennec:** `internal/telemetry/{telemetry,trace,health,errors}.go`,
  `internal/analytics/`, `internal/applog/`, `internal/audit/`,
  `internal/relayreport/`, `internal/runtime/session_telemetry.go`,
  `internal/board/{usage,usage_accounts}.go`, `internal/runta/telemetry.go`.
- **Fenbase: mostly absent at product level.** Durable events and harness
  stderr exist in `store.go`/`harness.go`; benchmark artifacts exist under
  `fenbase/benchmarks/`. Those do not replace production traces, user consent,
  error taxonomy, relay diagnosis, account usage or budgets. The reused
  Runta client may emit its own diagnostics; there is no top-level Fenbase
  telemetry/analytics/audit service import.
- **Reuse:** import logging/trace primitives and shared event schemas, inject
  workspace/session/lease context, and bind usage to the account boundary.
  Adapt existing home-based telemetry consent/spool configuration before
  using it in a multi-user process. Project-specific Fennec Analytics tools
  are not a service to ship. Benchmark memory counts are not production
  capacity or a substitute for these measurements.

### N. Mobile push

- **Fennec:** `internal/board/push.go`, `website/deploy/push.js`.
- **Fenbase: absent.** WebSocket session output is not APNs delivery while a
  phone is disconnected. Existing board push stores opaque device handles;
  the website Worker holds the APNs delivery integration.
- **Reuse:** reuse that sender/handle flow, scoped to the authenticated user
  and authorized workspace notifications. Preserve the external delivery
  boundary or explicitly replace it if all hosted services must move to
  Runta. Do not assume importing Go code also moves the deployed Worker or
  gives Fenbase its credentials.

### O. Other existing capabilities needed for broad parity

- **Fennec:** `internal/computer/{service_linux,session_linux,command_linux}.go`
  (persistent browser/desktop surfaces), `internal/browserterminal/`,
  `internal/cloudarchive/`, `internal/builddispatch/command.go`,
  `internal/byoc/`, and agent setup/update helpers in `internal/setup/` and
  `internal/agentcmd/updates.go`.
- **Fenbase: absent as product services.** Remote command execution could
  launch such tools, but has no managed browser surface, authenticated
  upload/download/view lifecycle, archive service, resource-aware build
  admission or BYOC onboarding API. Pinned harness commands do not provide
  agent installation/update orchestration.
- **Reuse:** register existing Go services behind workspace/endpoint
  capabilities, reusing worker selection and file/preview access. Keep
  platform installation on its platform. Browser process lifecycle and
  native OS access cannot simply run in the confined harness. Archive and
  object-storage provisioning must be designed alongside Fenbase durability;
  v1 does not automate its registry/object-store backups.

## Boundaries that should remain new or require an adapter

1. **Multi-tenant isolation:** `fenbase/{auth,confine,sandbox_linux,network_linux}.go`
   and per-workspace grants are new server requirements. Existing trusted
   local-daemon access and product sandbox policy are not equivalent kernel
   confinement. Preserve them when reusing setup/runtime code.
2. **Execution model:** Fennec predominantly manages native terminals and a
   Codex app-server. Fenbase hosts isolated protocol processes with remotely
   executed tools. Reuse parsers and state machines, but write the executor
   and protocol adapters required by that difference. Do not weaken the
   remote-only boundary to make a launcher import work.
3. **Storage model:** board project/request replicas, native conversation
   files, Fenbase session WALs and workspace snapshots serve different
   purposes. Share durable-storage primitives only after defining ownership,
   replay and conflict semantics; importing one store cannot migrate another.
4. **Process/global coupling:** `internal/cli` combines settings, auth epoch,
   daemon lifetime, selected cloud runtime and home paths. Extract smaller
   services instead of embedding a whole control daemon per user. Audit
   package-global caches and environment configuration as well as file paths.
5. **Language/platform:** Go packages under `internal/` can already be
   imported by `fenbase/` in this module. Swift/Rust UI and OS integration
   should consume a compatible service boundary; they cannot be Go imports.
   Node/other harness runtimes stay external processes. A new SDK adapter
   must honor the same process/network/tool restrictions.
6. **External infrastructure:** Runta auth/billing/compute, Magpie service
   access, APNs and browser/provider login are not obtained merely by
   importing repository clients. Keep explicit deployment/identity boundaries
   and distinguish code reuse from provisioned operational capability.

## Suggested dependency sequence and review gates

1. Decide A's workspace mapping and principal/credential ownership. Document
   authorization for every service, including attachments and subscriptions.
2. Extract B/C shared cores; retain working v1 adapters. Demonstrate a native
   conversation survives host restart, including Claude, and credential
   changes do not cross users. Add M instrumentation as each path lands.
3. Complete D/E/F: one existing client lists, attaches and resumes a session;
   disconnect/reconnect replays missing output without duplicate input/tool
   execution. A native Codex bridge and text/event clients have separate
   acceptance criteria.
4. Adapt G, then L/K: channel message creates a durable run, owner receives
   completion, questions/replies survive reconnect, and monitor wakeups do
   not duplicate runs. Knowledge/Roadmap remains workspace-scoped.
5. Integrate H/I/J and then N/O for device, cloud, file and broader parity.
   Existing connected-worker execution can support earlier steps; full
   Fennec worker enrollment is not required to begin them. Measure real
   cloud readiness only in a separately authorized paid-resource exercise.

These are future verification gates, not checks performed for this report.
The next decision is which rows to implement first. No production code,
client migration, deployment or credential movement is part of FEN-1138.

## FEN-1140 implementation: shared service boundary (group 1)

This section supersedes the A/B/C baseline descriptions above for the group 1
implementation. It also incorporates the group 1 contracts in FEN-1143's
`learn-from-codex-app-server.md`. Groups 2–5 remain separate integrations.

### Packages and ownership

| Shared API | Responsibilities and consumers |
| --- | --- |
| `internal/servicescope.Scope`, `Open`, `Default` | Immutable user/workspace IDs, private per-user/workspace service home, shared workspace storage namespace, traversal/symlink rejection. `Default(home)` preserves existing single-user roots. A scope is not an authorization grant. |
| `internal/agent.HarnessCatalog`, `ConfigID` | One identity catalog for existing Fennec discovery/panel metadata and Fenbase adapters. Codex Desktop and CLI share the same account configuration, but keep distinct harness identities. |
| `internal/agentcmd.ClaudeResume`, `SessionRequest` | Explicit native conversation resume and Codex/ACP/ZCode create/resume requests. Existing Fennec session import and app-server input and Fenbase use the same builders. No global-latest fallback. |
| `internal/agentconfig.SelectModel`, `GatewayModelAvailable`, `Gateway` | Extracted model selection and model-table validation, consumed by existing setup writers and scoped Fenbase configuration. Gateway configuration is imported from Magpie's generated files; provider tables, model limits and reasoning metadata are retained rather than reimplemented. |
| `internal/agentservice.Service` | Account views/logout, credential push/watch/merge, Magpie credential synchronization, native login source lifecycle, stored model selection, configuration CAS, scoped preparation and refresh reconciliation. Existing resident `cloudops` account/model/credential operations use `Default(home)`; Fenbase constructs a scope after authorization. |
| `internal/agentservice.SessionStore`, `Session`, `Provenance` | Scoped session load/update, immutable origin and redacted effective-runtime provenance. `fenbase.Store` implements the repository interface using its existing journal; no replacement persistence engine. |
| `internal/agentservice.RuntimeHost`, `RuntimeKey`, `Capabilities`, `SessionLifecycle` | Runtime compatibility, exact-turn interruption, runtime unload and distinct durable archive/delete contracts. `fenbase.Host` implements the runtime interface. Pooling and durable archive/delete are not advertised as implemented. |

The shared service delegates to the existing `internal/setup` implementations
for native credential conflicts, atomic writes, account summaries/logout,
platform-source login preparation and Magpie store reconciliation. New setup
entry points accept an explicit inherited environment, snapshot only one
agent's files, reconcile a runtime refresh using the existing OAuth decision
rules, and read stored native model metadata without executing a host CLI.
Existing default callers retain their process environment, keychain and
native CLI refresh behavior; tenant callers cannot opt into those implicitly.

### Authorization, credentials and runtime identity

- `fenbase/services.go` binds every `provider.*` request to the authenticated
  user and currently authorized workspace. A payload cannot choose another
  user's home. Credential watch rechecks grants before returning; account
  mutations and host preparation serialize on the service-scope lock.
- The server owns pinned executables, version identity, filesystem mounts,
  network allowlists and remote-tools-only policy. Tenant profile edits do not
  change these. Global `env:NAME` credential expansion is removed. Global
  provider files/secrets are restricted to loopback development fixtures;
  production imports provider material through the scoped account operations.
- Profile responses omit tokens and exported credential-bearing configuration.
  Profile edits require the previously read revision. Credential revisions
  advance when synchronized credentials change; incompatible future runtimes
  receive different compatibility keys. Configuration/logout unload only the
  affected user's agent runtimes in that workspace.
- Native session homes remain per session. Only that agent's files and
  environment are staged. Existing credential watchers feed refreshes back
  through the shared merge/CAS logic during runtime and at exit. A changed or
  disconnected profile fences an old runtime's credential writeback.
- A runtime key includes user, workspace, harness, executable/version identity,
  opaque account reference, credential revision, configuration fingerprint,
  authentication epoch and sandbox fingerprint. The current sandbox includes
  session-specific isolation, so these keys deliberately do **not** permit
  sharing a native process across sessions yet. Group 2 must introduce a
  proven multiplexing adapter and keep session-specific tool capabilities.
- First-prepared provenance cannot be rewritten through `SessionStore`.
  Subsequent preparations persist the effective redacted profile and native
  resume source. Queued host writes and tool operations recheck principal
  epoch/grants; native IDs alone never address a Fenbase session or pool.
- Fenbase SCRAM/HBA, owner/GRANT and kernel confinement remain authoritative.
  An authenticated workspace member can read shared session metadata but
  cannot start, send input, interrupt, unload or execute with another member's
  provider account. Neither a native account nor a Magpie token grants
  workspace access.

Magpie connection uses an operator-approved HTTPS endpoint, a scoped token,
the existing gateway model-catalog parser and Magpie-generated configuration.
It does not start the resident machine-wide port-3425 service for every user,
implement another Magpie provider, or copy stored provider credentials to an
external gateway. Gateway provisioning and browser/Keychain consent remain
explicit deployment/credential-source concerns. Native login preparation,
activation and discard are shared service entry points; executing login and
collecting consent stays with the existing trusted client or a future confined
credential-source adapter, never an unconfined server process.

### Lifecycle and continuation contracts

`session.start` starts/resumes a runtime; `session.attach`/`session.detach`
manage subscriptions. `session.interrupt` requests cancellation of a specific
active turn (currently Codex and OpenCode); unsupported adapters report that
capability as false. `session.unload` stops the process without deleting native
history or durable events, and `session.stop` remains its compatibility alias.
Archive and delete have separate durable service contracts and explicitly
return unsupported until their later integration. An interrupt response means
the request was sent, not that terminal native completion has been observed.

Claude records native `system/init.session_id` and passes explicit `--resume`
on restart. Codex/ACP/ZCode use the shared native-session request builder and
Pi retains its private session file. Native restoration never replaces the
Fenbase WAL, monotonically sequenced events, or `after` cursor replay. No
history-snapshot substitution or new canonical client trajectory is introduced.

### Entry points for groups 2–5

| Group | Reuse directly | Work deliberately remaining |
| --- | --- | --- |
| 2 | FEN-1146 now adds the shared control adapter, atomic cursor attach, recoverable approvals, turn/item projection, durable input identities and indexed replay on top of group 1 | Runtime/client validation remains with batch/nightly. Multiplexed Codex pooling remains disabled until recovery is validated; retain process-per-session isolation. |
| 3 | Authenticated scope plus `Scope.Storage`, session repository and runtime execution boundary | Board/thread/channel/form/owner adapters. Shared workspace storage is distinct from per-user credential home. Preserve default Fennec board paths; do not expose a resident handler as authentication. |
| 4 | Immutable workspace identity, service/credential home, authorized runtime and existing Runta execution adapter | Worker/reverse-SSH, cloud/file/preview services, monitor/knowledge namespaces and diagnostics. Bind caches/watchers to the scope; do not resolve user-visible names into paths. |
| 5 | Runtime unload separate from `SessionLifecycle.Archive/Delete`, scope and capability descriptors | Durable archive/delete/fork retention rules, push, computer/browser surfaces and build dispatch. Do not implement archive as stopping a native host or deleting an arbitrary directory. |

FEN-1146 consumes these interfaces without another catalog, account store or
global-home abstraction. Its implementation is detailed below. Pooling remains
gated on event/recovery and security validation; no multi-tenant pooling capacity
claim follows from either group.

### Review coverage and limitations

Added focused tests for namespace traversal/symlinks, legacy path preservation,
host-environment exclusion, cross-workspace credentials, redacted profiles,
stale configuration edits, generated-model metadata preservation, native
resume selection, GRANT/auth-epoch enforcement, identical native IDs across
users, immutable provenance and exact-turn interruption. Existing setup and
runtime tests continue to cover the extracted default behavior.

Per the feature-thread delivery policy, these tests and compilation are not
run in this request, and CI/deployment is not awaited. Formatting and diff
inspection are not a substitute for the shared build/nightly checks. No
production accounts, live credentials, paid runtimes or client installations
are used as validation fixtures.

## FEN-1146 implementation: sessions and recovery (group 2)

Implemented 2026-12-07 (UTC+8), following FEN-1140 and the group-2 recommendations
in `learn-from-codex-app-server.md`. This supersedes the group-2 missing-capability
claims in the original audit, not the remaining group-3–5 work.

### Shared interfaces and client entry

- `/v1` retains SCRAM/HBA authentication. A client requests `control/1` in
  `auth.begin`; `auth.ok` advertises support. Authenticated requests/responses
  use the existing `internal/control.Request`, `Response` and `Fault`. Session
  notifications use the same request envelope, with an empty ID and method
  `sessions.event`. Old `v/type/data` requests and event subscriptions remain
  readable; new input mutations require a durable `operation_id`.
- `internal/agentservice.SessionParams` is now the shared source of the existing
  `controlplane.SessionParams` alias. The same package owns `AttachParams`,
  `AttachResult`, `SessionEvent`, `SessionNotification`, `TurnItem`,
  `PendingRequest` and `Operation`. `fenbase.Event` aliases the shared event type.
  `sessions.list/attach/resume/send/read/stop` map to the scoped Fenbase service;
  resume maps to `session.start`, while attach only subscribes. The existing
  `runtime.LocalTerminal` type supplies the client listing; compact UUID labels
  and canonical Fenbase UUIDs address the same authorized session.
- `fen attach [--context NAME] [--after sequence] [--json] <session-id>` uses
  the current Fenbase context saved by `fen login` (FEN-1170; `FENBASE_URI`
  still overrides it for one command), authenticates through the existing
  Fenbase client, and reconnects from the last successfully consumed event. Interactive
  input, `/runtime`, `/interrupt`, `/approve`, `/request`, `/operation` and
  `/quit` share that connection. JSON mode exposes the durable event stream.
  This is the Fenbase transport adapter, not an emulation of a Herdr PTY or an
  automatic migration of already-installed Desktop/iOS connection settings.
- `internal/transcript.Live` reuses the existing `transcript.Item`, Claude/Pi
  parsers and tool presentation for Codex, ACP (including OpenCode), Claude,
  Pi and ZCode native events. Structured items retain stable IDs across deltas
  and replacements. Clients replace a full item instead of appending its text
  twice. Redacted raw native output remains diagnostic data in the same log.

### Recovery contract

- Attach captures session metadata, current canonical turn, pending requests
  and a durable high-water cursor under the store lock, then installs the
  subscription. A per-connection gate prevents events from overtaking the
  attach reply and prevents old batches crossing a detach/reattach boundary.
  `after` remains the last applied event: replay starts at `after + 1`, including
  events preceding the returned high-water cursor. Metadata is not a history
  snapshot and must not advance the client's applied cursor. Future cursors
  are rejected. All retained events remain available; no retention expiry is
  introduced here.
- CRC-checked WAL recovery builds an in-memory sequence-to-offset index once;
  subsequent cursor pages seek to the requested suffix. The same append/fsync
  and torn-tail recovery implementation serves metadata and event journals.
- Input operation IDs are separate from RPC IDs. An intent is persisted before
  writing to the native host; repeated IDs return the existing outcome and
  changed payloads are rejected. `submitted` means a write completed, not a
  completed turn. `uncertain` survives process/server loss and is never
  automatically resent. `session.operation` supplies uncertainty lookup.
  Native writes have deadlines; the client reports the operation ID on an
  uncertain result. This is not an exactly-once guarantee for remote tools.
- `turn.started`, `item.updated`, `turn.interrupt_requested`, `turn.completed`
  distinguish native acceptance from terminal completion. Interrupt targets the
  canonical active turn and maps to its current native identity. Runtime loss
  records an uncertain terminal state rather than inventing successful completion.
- Approval requests persist owner, principal epoch, runtime generation,
  turn/item, permitted decisions, deadline and resolution. Disconnecting a
  subscriber does not discard a native callback. Another authenticated
  connection of the same owner can answer through `session.respond`; WAL
  compare-and-set selects one answer before delivery. A lost delivery is
  `uncertain`, not silently retried; `session.request` and cursor replay expose
  the result. Expired turns/runtimes invalidate their callbacks. A restarted
  process never receives an old process's approval response. A deadline watcher
  rejects expired live callbacks. Native local tools remain unapprovable;
  allow-once applies only to the existing recognized Fenbase remote-tool choices.
- Subscriber queues are bounded by 128 messages and 24 MiB. Event delivery
  cannot block the reply reader; overflow closes only that client and its next
  attach replays from its applied cursor. Pending native approvals are capped
  at 128 and 4 MiB of parameters. Server output and native writes have deadlines.
  Slow subscribers do not own a global event delivery lock.

### Removed duplication, dependencies and remaining groups

The new client uses shared control envelopes rather than another RPC dialect;
session parameters and event types have one definition, and item presentation
uses `internal/transcript`. The automatic ACP permission branch is replaced by
the recoverable request path. Input text is recorded as a structured turn item,
removing the separate raw `input` event. Cursor reads reuse WAL validation rather
than rescanning every old event on each subscriber tick.

Static import review also exposed a group-1 cycle:
`agentservice -> agent -> launcher -> terminalstream -> cloudops -> agentservice`.
The existing read-only `OriginalEntry` resolver and its sidecar type now live in
`internal/agentcmd`; launcher delegates and version discovery calls that same
implementation. This removes the cycle without duplicating wrapper resolution
or changing installation behavior.

- Group 3's board/thread/channel/form/owner integration is now implemented by
  FEN-1148 (see below). The group-2 commit itself changed no board/owner paths.
- Group 4 owns workers/reverse SSH, cloud lifecycle, files/previews, monitors,
  knowledge and diagnostics. Existing remote execution and sandbox boundaries
  remain authoritative; no local central-service executor was introduced.
- Group 5 owns push, browser/computer surfaces, archive/delete/fork retention and
  build dispatch. Runtime unload remains distinct from those durable operations.
- Process pooling remains deliberately disabled. Recovery fixtures must first
  be exercised, then any multiplexing adapter must preserve user, workspace,
  credential/revision, configuration, executable/version and sandbox isolation,
  with process-per-session fallback. No shared native socket or global pool is
  enabled by this change.

Test sources cover two-client cursor replay, operation races/restart, stale
approval generations, responder ownership/CAS, native projection fixtures,
shared control envelopes, CLI input IDs and delta/full-item rendering. Per the
owner's feature-thread policy, tests and compilation were not run, CI was not
polled and no production account or native installation was used as a fixture.
Formatting, whitespace and static import-graph review are not runtime validation.

## Group 3 implementation (FEN-1148)

Implementation date: 2026-12-07 (UTC+8). This increment follows FEN-1143's
group-3 recommendations and reuses FEN-1140/FEN-1146's services and protocol.

- `fenbase/board.go` exposes authenticated `board.*` methods on the existing
  SCRAM/HBA/control connection. The resident board HTTP handler is not exposed.
  An internal board project maps to one immutable Fenbase workspace. Shared
  state uses `Scope.Storage/board`; account/configuration homes remain scoped
  to the authenticated user and workspace. The board working directory maps
  to the existing Fenbase workspace, without making a second working copy.
- `internal/board.Store` accepts storage/workspace paths, a per-store launcher
  and run principal/epoch. Its default resident paths and global launcher
  behavior remain compatible. Fenbase supplies a non-executing launcher;
  its runtime adapter consumes the board's durable run assignments. The
  terminal-specific `threadrunner.StartRun` readiness, placement and local
  terminal paths are not invoked in the central service.
- Threads use existing create/follow-up/retry/stop/report transitions and run
  fences. `BoardRun` binds a board run to the same canonical session ID, its
  latest turn and applied WAL cursor. The adapter calls the existing scoped
  `startHost`, `RuntimeHost.Send`, input reservation and attach/recovery paths.
  An uncertain submission is not sent again after restart. Superseded runs
  lose their runtime; stopping/revoking uses the existing host termination and
  pending-request expiry. Follow-ups use board's existing new-run transitions.
- Canonical turn completion uses existing `CompleteWithKey`, including its
  late-run fence and review-before-done policy. Item deltas/full replacements
  use the group-2 `TurnItem` and `transcript.Item` identities. Replaying a
  terminal event cannot append a second completion; `NoteMainEvents` uses
  the board's existing event deduplication to wake its owner.
- `board.form.post/submit` reuse `MessageForm`, `FormSubmission` and board form
  validation/delivery. Hosted agents get run-bound `thread_ask` and
  `thread_report` MCP tools. `board.approvals` renders live `PendingRequest`
  choices using the same form types; `board.approval.respond` delegates to
  `session.respond`. There is no second approval record or decision CAS.
  Projection carries the current runtime generation so reading a form does
  not expire a live callback. Restart/cancel/revocation retain group-2 expiry
  and owner/epoch fencing. Secret fields, external actions and previews are
  refused in this increment rather than creating a second formvault/transport.
- `internal/agents/owner.Runner` provides the real owner loop, channel claim,
  history, dispatch and forms. `NewServiceMagpie` injects the approved scoped
  gateway/token/model, disables redirects/proxy inheritance, and rechecks
  authorization before requests. The workspace owner explicitly enables this
  service against a profile revision; credential/profile/epoch changes stop
  it until reconfigured. Tool authorization and definitions expose only the
  group-3 tools. Agenda/monitor execution and external integrations are off.

### Duplication and remaining work

Fenbase previously had no board/form/owner implementation to delete. This
change avoids introducing parallel request statuses, run claims, form storage,
channel history, owner model loops or approval decisions: those operations
delegate to the existing packages. The added code is the authorized protocol,
storage/execution adapters, canonical event projection and lifecycle binding.

Group 4's worker/cloud/file, monitor/knowledge and diagnostic integrations are
recorded in the FEN-1153 section below. Group 5 still owns mobile push, browser/computer surfaces,
archive/delete/fork retention and build placement/admission. Secret delivery
must reuse formvault with those execution/transport boundaries; this server
does not enable password fields. Native process pooling remains disabled.
Desktop/mobile clients still need to consume the new board methods; this is
server integration, not a client UI migration.

Focused regression sources cover workspace grants/isolation, run principal
binding, live approval projection, two-device approval CAS, completion replay,
follow-up run transitions, uncertain-input recovery and owner account/tool
isolation. Per the feature-thread policy, no tests or compilation were run,
no CI was polled, and no production accounts or paid compute were used.

## Group 4 implementation (FEN-1153)

Implemented on 2026-12-07 (UTC+8). The API, setup prerequisites and limits are
in [operations-services.md](operations-services.md). This is server integration,
not Desktop/iOS migration or proof of live platform acceptance.

- **H:** scoped enrollment uses `localssh.LinkBootstrap`, existing pairing
  identities, alias/host trust and relay-process checks. `DialPairedRelay`
  shares the existing inner SSH handshake. The Fenbase connected worker and
  paired endpoint feed the same executor; cold platform installation remains
  the existing Fennec pairing flow, not a second enrollment UI.
- **I:** existing Runta creation/readiness/SSH are retained. Isolated-name and
  purpose-fenced deletion is shared in `runta.DeleteOwnedIsolated`, with a
  durable deletion revision. Per-owner runtime limits, explicit service funding,
  principal/time accounting and per-runtime lifecycle locks are added. The
  desktop shared-cloud selection/deletion controller is intentionally not
  applied to isolated workspace leases.
- **J:** `preview.Store` accepts a workspace resolver and `board.Store` an
  artifact home. Shared immutable rendering/references feed channel/form/thread
  attachments and MCP `preview_register`. Authorized chunk reads and
  `sessiondownload.ServeWorkspace` reuse existing artifact/download formats.
  Existing file CAS and native resume storage remain authoritative.
- **K:** board definitions/decisions/ledger/wakes and ingestion supervisor,
  watcher, trigger parser, logging/backoff and owner tools are reused. Injected
  command/probe/script execution runs remotely, including streamed stdout/stderr;
  epoch revocation and definition revisions cancel old registrations. Bounded
  remote runs retain the ten-minute/64 KiB-stream limits.
- **L:** knowledge listing/read/edit/history and Roadmap use the existing board
  implementation and fixed notes. Owner tools are enabled through group-3 scope
  and authorization injection; Goals stay human-owned and autonomous agenda
  dispatch stays off. Scoped model validation replaces the resident global
  model-probe hook, so importing threadrunner cannot launch a central CLI.
- **M / FEN-1143 group 4:** scoped `audit.Store` and `telemetry.ErrorKind`, durable
  job identity/correlation, per-user admission, worker cancellation and runtime
  fencing are connected. Unknown operations are queryable and explicitly
  acknowledged, never automatically rerun. Received results remain in the WAL
  before CAS application. No global analytics or billing service is duplicated.

Removed duplication: both SSH endpoint paths now share one snapshot/result
transport; existing relay bootstrap and Mac relay share one private-key reader;
session/home and workspace downloads share one stream implementation. The
watcher executor/probe and script start hooks preserve the existing parser and
supervisor rather than adding another scheduler, monitor ledger, knowledge
store, preview format or audit format.

Remaining group 5: mobile push, browser/computer operations, archives/fork,
retention/backups/idle unload and build dispatch. Secret-form delivery and
native host pooling remain separately gated. Cold machine installation and
live transport/provider acceptance still need the real platform environment;
no new paid resources or production credentials were used here.

Regression fixtures were added but not run. Only formatting, whitespace and
source import-graph inspection were performed under the feature-thread policy;
there was no compilation, test execution, CI polling or deployment validation.

## Group 5 implementation (FEN-1166)

Implemented on 2026-12-07 (UTC+8). The API, lifecycle rules and limits are in
[lifecycle-services.md](lifecycle-services.md). This completes the five-group
server reuse plan; Desktop/iOS UI migration and live deployment acceptance remain
separate work.

- **N (Mobile push):** `fenbase/push.go` exposes `push.register/remove/list/notify`
  reusing `internal/board`'s `PushDevice`, `Notification`, `RegisterPushDevice`,
  `RemovePushDevice`, `PushDeviceNames` and `Notify`. Handles live under each
  user's private `servicescope.Scope.Home/board/push-devices.json`, isolated from
  workspace-shared board storage. Canonical `request.pending`, `turn.completed`
  and `CompleteWithKey` thread reports trigger deduplicated best-effort push
  notifications without altering the Cloudflare Worker APNs delivery boundary.
- **O (Browser/computer surfaces):** `fenbase/computer.go` exposes
  `computer.start/status/done/action` and MCP `computer_action`, reusing
  `internal/board`'s `PostComputer`/`PostComputerForThread`/`FinishComputer`/
  `ComputerState` and `internal/computer`'s autonomous subcommand allowlist.
  All browser/desktop execution runs remotely through group 4's `executeOperation`;
  no browser process runs on the central server.
- **O / FEN-1143 group 5 (Archive, fork, retention, backup, idle unload):**
  `internal/agentservice` adds durable archive/fork/retention fields on `Session`,
  `Fork` capability and `SessionLifecycle.Unarchive`; `fenbase/lifecycle.go`
  implements `SessionLifecycle` (`session.archive/unarchive/delete`), lineage-bound
  `session.fork` (copying canonical `1..boundary` events with pending callbacks
  expired and zero credential-home copying, so parent deletion cannot break a
  fork), `session.retention`, `retention.run`, `lifecycle.status`, and background
  `maintainLifecycle` safe idle unload and host count/RSS eviction that never
  evicts active turns, pending approvals or active/uncertain jobs.
  `internal/cloudarchive` adds an optional `BoardRoot` seam (`Options.BoardRoot`,
  `ImportWithOptions`), which `fenbase/backup.go` (`backup.create/list/inspect/restore`)
  reuses alongside SHA-256 verified session/trajectory archives while excluding
  credential homes.
- **O / FEN-1143 group 5 (Build dispatch):** `fenbase/build.go` exposes
  `build.plan/dispatch/stats`, `worker.metrics` and MCP `build_dispatch`, reusing
  `internal/placement` (`Decide`, `Rank`, `ReservedRoom`, `Record`, `Append`,
  `Read`, `Stats`) and `internal/builddispatch.ExitDeferred` (75). Builds run
  only on authorized remote workers via `executeOperation`, never on the central
  server.

Removed duplication: replaced the `session.archive`/`session.delete` unsupported
stub in `fenbase/server.go` with `SessionLifecycle`; reused `internal/board/push.go`
rather than a second device store/sender; reused `internal/cloudarchive` via its
new `BoardRoot` option rather than duplicating board journal/attachment/knowledge
archiving; reused `internal/placement` policy and ledger rather than adding a
second build scheduler; and reused `internal/board` computer cards plus group 4's
remote execution boundary rather than embedding a central browser service.

### Remaining gaps after all 5 groups

1. **Client UI migration:** Desktop (`desktop/src/control.rs`), Menubar
   (`native/macos/ControlClient.swift`), and iOS (`mobile/`, `ios/`) still talk
   to the legacy local control/board/resident contracts; migrating them to
   Fenbase's `/v1` `control/1` protocol is separate work.
2. **Native host multiplexing/pooling:** `Capabilities.Multiplex` remains false
   and process-per-session isolation remains active until multi-thread Codex
   pooling security and recovery fixtures are separately validated.
3. **Secret form delivery:** `formvault` password/secret fields and external
   action entries remain disabled on Fenbase board forms until end-to-end
   encrypted secret transport is wired.
4. **Autonomous agenda dispatch & BYOC onboarding:** Owner `Agenda.Off` remains
   true; `internal/byoc` onboarding and agent install/update orchestration
   (`internal/agentcmd/updates.go`) remain host/platform-side concerns.
5. **External infrastructure & runtime acceptance:** Runta billing attribution
   (vs operator `funding: "service"`), Cloudflare Worker APNs credentials,
   Magpie gateway provisioning, cold Mac pairing/relay installation, and live
   compilation/test/e2e validation on batch/nightly remain outside this feature
   thread.
6. **Storage limits:** Existing 8 MiB workspace snapshot limits and
   non-transactional multi-file CAS remain explicit v1 boundaries.

Regression fixtures were added in `fenbase/lifecycle_test.go` and
`fenbase/runtime_test.go` was updated for the newly implemented lifecycle
capabilities. Only formatting, whitespace and static import-cycle checks were
performed under the feature-thread policy; no compilation, test execution, CI
polling or live deployment validation was run.
