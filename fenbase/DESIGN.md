# Fenbase

The centralized always-on home for your agents.

FEN-1130, updated 2026-12-07 (UTC+8). Implementation is authorized. The owner's workspace-first decisions supersede the original design-only, single-user and per-session-directory proposals.

## Workspace first

Fenbase centrally hosts agent loops, their trajectories and fast file storage. A **workspace** is the shared directory on which sessions and execution machines operate. It is the primary object, not a project. There is no project, organization, task/thread or knowledge-note layer in v1.

| Object | First-version rule |
| --- | --- |
| User | Authenticated account; may own multiple workspaces. No plaintext password storage. |
| Workspace | Globally unique name, immutable UUID, owner, access grants and one shared directory. Renaming changes only the name. |
| Session | Belongs to one workspace; pinned harness, resumable state and append-only trajectory. Sessions in that workspace see the same files. |
| Execution machine | Authenticates to one workspace and executes its explicit tool requests. Cloud lease or connected user machine. |

`fennec://user:pass@host/workspace` selects a globally named workspace; the user/password authenticate access, not a namespace. If Alice creates `foo`, Bob cannot create another `foo`; Bob can connect to Alice's `foo` only after a grant. Owner access is implicit; only the owner or server administrator changes grants. Revocation affects open connections too. Use UUIDs in storage paths and internal references; never join a caller's workspace name onto a filesystem path. This follows PostgreSQL's cluster-wide database names and owner/GRANT model, while exposing no SQL or user-defined tables.

Each workspace has a **nominal 100 GiB** allowance. Do not preallocate/reserve it: all workspaces share actual disk capacity. Check actual free space and actual usage; report logical quota and physical availability separately. Creating 100 workspaces does not allocate 10 TiB. Trajectories and checkpoints also consume physical storage and cannot evade accounting. Admission must reserve headroom for journal writes and return an explicit storage-full error.

Lifecycle: create directory and durable metadata; grant/revoke access; create/resume sessions; attach execution machines; rename without moving data. Destructive workspace deletion is not an MVP operation. Disconnecting a client does not stop a session or delete its files.

## Connection, authentication and access

- Parse the URI with standard URL parsing and percent-decoding. Reject unsupported schemes, ambiguous/missing workspace names and malformed endpoints. Redact userinfo in all errors/logs. Prefer prompting or stdin over putting passwords in shell history.
- Use TLS in deployment. Authentication is SCRAM-SHA-256 with random salts, bounded iterations, client/server nonces, client proof and server signature. Store only salted verifier material; do not send plaintext passwords in the protocol. Reject replay, malformed proof and nonce mismatch. Local isolated development may explicitly opt into loopback cleartext transport.
- An ordered `hba` configuration matches source CIDR, username and workspace, then `scram-sha-256` or `reject`; first match wins, implicit reject. HBA admission does not substitute for workspace grants. Never trust client-supplied forwarded IPs by default.
- A grant permits using that workspace's shared files, sessions and execution machines. Workspace membership is a shared trust boundary; ungranted users cannot list, attach, export or access files there. Credential changes/revocation must invalidate affected live access.
- Machine enrollment uses scoped credentials and pins the workspace UUID after name resolution. Do not publish unrestricted SSH listeners, forward agent credentials or mount server metadata into a worker.

## Execution and the shared directory

The central machine runs **only the core agent loop and file access**. Shells, builds, searches requiring subprocesses, browser tools, arbitrary MCP tools and other execution run on a controlled machine. A prompt instructing an agent not to execute locally is not enforcement. Never intercept a local shell command and silently rerun it remotely.

| Workspace access option | Tradeoff / decision |
| --- | --- |
| NFS/network mount | Immediate shared filesystem semantics, but every metadata/data miss pays network RTT; requires client mount support and reliable connectivity. Not a universal Mac/Internet default. |
| Full bidirectional sync | Simple offline checkout, but expensive initial copies and conflicting writes. Never use last-writer-wins across sessions. |
| Manifest + on-demand file transfer, explicit tool boundary | Chosen portable baseline: fetch needed state, execute remotely, return changes with base revisions. Central storage remains authoritative; detect stale writes and surface conflicts. No claim of POSIX coherence during a remote tool. |

The initial implementation may transfer a complete bounded manifest/file set at a tool boundary; report transfer cost separately from execution. Downloads and writes are confined beneath a workspace root and reject symlinks, traversal and special files. Apply results only against the base revision; conflicting local/other-worker edits fail explicitly, never silently overwrite. Remote worktrees are caches of the same workspace, not independent persistent workspaces. Files/results must be committed centrally before a cloud lease is released. Large/binary files, deletions and partial-transfer recovery must be explicit in the protocol.

Two execution backends use that same contract:

1. **Runta on-demand machine:** acquire, wait for authenticated SSH/executor readiness, execute, renew and release. Persist allocation intent before provisioning; reconcile timeout/crash by idempotency key. A warm pool targets p95 <=100 ms from request to usable SSH; cold boot, file transfer, pool hit rate and WAN time are measured separately. Pool budget is explicit; no unapproved purchase follows from this design.
2. **User-connected machine:** an outbound connection using the workspace URI, as with Fennec's existing reverse SSH approach. Advertise platform/resources, receive explicit tool requests and return results. Offline means unavailable. Release revokes the session lease; never wipe or power down the user's machine.

Tool routing is adapter-specific: use native remote-execution support, ACP client-terminal/file operations, or explicitly registered remote MCP tools after disabling native execution tools. For an uncooperative harness, deny local execution and report the incompatible capability; do not label a blocked tool as successful or quietly run it centrally. HTTP MCP is preferable to spawning MCP tools on the center. A transport relay for an explicitly requested remote tool is not shell-command interception.

## Process architecture and sandbox

![Fenbase architecture: Control, Model calls and Workload](docs/architecture.svg)

[Static PNG fallback](docs/architecture.png). The diagram describes the target architecture, not a claim that every backend or harness is implemented.

Solid blue-gray **Control** links carry prompts into sessions and output back to clients. Dashed violet-gray **Workload** links carry explicit commands to execution machines and results back; connected devices, including mobile devices, can serve both roles. Runta VMs use the same workload contract as user-connected machines. Fine light-gray **Model calls** links carry requests and replies between sessions and model providers; OCI images and object storage support environment reuse and workspace persistence separately.

The self-contained SVG repeats two slow 20-second turns: a mobile prompt reaches a session, the session exchanges a model request/reply, dispatches a command to Linux Server (then Runta VMs on the next turn), receives its result, and streams output to both MacBook and mobile. These turns illustrate execution choices; mobile devices can also receive commands and return results over their Workload connection. Persistent workspaces are shared across sessions, so opening another session does not fetch a second copy of the same workspace. Remote execution still transfers changes at tool boundaries as described above. Agent glyphs are embedded from the existing `website/public/icons/` assets; provider names are text only. Clients use monochrome device outlines. Reduced-motion viewers retain the static architecture.

Postgres uses one main server executable (`postgres`) with a supervisor, per-connection backend processes, background processes and shared state. Client tools such as `psql` are separate binaries. Fenbase uses **one Go binary with subcommands**, consistent with this repository's Go implementation rule and root module, plus separately installed harness binaries:

```text
fenbase init / serve                 supervisor, authentication, routing, durable state
  |-- workspace + harness hosts     isolated child processes; agent loops
  `-- maintenance                   lease reconciliation and idle reclaim
fenbase connect / worker / bench    client, execution endpoint, capacity experiment
```

Connections multiplex sessions; they do not own session lifetime. Go's supervisor uses `os/exec`, not raw fork of a running Go runtime. Keep state in the supervisor and durable files, with bounded IPC to children; no shared writable memory with agents. One writer orders durable changes. A failed host affects its sessions, not another workspace. Idle reclamation checkpoints a quiescent host; attaching restores it. Do not prewarm agent loops merely to improve a connection benchmark.

**Isolation is by workspace trust boundary.** A multi-session host can share a workspace, but never combine workspaces or give a runtime access to their parent directories. This resolves the earlier conflict between native multiplexing and per-session isolation. Pin runtime versions; classify all ten harnesses as multi-session or single-session hosts from capability probes, not brand assumptions.

| Mechanism | Role |
| --- | --- |
| Mount/PID/user namespaces | Private filesystem/process view, workspace bind mount, immutable minimal runtime; no host home, Docker socket or secrets. |
| Landlock | Additional filesystem restrictions; detect required ABI and fail closed if unavailable. Inherited FDs need separate care. |
| seccomp + no_new_privs | Deny local tool execution and dangerous operations after trusted runtime bootstrap; runtime threads still need to work. No silent unsupported-platform fallback. |
| cgroup v2 / resource limits | Bound CPU, memory, PIDs, descriptors and output. Idle RSS is not a peak limit. |

Only runtime necessities are mounted read-only; mutable files live in the workspace/private harness state. Agent-visible local capabilities are file reads/writes, model calls and explicit authenticated requests for remote execution. Network access must not expose host services, other workspaces or instance metadata. Native hooks/plugins and builtin executors are denied unless the adapter has an audited remote path. If a stock harness cannot satisfy this contract, retain a visible unsupported capability and document the upstream change needed.

Escape tests cover traversal, symlink/rename races, hard links, `/proc` and inherited FDs; shell/exec/execveat, interpreter execution, hooks/MCP, ptrace, namespace changes, raw sockets and metadata endpoints; forged workspace/session IDs; revoked connections; and CPU/FD/memory/output exhaustion. Test from real harness tool calls as well as the sandbox harness. macOS attachment results do not validate Linux sandboxing.

## Data and durability

```text
$FENBASE_DATA/
  config.json                       listeners, HBA, limits; no plaintext passwords
  state.log                         append-only users/verifiers/workspaces/grants
  workspaces/<uuid>/work/            shared authoritative directory
  workspaces/<uuid>/sessions/<id>/   private harness state + append-only trajectory
  runtime/                          disposable sockets and process state
```

Use an exclusive instance lock. Durable records have a version, sequence, length/checksum and JSON payload. Sync before acknowledging a mutation or publishing an event. Recovery replays records in order, discards only an incomplete unacknowledged final record and rejects interior corruption. Corrections are new records, not edits to previous trajectory entries. Credentials and raw connection URIs never enter trajectories. Back up metadata, closed log segments and a consistent workspace snapshot; test restore. Stop accepting work when durable output cannot be written.

## Small wire protocol

Version `fenbase/1`, JSON messages over TLS WebSocket (local transport may use a protected Unix socket). Negotiate capabilities, reject incompatible major versions, accept additive optional fields and return structured errors for unsupported operations.

| Class | Operations |
| --- | --- |
| Authentication | hello, SCRAM begin/final, authenticated, ping |
| Workspace | create/list/rename/grant/revoke; scoped file read/write/list |
| Session | create/list/attach/input/output/detach/stop |
| Execution | worker attach, acquire, tool request/result, renew/release |
| Events/export | subscribe/cursor replay; bounded trajectory chunks (COPY-like) |

Envelopes carry request ID, workspace UUID, session ID, stream ID and sequence where applicable. One connection keeps multiple sessions attached (FEN-1122); changing the visible session creates no new runtime or attach handshake. Multiple observers, one input controller; approval replies are accepted once. Reconnect resumes per-session durable cursors, with at-least-once delivery and client deduplication. Fair per-stream queues, size limits and backpressure prevent a slow observer/export from blocking all sessions. Disconnect does not mean stop. Use persisted idempotency keys for mutations and allocation, not blind retry after a lost reply.

## Codex attachment: measured on Jarvis

2026-12-07 13:17–13:21 (UTC+8), Jarvis macOS 27.0.1 arm64, **Codex CLI/app-server 0.166.0**. The cloud's 0.172.0 and FEN-949's Linux measurements are different installations. Tests used a separate CODEX_HOME/work directory, a loopback deterministic Responses/SSE fixture and no production credentials or paid model calls.

Commands inspected/run: `codex --version`, `codex --help`, `codex resume --help`, `codex app-server --help`, `codex app-server daemon --help`, `codex app-server proxy --help`, `codex app-server generate-json-schema --out <scratch>/schema`, and isolated `codex app-server daemon start/stop`. Native TUI command:

```sh
CODEX_HOME=<isolated-home> codex --remote unix://<socket> --no-alt-screen -C <work> resume <thread-id>
```

| Question | Observed result |
| --- | --- |
| Can the native TUI join an app-server thread? | **Yes.** TUI sent `thread/resume` for the existing thread and rendered `FEN1130_STREAM_2_OK` emitted by another client. Typing into that TUI sent `turn/start` to the same thread. |
| Can two clients receive the same events? | **Yes.** Two independent JSON-RPC clients plus the native TUI received identical thread/turn IDs in `item/agentMessage/delta` and `turn/completed`. Both protocol clients also saw the turn started by the TUI. Disconnecting the creator left the thread loaded for the other client. |
| How does the daemon share sessions? | One managed daemon exposes a control socket; each client initializes its own connection and resumes/subscribes to the thread. Unix sockets carry **WebSocket frames**, not JSONL; stdio is JSONL. `proxy --sock` is advertised as the stdio bridge. |
| Which remote options exist? | `--remote` accepts ws/wss/unix; `app-server --listen` advertises stdio/unix/ws/off and WebSocket token authentication. Unix WebSocket attachment was exercised; external TCP/TLS deployment was not. |
| Any caveats? | Resuming a newly created thread before its first persisted turn returned `no rollout found`; retry after the real first turn succeeded. TUI also created temporary title-generation threads. A narrowly scoped bridge must account for these, configuration/skills queries and input arbitration; exposing the daemon wholesale is not workspace authorization. |

Thus Fenbase need not allocate a second Codex runtime merely to display a TUI. Use a version-pinned, authorized Codex-compatible endpoint or Fenbase's own protocol UI; keep native daemon APIs private. A per-session native TUI/PTY is a fallback for unsupported provider versions, with its full memory cost, not a reason to weaken the execution policy. These probes establish transport/session behavior, not real-model correctness, production throughput or sandbox safety.

## Harness coverage and measurements

All ten Menubar entries are in scope. Initial installed-version help probes (cloud unless marked Jarvis) establish the following starting points; a launch/turn/tool-routing test must promote each from advertised to verified support:

| Harness | Installed probe | Host candidate / attachment evidence |
| --- | --- | --- |
| Codex Desktop (ChatGPT) | Shared Codex backend; Jarvis 0.166.0 | Multi-session app-server; Desktop is a client, not a Linux GUI to run centrally. Native TUI tested above; Desktop UI itself not driven. |
| Codex CLI | Cloud 0.172.0; Jarvis 0.166.0 | Multi-session app-server; remote TUI and simultaneous subscribers verified on Jarvis. |
| Claude Code | Cloud 2.1.337; Jarvis 2.1.323 | Single-session persistent stream-json host. `--background`/`attach` advertised on Jarvis; not evidence of arbitrary SDK multi-client attachment. |
| Antigravity CLI | Cloud 1.5.25; absent on Jarvis | Multi-session ACP candidate (FEN-949 verified 1.5.24); remote-control is not proof of native ACP TUI attachment. |
| Pi | Cloud 1.6.1; Jarvis 1.4.0 | SDK multi-session candidate; RPC CLI is single-session. Resume from a file is not live attach. Cloud supports MCP and builtin-tool allowlists. |
| Kimi Code | Probe pending result table | ACP/server candidate; verify multiple session IDs and client terminal routing. |
| ZCode | 0.18.0 | App-server candidate; `--attach` means a prompt file, not TUI attachment. |
| OpenCode | 2.4.2 | Shared server candidate; `--server` and serve/ACP advertised. |
| Grok Build | 1.0.92 | Headless JSON single-session candidate; verify server capability separately. |
| Cursor CLI | 2026.11.22-e9042b2 | Headless stream-json single-session candidate; verify ACP/remote capabilities separately. |

FEN-949's five-minute idle RSS was Claude ~167, Codex ~164, Pi ~92 and agy ~245 MiB; extra short sessions in shared hosts cost ~3–5 MiB. These are historical pinned-version measurements, not a capacity result for the new server.

The reproducible benchmark must run each harness separately, sweep session counts and report actual live/ready sessions, RSS/PSS and descendants, CPU, FD count, disk I/O, startup/turn latency and the stopping resource. Record host/kernel/runtime/config/model, resource envelope, warm/cold state and failures. Distinguish authenticated active-turn capacity from no-inference idle capacity; a configured cap is a lower bound, not the machine's proven maximum. Use isolated accounts/fixtures, never production sessions, and run heavy sweeps through build admission.

## Implementation order

1. Push this updated design; continue immediately under the owner's implementation authorization.
2. Users, named workspaces/UUID paths/grants, SCRAM/HBA, append-only state, shared file access and protocol clients.
3. Execution endpoint, workspace transfer/conflict handling and durable tool results; cloud lease integration.
4. Harness hosts and enforced central execution restrictions; probe every advertised adapter and report incompatibilities explicitly.
5. Reproducible capacity/resource and escape/recovery benchmarks; publish measured results and outstanding provider constraints.

## References

- PostgreSQL architecture: `https://www.postgresql.org/docs/current/tutorial-arch.html`; database management and authentication: `https://www.postgresql.org/docs/current/managing-databases.html`, `https://www.postgresql.org/docs/current/auth-password.html`.
- SCRAM-SHA-256: RFC 7677 / RFC 5802. Linux: `https://docs.kernel.org/userspace-api/landlock.html`, `https://docs.kernel.org/userspace-api/seccomp_filter.html`.
- Codex app server: `https://developers.openai.com/codex/app-server/`; installed help, generated schemas and the isolated Jarvis probes above take precedence for version-specific claims.
- Repository: `AGENTS.md`, `go.mod`, `scripts/bench/agent-idle/`; FEN-949, FEN-951, FEN-773, FEN-1122; FEN-1130 owner updates through #5317.
