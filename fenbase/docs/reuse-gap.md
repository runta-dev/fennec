# Fenbase reuse gaps (FEN-1138)

Research date: 2026-12-07 (UTC+8). Documentation only; no migration is authorized by this report.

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
