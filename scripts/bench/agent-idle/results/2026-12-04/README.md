# FEN-949: agent CLI startup and idle memory

This experiment measures installed agent processes on the shared Linux cloud
computer. It does not change product code or implement the proposed filesystem
sandbox, VM allocation, SSH setup, or remote execution architecture.

## Main findings

All four agents can retain a successfully replied, idle session below the
300 MB decimal target (286.1 MiB) in the measured headless configurations,
without swap. This is a short-message idle result, not a peak-memory cap.
The original TUI baseline exceeds that target in RSS for Codex when its separate
app-server is counted. PSS is lower because it apportions shared executable pages.

| Agent | Original TUI baseline RSS/PSS MiB | Persistent headless RSS/PSS MiB | Headless input-ready seconds |
|---|---:|---:|---:|
| Claude Code 2.1.332 | 237.2 / 234.7 | 191.2 / 188.8 | 0.172 |
| Codex 0.172.0 | 329.7 / 271.0 | 163.6 / 91.4 | 0.103 |
| Pi 1.6.1 | 113.2 / 109.8 | 92.0 / 89.0 | 0.164 |
| agy 1.5.24 | 264.0 / 197.1 | 244.8 / 159.8 | 2.141 |

These are three-trial medians at five minutes after a completed reply. The
original TUI baseline waits five minutes untouched before that reply. Use the
additional immediate-prompt `control` rows in the detailed table for the closer
startup-age-matched lever comparison. Headless readiness includes its required
protocol handshake and session initialization; agy ACP has a higher startup
cost than its TUI in this experiment.

Claude's combined persistent headless, `--bare`, strict MCP and nonessential
traffic/updater controls reach **166.9 / 164.5 MiB RSS/PSS** without swap, with
0.143-second input readiness. This combination is measured separately and is
not attributed to a single toggle. It reduces the observed original TUI RSS by
70.3 MiB. The independent headless result, independent nonessential result,
matched controls, and additional five-process lean cohort remain separate rows.

Five concurrent Claude sessions with that combined configuration average
**159.7 / 111.1 MiB RSS/PSS per session**, with no swapped pages. This is one
five-session cohort. Its PSS includes executable-page sharing; the difference
from the single-session result cannot all be called a reduction in private heap.
The ordinary five-TUI-session cohort averages 238.6 / 155.6 MiB per session.

The main savings come from avoiding the interactive path, removing Codex's
extra frontend/backend process topology, and sharing executable pages. Small
allocator settings are not a universal solution: native Claude is Bun, Codex
is musl, agy owns a Go heap, and Pi's lite/jitless configurations break requests.
Reclaim can lower resident memory further but leaves pages in swap; the report
includes the completed wake reply and page faults, rather than calling those
bytes eliminated.

Within one persistent process, five short idle sessions consume 182.2 / 109.8
MiB RSS/PSS in Codex app-server, 255.3 / 170.2 in agy ACP, and 134.3 / 130.6 in
the separate Pi SDK fixture. The paired median increment per additional session
is respectively **4.6 / 4.5**, **2.8 / 2.7**, and **3.5 / 3.5 MiB RSS/PSS**.
All nine trials successfully return to the first session after the five-session
checkpoint. These are retained short conversations under the server/SDK's own
residency policy, not five independent process sandboxes or concurrent inference
loads. Claude's tested SDK transport spawns CLI subprocesses; no unsupported
shared-CLI-heap number is claimed.

Numerical results and per-condition timing are in [tables.md](tables.md).
Complete sanitized process snapshots, launch arguments, environment overrides,
timing boundaries and UTC timestamps are in [raw.json](raw.json). The collector
and reproduction instructions are [two directories above](../../README.md).

## Environment and provenance

Measurement window: **2026-12-05 02:18:53–05:38:55 (UTC+8)**. The result directory
uses the corresponding UTC start date; raw machine timestamps are UTC. The final
dataset contains **136 records, 390 process-tree snapshots and 42 agent/condition
groups**, including six untouched-only lite/jitless compatibility records.
All other formal conditions completed their requested replies. Checkpoint
one-minute host load ranged from 0.04 to 3.62; recorded available RAM ranged from
5,581.0 to 11,331.2 MiB. No ordinary, non-reclaimed snapshot had swapped pages.

The client and measured processes ran on the same Ubuntu 24.04 LTS x86_64 KVM
cloud machine, kernel 6.12.8, with eight AMD EPYC-v4 vCPUs and 16,386,712 KiB of
physical memory (16,002.6 MiB). There was an existing 4 GiB disk swap file at
`/var/lib/fennec/swapfile`; zswap was disabled and zram0 had zero configured size.
Cloud provider, region and zone were not independently verified. This was a
shared working host, not a dedicated unloaded machine; every memory snapshot
includes its load average. Other agent sessions, gateway and browser workloads
continued running.

The measurement boundary is process creation to input-ready for startup, then
30 and 300 seconds after readiness or the completed reply for memory. These are
fresh processes with normal warm OS caches, installed binaries, existing login,
and an already-trusted empty directory `/tmp/fen949/work`. No cache flush, first
installation or login time is included. TUI readiness and protocol initialization
are distinct boundaries; the exact matches and commands are recorded in JSON.

Claude, Codex and Pi used the existing Magpie loopback gateway at
`127.0.0.1:3425`; the model service location and network route beyond that gateway
were not verified. agy used its configured service; the model backend location
was not verified. Reply latency therefore includes model and network service
time, not just local runtime CPU. The test prompt asks for one word, `READY`,
without tools. It is absent from the literal prompt to avoid matching input echo.

| Agent | Pinned version / runtime | Model |
|---|---|---|
| Claude Code | 2.1.332, native Bun executable | `claude/claude-opus-5-5[1m]` |
| Codex | 0.172.0, native Rust/musl executable behind launcher | `codex/gpt-6-astra`, low |
| Pi | 1.6.1, Node v22.22.0 | Magpie `codex/gpt-6.1-sol` |
| agy | 1.5.24, Go runtime | Gemini 4 Neon (Medium) |

The installed default Claude updater subsequently installed 2.1.336; every
formal Claude launch still used the copied 2.1.332 executable. SHA-256 identities:

```text
Claude executable a2df1f41bb00250992926420d0063f89b127cb81abdd284dbefb80c50ff1d026
Codex native      ad83b94c093f0cdd8176a6bc8005a461bdf23a759863e157d40f562b8a9d664d
Pi cli.js         e79626f2dd6f94aa45d30f3fa63cd84319a6eefcd150b353cfaf274366926774
Pi cli-runtime.js 0a95531f552d2bed286a8731517bd05b4c3d0c85849b089f21bb7508e09d7c1d
Pi SDK index.js   4569157e6038be9840fa514db4b00a27fd0be9e3622cc7b49a281de6c027d7ff
Node executable   1bec56ef7cfa9a76f3e0b7c0a87f220eb73f23102b9c0b4c7529a3f7c3ce7c31
agy executable    4ac9bb6eb4814e0e9ecaa24b0b053214274cf17913e0395b288ed787f7fb29b9
```

All four `mcp list` checks found no configured MCP servers. Baseline means the
installed configuration with MCP support available but no connected MCP child;
it is not an MCP-heavy deployment. No idle rg or MCP child was observed at the
baseline checkpoints. Shared gateways and OS services are outside each session
tree and need their own central-machine budget.
In particular, FEN-747 previously identified Magpie-owned cached Claude helper
processes on this host. They belong to the shared model service, not to each
measured CLI's descendant tree. These results do not establish the total host
cost of serving another session through that gateway or the machine's safe
maximum concurrency.

## Experimental design

Baseline and optimization conditions use three fresh launches, sequentially for
each agent, with medians computed independently per metric. Different agent
families run in parallel. Five-session measurements are one cohort per agent;
the table reports the mean across five simultaneously alive sessions, not three
independent cohorts. A barrier preserves all five processes through the last
snapshot. Each session has its own idle clock.

The Pi SDK fixture is an explicit concurrency exception: its three trials run
sequentially on a byte-identical copied Node executable while Pi CLI experiments
continue. The distinct inode prevents sharing the main executable pages between
those two experiment families; ordinary shared libraries can still be shared.
Interpret its paired one-to-five-session increment within that fixture, rather
than attributing its absolute PSS difference from the CLI to SDK mode alone.

The ordinary baseline waits five minutes untouched and then five minutes after
reply. Independent conditions submit the message immediately after readiness
and wait five minutes after completion. Reclaim and multiplex experiments have
two separate five-minute observation periods. Exploratory runs, short protocol
pilots and failed launches are excluded from formal medians. Some short reclaim
pilots overlapped the first combined-optimization 30-second snapshots; the
published optimization comparison uses its unaffected 300-second snapshots.

Startup/reply CPU counters were added during the baseline series, and reply wall
timing was absent from the first baseline trial. The timing table explicitly
reports the available sample count instead of treating missing values as zero.
All memory medians have three full trials. Early baseline source records did not
record `Finished` (a zero timestamp in normalized `raw.json`) or some newer
optional diagnostic fields; their collectors completed normally and all four
required checkpoints are present.
CPU values use process counters at the measurement boundaries, including live
descendants. They are not lifetime CPU accounting for short-lived children that
exit between those reads. The prompt invokes no tools; network/model variability
and the small sample count limit claims about response-time regressions.
Three additional `control` trials per agent use the ordinary TUI configuration,
submit the prompt immediately after readiness, and record startup/reply wall and
CPU time plus 30/300-second memory. Use these matched controls for the independent
lever comparisons: the original baseline first waits five minutes untouched,
whereas these controls and the lever runs submit immediately. This avoids
confounding startup age with the changed configuration. Controls run after that
agent's other single-session experiments without overlapping the same binary.

RSS and PSS are summed over the tracked process tree, including detached daemons
identified by inherited launch markers. RSS double-counts mapped shared pages;
PSS apportions them among all mapping processes, including unrelated sessions on
the host. The cohort RSS-minus-PSS difference is not exclusively sharing within
the five sessions. Changing host activity can move PSS without changing an
agent's allocations. Private and anonymous/file PSS fields are retained to help
interpret this. Measurements of a small prompt do not bound long-context or
tool-heavy peak memory, or establish a leak from 30-to-300-second growth alone.

The pinned Claude copy has its own inode, so it shares its executable pages with
the measured five-copy cohort but not with separately installed Claude binaries.
Installed Codex/agy binaries can share pages with existing operator sessions.
Cross-agent PSS is therefore the observed apportioned footprint on this host,
not a controlled comparison with all unrelated processes removed. RSS and the
explicit five-session cohort make that limitation visible.

The target **300 MB decimal is 286.1 MiB**. Tables use MiB throughout. A PSS below
that threshold is an apportioned resident footprint, not a hard per-session
memory reservation or a guarantee under every sharing pattern.

## Reduction levers and applicability

| Condition | Change relative to its control |
|---|---|
| `headless` | Persistent Claude stream-json, Codex app-server, Pi RPC or agy ACP instead of TUI |
| Claude `nonessential` | `--strict-mcp-config`, `DISABLE_AUTOUPDATER=1`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` |
| Codex `nonessential` | `check_for_update_on_startup=false`, `analytics.enabled=false`; default daemon retained |
| Pi `nonessential` | `--no-mcp --offline`; required provider extension retained |
| agy `nonessential` | ACP `--disable-telemetry`; compare to ACP headless, not TUI |
| `malloc` | Only `MALLOC_ARENA_MAX=2` added to ordinary TUI |
| Pi `v8heap` | Only V8 old-space 128 MiB / semi-space 2 MiB limits |
| Pi `lite` / `jitless` | Node runtime flag, untouched only because requests fail |
| Claude `smol-attempt` | Only `BUN_OPTIONS=--smol`; runtime application unverified |
| Codex `daemonoff` | Only `--disable daemon_auto_start`; TUI retained |
| `reclaim64` | Own cgroup with `memory.high=64 MiB`, explicit `memory.reclaim=1 GiB`, existing disk swap |
| `multiplex` | Five logical sessions inside one Codex app-server or agy ACP process |
| Pi `sdk-multiplex` | Five retained AgentSession objects inside one Node SDK fixture |
| Claude `headless-bare` | Combined headless + bare + strict MCP + no updater/nonessential traffic; not an independent attribution row |

The `opt` rows are a **combined** configuration and must not be attributed to one
lever: Claude also adds `--bare`; Codex combines daemon-off with no updater and
analytics; Pi combines heap limits with no MCP/skills/prompt templates/context
files and offline startup; agy sets `GOGC=50 GOMEMLIMIT=192MiB`. The independent
lever rows are the attribution experiments. No MCP-heavy control was invented;
therefore these results cannot quantify the benefit of removing an actual MCP
server fleet.

Codex's nonessential flags are written into each trial's private `config.toml`,
not passed with `-c`. In 0.172.0, ordinary command-line configuration overrides
exclude implicit daemon reuse and silently select an embedded app-server. An
initial `-c` attempt was discarded because its lower memory combined two changes.
The corrected formal condition preserves the daemon topology, while `daemonoff`
measures removing that process explicitly. The user's original config is never
modified (its mtime predates the experiment); subsequent collectors record its
SHA-256 to detect source configuration drift.

An additional Claude `sharedlean` cohort runs five independent copies of the
combined headless/bare configuration, waits five minutes after each reply, and
keeps all five alive until every snapshot finishes. It reports a mean per
session, not a three-cohort median, and must not be confused with the independent
headless or nonessential experiments.

Node/V8 heap flags apply to Pi, not native Claude/Bun, Codex or agy. `--lite-mode`
is rejected inside `NODE_OPTIONS`, so its final launch passes the flag directly
to Node. Both lite and jitless disable WebAssembly in this Node build, and Pi's
HTTP parser then fails with `ERR_WEBASSEMBLY_NOT_SUPPORTED`, including its
automatic retries. Their five-minute numbers describe an untouched unusable
configuration, **not successful post-response idle**. No response CPU/latency
tradeoff can be reported for a request that cannot complete.

A separate `v8.getHeapStatistics()` probe on the same Node executable confirms
that the old-space/semi-space options change `heap_size_limit` from 4144 MiB to
134 MiB. This validates the flag interpretation; it is a heap capacity limit,
not Pi's measured live heap or a promise to release that much resident memory.

`MALLOC_ARENA_MAX` is a glibc allocator setting, not a universal memory cap.
Codex is a musl binary and agy manages its Go heap; a numerical fluctuation under
that variable does not prove their heap allocator obeys it. Likewise, the pinned
Claude executable silently accepts even an invalid `BUN_OPTIONS` value during
`--version`. The smol attempt is reported as an experiment, not a verified
activation or a supported tuning recommendation.

Headless mode removes the interactive runtime path, but these measurements do
not prove that every bundled UI module or code page is absent. Codex's default
TUI includes a separate app-server; counting only its frontend misses a major
part of its idle footprint.
On this installation, the frontend and daemon executables have the same SHA-256
but different inodes (`65025:262252` and `65025:411734`). Their file-backed pages
are separate copies; the five-session cohort shares each path across its own
five users. This is part of the observed two-process cost, not evidence that
every Codex distribution must have the same footprint.

## Reclaim, sharing and multiple sessions

Reclaim observations include both process RSS/PSS and cgroup charged memory.
The first memory column is the five-minute idle state after the first reply;
an additional awake control turn occurs before reclaim. Thus the difference is
not a pure page-out delta at identical conversation/GC state. The reclaimed
five-minute resident footprint, swap and wake behavior are the measured outcomes.
The low limit is lifted before the wake request. `memory.high` is a pressure
threshold, not an RSS ceiling; file pages charged elsewhere can stay resident.
An EAGAIN result from the 1 GiB request means incomplete reclaim, not zero work.
Swapped pages still occupy backing storage and remain part of the session's
memory commitment. Wake wall time includes a model reply; major faults and
process CPU help separate page-in activity from network variability. The control
and wake turns have sequential conversation context and are not identical
cache-state requests. No zram claim is made: this experiment used existing disk
swap and did not alter host-wide swap configuration.

Control/wake wall timing begins with the first input byte, including the TUI's
fixed 300 ms input-to-Enter delay, so paging during text entry is not excluded
from the observation window. Both control and wake use that same delay; local
wake stalls shorter than it can overlap input entry and cannot be isolated from
these total-response times. Ordinary first-reply timing starts at Enter (or the
protocol prompt). Compare wake with its paired control, not with the first-reply
column, and do not interpret a network-dominated total as a pure page-in latency.

Reclaim collectors were detached from the controlling workload so the
host scheduler would not move them back to the parent group. Codex additionally
used a byte-identical copied native binary at `/tmp/fen949/codex`. This changes
sharing with unrelated installed instances; compare its own pre/post readings,
not its absolute PSS with the normal installed-binary baseline. Membership was
checked before reclaim and at every reclaimed sample. No unrelated processes or
machine-wide scheduler settings were modified.

Codex and agy multiplexing uses separate protocol session IDs, sends one reply
in each, holds all five for five minutes, and then successfully addresses the
first session again. The incremental value is a paired estimate for these short
idle contexts, not the cost of five simultaneous generations or isolated users.
One process creates a shared failure domain; this is a measurement observation,
not a product architecture change.
The server controls internal context residency and caching. Successful addressing
of five session IDs does not prove five separate heaps stay resident; the table
measures that server's actual idle retention policy.

The tested Claude stream-json interface handles one active conversation per CLI
transport. The official Python Agent SDK transport starts a CLI subprocess with
`anyio.open_process`; putting multiple SDK clients in one application process
does not by itself share the underlying CLI heap. No shared-CLI-heap memory
number is assigned to Claude SDK hosting.

Pi RPC's `new_session` switches the active session on that transport, but Pi
1.6.1's SDK separately supports multiple retained `AgentSession` objects. The
Go collector invokes the installed SDK from a Node REPL, retains five objects
with separate in-memory session managers, sends a real prompt to each, and
returns to the first object after the five-minute checkpoint. Node REPL overhead
is included. The default SDK resource loader does not automatically load the
CLI's builtin codemode/tool_search/MCP extensions. This is therefore a distinct
SDK fixture, not a pure CLI mode toggle or a claim of equivalent extensions.
The SDK API was checked against the installed package's `docs/sdk.md` and
`dist/index.js`; the measured module and runtime hashes are recorded above.

## Claude allocation interpretation

The pinned executable has a Bun ELF note. `--inspect` is rejected as an unknown
CLI option, and inspector environment attempts did not expose usable heap stats.
The report therefore uses observed `/proc/PID/smaps` mapping categories. The
large anonymous writable region contains an unknown mixture of JS heap, native
runtime data and possible wasm memory. File-backed executable data includes
embedded runtime/application data; it is not all JS heap. Anonymous executable
pages can include JIT or wasm code. Exact JS live/committed heap and separate wasm
allocations were **not measured**, and cannot be inferred from smaps_rollup.

## Sources checked

- Installed CLI `--help`, ACP help, Pi RPC documentation and local Codex protocol.
- [Codex 0.172.0 daemon config exclusions](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/tui/src/daemon_startup.rs), `config_exclusion`.
- Linux `/proc`, cgroup v2 memory interfaces, ELF sections and runtime output.
- [Kernel cgroup v2 reference](https://docs.kernel.org/admin-guide/cgroup-v2.html) and [proc/smaps reference](https://www.kernel.org/doc/html/latest/filesystems/proc.html).
- [Claude Agent SDK subprocess transport](https://github.com/anthropics/claude-agent-sdk-python/blob/main/src/claude_agent_sdk/_internal/transport/subprocess_cli.py), fetched during measurement; its current source is explanatory, not a pinned measured SDK release.
- [Bun standalone startup](https://github.com/oven-sh/bun/blob/main/src/runtime/cli/mod.rs) and [argument handling](https://github.com/oven-sh/bun/blob/main/src/runtime/cli/Arguments.rs), explanatory current source only; support in the embedded runtime was not inferred from current upstream support.
