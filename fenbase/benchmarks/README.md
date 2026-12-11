# FEN-1130 measurements

Measured 2026-12-07, all times **UTC+8**. Every harness used an isolated home,
dummy authentication and localhost model fixtures. No real-provider login or
paid inference. Desktop refers to its Codex backend; its GUI was not driven.

## Capacity

The actual Fenbase API sweep is retained in `server-capacity.jsonl.gz`. Unlike
the native-host comparisons below, it includes the live Fenbase supervisor,
mock provider, MCP setup, private network helpers and native children. Each
session completes a turn before the next is allocated; every session remains
hosted. This is the primary v1 measurement. CPU and I/O subtract the parent
process baseline at the start of each harness run.

| Harness | Fenbase sessions within 1 GiB total process-tree PSS |
| --- | ---: |
| Codex Desktop backend | 32 |
| Codex CLI | 32 |
| Claude Code | 7 |
| agy | 7 |
| Pi | 12 |
| Kimi | 2 |
| ZCode | 2 |
| OpenCode | 4 |
| Grok | 35 |
| Cursor | 5 |

This sweep started at 15:11:16 (UTC+8); the last harness started at 15:12:04.
All ten reached the memory budget; the first sample over it is retained but
excluded from these counts. This tests the installed native runtimes through
Fenbase, not substituted mock agents. It still does not measure all available
machine RAM or simultaneous inference load.

Linux x86_64, kernel 6.12.8, AMD EPYC-v4, host-reported MemTotal 16,386,712 KiB.
Client and destination are the same cloud host (`runta`); physical location,
carrier and Runta region/zone are unknown. The experiment budget is **1 GiB
process-tree PSS**, not all host RAM. Fresh private homes, warm installed binaries,
local mock response, 50 ms settling between allocations. Each retained session
receives one sequential completed mock turn; this is not simultaneous active
inference throughput. CPU ticks use Linux USER_HZ=100. Sampled RSS/PSS are not
peak high-water memory; surviving descendants are counted, exited helpers are
not. In the native-host comparison below, the benchmark process, model server
and Fenbase supervisor are excluded; the primary API sweep above includes them.

| Harness / installed version | Native shared-host sessions within budget | Independent-host sessions within budget | Shared-host stopping condition |
| --- | ---: | ---: | --- |
| Codex Desktop backend 0.172.0 | 1,484 | 35 | PSS exceeds budget at 1,485 |
| Codex CLI 0.172.0 | 1,480 | 35 | PSS exceeds budget at 1,481 |
| Claude Code 2.1.337 | 8 | 8 | Single-session stream-json; next host exceeds budget |
| agy 1.5.25 | 828 | 8 | PSS exceeds budget at 829 |
| Pi 1.6.1 | 13 | 12 | Single-session RPC; next host exceeds budget |
| Kimi 2.8.0 | 155 | 2 | PSS exceeds budget at 156 |
| ZCode 0.18.0 | 16 | 2 | Session 17 returns `runtimeNotReady`; runtime limit, not memory |
| OpenCode 2.4.2 | >=2,048 | 4 | Experiment cap, ~394 MiB PSS; maximum not reached |
| Grok 1.0.92 (b06756fd6256) | 338 | 36 | PSS exceeds budget at 339 |
| Cursor 2026.11.22-e9042b2 | >=2,048 | 6 | Experiment cap, ~993 MiB PSS; maximum not reached |

The native shared-host column measures native thread/session objects, not proof
that every runtime keeps a full hot loop resident indefinitely. Fenbase v1 uses
the **independent-host shape**. Neither column is the maximum of the entire
16 GiB shared machine; do not multiply these counts into an unsupported claim.
Pi's two runs differ because GC and sample timing differ; no five-minute idle
stabilization was applied here. FEN-949's SDK/idle measurements use a different
workload and are not interchangeable with this table.

Memory was the configured stop for seven multi/single-host cases. ZCode reached
a native runtime readiness limit first. No CPU or FD exhaustion was observed:
shared-host terminal samples range from 35 to 3,042 FDs; recorded CPU totals
range from 2.58 to 69.42 seconds. Native disk writes range from 0.11 MiB to
~1.41 GiB; these are cumulative process I/O counters, not disk throughput or an
I/O saturation proof. OpenCode/Cursor stopped at the chosen session cap. Raw
samples retain every allocation and the first over-budget sample; table counts
exclude that sample. Restart/revisit every old thread and concurrent turn-load
tests are separate experiments, not implied by successful sequential creation.

Shared-host runs started 14:31:43–14:42:02; independent-host runs started
14:46:38–14:47:25. OpenCode initially returned HTTP 503 while its native server
was becoming ready; the original failure is retained. A bounded retry of that
explicit unavailable response fixed readiness; its 14:50:27 retry measured four
hosts within budget (five exceeds it).

## Agent machines over plain ssh (FEN-1235)

2026-12-08 (UTC+8), cloud computer `runta` (Linux 6.12.8 x86_64), mock model
provider, no real-provider login. `agent-machines.jsonl` records **10/10**
passing runs of the scripted agent turn through the actual Fenbase server, the
central sandbox and the installed harness, using only the harness's own tools:

1. write `native-proof.txt` with its write tool (Claude/Kimi/ZCode `Write`,
   agy `write_file`, Pi/OpenCode/Grok `write`, Cursor `write_args`; Codex
   CLI/Desktop have no separate write tool and write with their shell,
   `exec_command`);
2. run `python3 -V` in its shell tool: it must come back with exit 127 and
   Fenbase's guidance (`fenbase: python3: not available on this central
   machine …`);
3. run `fenbase machine ls && ssh bench-machine '…'` in its shell tool.

Shell tools used: Claude/ZCode `Bash`, Pi/OpenCode `bash`, Kimi `Shell`, Codex
`exec_command`, agy `run_command` (in a PTY), Grok `run_terminal_command`,
Cursor `shell_args`. The machine is the in-process SSH server in
`fenbase/sshmachine`, registered as an `ssh_hosts` connected machine; the bench
checks the file landed in the workspace, the guidance reached the model, the
SSH command's file exists on the machine and not in the workspace, and the
ssh output reached the model.

`agent-machines-runta.jsonl` is one Claude Code run against the **Integration**
test account with a real Runta cloud computer, the shell command being
`fenbase machine new m1 && ssh m1 '…'; fenbase machine rm m1`: ready after
15 s, `ssh m1` (through Fenbase to `ssh.runta.xyz`, falling back to Runta's
HTTPS tunnel because this cloud computer's egress does not pass port 22)
returned `FENBASE_SSH_OUTPUT / Linux 6.12.8 x86_64 / runta`, and `rm` deleted
the runtime (`GET` 404 afterwards, no `fenbase-*` runtime left on the account).
One sample, not a latency distribution.

```sh
FENBASE_BENCH_TOOLS=1 go run ./fenbase/cmd/bench --harness all --server-smoke
FENBASE_BENCH_TOOLS=1 FENBASE_BENCH_MACHINE_PROVIDER=runta \
  FENBASE_BENCH_RUNTA_ENDPOINT=https://api.runta.xyz FENBASE_BENCH_RUNTA_TOKEN=<test-account token> \
  go run ./fenbase/cmd/bench --harness claude --server-smoke
```

`remote-tools.jsonl` below is the superseded FEN-1130 route (`remote_exec`).

## End-to-end tools and sandbox

`remote-tools.jsonl` records **10/10 successful** Fenbase SCRAM authentication,
global workspace creation, session attach/start/input, native mock-model call,
HTTP MCP tool invocation, independent worker execution, and SHA-256-checked
file return. The model requests `/bin/sh -c 'printf ... > remote-proof.txt'`;
the host is exec-confined, and the file is verified in the authoritative central
workspace after the worker result. Cursor uses its actual HTTP/2 protobuf MCP
execution path; Grok calls its deferred MCP `use_tool`; no synthetic ACP process
stands in for an installed harness.

The ten already-connected local lease allocations took **0.473–4.426 ms**
(one sample per harness). These do not include a VM boot, SSH handshake, WAN,
or initial workspace transfer. Cloud warm-pool p95 <=100 ms remains a target.

Focused tests cover SCRAM proof/replay, global names/grants/revocation, URI
default/explicit/IPv6 ports, traversal/symlinks, incomplete-tail recovery,
real WebSocket worker file execution, cloud-budget admission, HBA rule order,
namespace-private files, second-exec denial and direct network allowlisting.
Linux required namespaces/seccomp passed; Landlock is unavailable on this
kernel, so it is not claimed as tested. A comprehensive kernel escape audit,
per-host cgroups, power-loss testing and live paid Runta provisioning remain
outside these results.

## Reproduce

From repository root, with the versions above installed and available on PATH:

```sh
fennec-terminal build-exec --platform linux -- go run ./fenbase/cmd/bench \
  --harness all --max-sessions 64 --budget-mib 1024 --server-capacity
fennec-terminal build-exec --platform linux -- go run ./fenbase/cmd/bench \
  --harness all --max-sessions 2048 --budget-mib 1024 --settle 50ms --turns --sandbox
fennec-terminal build-exec --platform linux -- go run ./fenbase/cmd/bench \
  --harness all --max-sessions 64 --budget-mib 1024 --settle 50ms --turns --sandbox --per-session
fennec-terminal build-exec --platform linux -- env FENBASE_BENCH_TOOLS=1 \
  go run ./fenbase/cmd/bench --harness all --server-smoke
fennec-terminal build-exec --platform linux -- env FENBASE_SANDBOX_TEST=1 \
  go test ./fenbase/...
```

`--harness` accepts one ID or a comma-separated set. `--profiles FILE` writes all
native mock configurations and keeps the local model fixture running for manual
server use. Setup includes Kimi custom provider config, Grok Responses config,
Cursor dummy JWT plus protobuf model endpoints, agy gateway variables, Pi custom
models, and ZCode provider/model/thought-level configuration. No device login is
required. Early native-shared raw records incorrectly retain the old `scope`
label "no-inference initialized idle hosts"; they were run with `--turns
--sandbox`, as evidenced by `completed_turns` and mock request counts. The
reporting code is corrected; original raw artifacts are deliberately unchanged.

## Jarvis native TUI attachment

Jarvis macOS 27.0.1 arm64, Codex 0.166.0, 13:17–13:21. Private CODEX_HOME,
loopback mock Responses SSE; version/help/schema and daemon start/stop inspected.
Two JSON-RPC clients and native `codex --remote unix://... resume THREAD` shared
one persisted thread. Both clients received the same thread/turn events; TUI
rendered `FEN1130_STREAM_2_OK`, sent a new turn on that thread, and another
subscriber remained live after client A disconnected. `jarvis-attach.txt`
retains the explicit probe markers; `jarvis-attach.log.gz` preserves the isolated
RPC/TUI trace with matching thread and turn IDs. No external TCP/TLS or Desktop GUI claim.

`cmd/attach-probe` is the isolated Go reproduction of that experiment, with
machine-specific paths replaced by a fresh temporary root and PATH lookup.
Run on the worker with its pinned Codex installation; it uses a native PTY and
a private WebSocket-over-Unix daemon, then stops only that daemon. This native
protocol is separate from Fenbase's authenticated `/v1` API. A new thread must
have its first persisted turn before native `thread/resume` can find its rollout.

Other native TUI attachment is **not proven** by protocol tests: Claude advertises
background attach, Pi file resume is not live attach, ZCode `--attach` takes a
prompt file, and OpenCode advertises a server connection. agy/Kimi/Grok/Cursor
ACP hosting does not establish TUI interoperability. Use the Fenbase JSON client
for those runtimes until a version-specific live attach test proves otherwise.

## Artifacts

Gzip files preserve the original JSONL, including failures and all sample counts.
Checksums are in `SHA256SUMS`; all endpoint/user credentials in fixtures are
disposable dummy values. Paths in raw commands identify the installed runtime,
not a portable installation recipe. Main revision at initial report assembly
was `1ccbc0d945df60a58600aef7f60d5d5e0b95726a`; the implementation/probe sources
are committed alongside this report. No measurements claim production-model
correctness, GUI behavior, WAN throughput or full-machine maximum capacity.
