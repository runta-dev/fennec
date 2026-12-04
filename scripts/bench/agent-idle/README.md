# Agent CLI startup and idle memory

Linux-only PTY and persistent-protocol benchmark for FEN-949. It runs actual CLIs, sends one
short message, keeps stdin open after the reply, and reads every owned process's
`/proc/PID/smaps_rollup`. It does not benchmark an already-exited print command.
No Fennec product code is involved.

## Run

From the repository root:

```sh
go build -o /tmp/agent-idle ./scripts/bench/agent-idle
/tmp/agent-idle -config launch.json -out /tmp/measurements/base-pi-1
```

Example `launch.json` for the installed Pi 1.6.1:

```json
{
  "Agent": "pi",
  "Variant": "baseline",
  "Command": ["pi"],
  "Directory": "/tmp/empty-benchmark-workspace",
  "Env": [],
  "Ready": "Press ctrl",
  "Reply": "READY",
  "Done": "↓",
  "Prompt": "Reply with the uppercase English word for ready. Do not use tools."
}
```

Create and trust the empty workspace first. Complete authentication and any
first-install notices outside the timed run. Use installed, pinned executable
paths; record `--version` and SHA-256 before and after the experiment. In
particular, an agent's updater can change the executable used by its next launch.
Do not put credentials in `Command` or `Env`: those fields are included in JSON.
Existing local authentication files remain local.

To reproduce a published condition, extract its recorded configuration, adjust
the executable/workspace paths for the local installation, and keep the pinned
version and model unchanged. For example:

```sh
jq '.[] | select(.Path == "lever-headless-claude-1-1.json") | .Config' \
  scripts/bench/agent-idle/results/2026-12-04/raw.json > launch.json
for trial in 1 2 3; do
  /tmp/agent-idle -config launch.json -only reply \
    -out "/tmp/measurements/lever-headless-claude-$trial"
done
```

The default run takes approximately ten minutes: 30 and 300 seconds after the
input-ready screen, then 30 and 300 seconds after the completed reply. Repeat it
three times **sequentially for the same agent**, using distinct output prefixes.
Different agent families can run in parallel; record this and host load.

```sh
/tmp/agent-idle -config optimized.json -out /tmp/measurements/opt-pi-1 -only reply
/tmp/agent-idle -config launch.json -out /tmp/measurements/five-pi -sessions 5
```

`-only reply` skips the untouched wait; `-only untouched` skips inference.
`-seconds 2,4` is useful for a discarded pilot. A five-session cohort keeps all
five alive until every session finishes its samples, so an early exit cannot
inflate the remaining processes' final PSS. Sessions have individual timing
anchors, not one artificial shared completion time.

Readiness/completion expressions match **raw terminal bytes**, with 10 ms polling.
They must be checked against a pilot transcript whenever a CLI version changes.
The reply token is absent from the literal prompt, preventing the echoed user
input from masquerading as a reply. The completion expression is searched only
after that response token. PTY dimensions are 120 columns by 40 rows. No terminal
capability responses are synthesized; terminal-query timeouts are included.

## Process ownership and isolation

Each launch starts a PTY session and exports an inherited unique root-PID marker.
The collector tracks parent/child ancestry and that marker, including processes
that reparent to PID 1 or move into a separate process group. Process start ticks
protect tracked PIDs against reuse. Ownership is refreshed every second and
again at each sample. Short-lived processes between snapshots are not a peak
memory measurement. Idle MCP/rg/other children, if any, are included.

`FENNEC_*` and `CODEX_*` variables from the controlling agent are removed before
launch; explicit `Env` entries are then applied. This prevents inherited task
identifiers from routing benchmark prompts into the controlling project thread.
The benchmark marker is set after filtering. No machine-wide settings, process
names, or unrelated sessions are used to select processes for termination.

For Codex, set `IsolateCodex: true`. The harness creates a mode-0700 temporary
`CODEX_HOME`, copies only the current `config.toml` and optional `auth.json` with
mode 0600, and removes that directory after cleanup. This prevents reuse of the
operator's already-running daemon. An absolute `CodexDaemonRelease` points to an
existing immutable installed release directory; the temporary home links to it,
avoiding installation/download time and preserving executable-page sharing
across isolated sessions. The benchmark never stops the operator's daemon.

`CodexConfigOverrides` applies dotted keys to that temporary `config.toml` only.
Use it for a topology-preserving configuration experiment: Codex 0.172.0 excludes
ordinary `-c` overrides from implicit daemon reuse and switches to an embedded
backend. The source config's SHA-256 is recorded without exposing its contents.

Termination targets the owned descendants and PTY process group. Interrupts
request cleanup, and five-session cleanup waits at a cohort barrier. Transcripts
are private mode-0600 files and may contain account identifiers: review them
locally and do not publish them with results. JSON contains process executable
paths and safe roles, not arbitrary subprocess arguments or environment values.

## Interpretation and reports

RSS/PSS values in raw JSON are KiB; tables convert to MiB. RSS sums count a shared
resident page in each mapping/process. PSS apportions shared pages among all
processes that map them, including unrelated existing sessions on the host.
The five-session value is the sum of cohort PSS divided by five, **not** an
estimate obtained from host free-memory differences. It is not the exact
allocation cost of adding a sixth session.

Raw records also contain private pages, swapped pages, anonymous/file PSS,
executable paths, process roles, UTC timestamps, actual checkpoint delays, and
host load. This is a process-cold benchmark with normal OS caches, existing
authentication and installed dependencies. It is not a disk-cache-cold boot,
first login, agent long-task peak, or a VM provisioning benchmark. An empty
workspace is used, but no filesystem sandbox is enforced by this script.

The report command requires three `base-`, three `opt-`, and five `five-` JSON
records per agent, with agent names `claude`, `codex`, `pi`, and `agy`:

```sh
BENCH_REPORT_JSON=/tmp/results.json /tmp/agent-idle \
  -report '/tmp/measurements/*.json' > /tmp/tables.md
```

It computes per-metric medians for individual runs and means for the cohort.
Per-process medians need not add to the median of totals. Keep the provenance,
complete raw JSON, commands, model choices, MCP state, and limitations alongside
the published table. Shared model gateways, OS services, and the benchmark
controller are outside the session tree and must be budgeted separately.

## Independent reduction experiments

Set `Variant` to the condition name and change only that condition's arguments
or environment relative to its stated control. Save three sequential trials
with `lever-CONDITION-AGENT-TRIAL` output prefixes. The report includes their
300-second readings and startup/reply wall and process CPU seconds. CPU counters
use Linux USER_HZ=100, verified with `getconf CLK_TCK` on the measurement host.
Network reply time includes the gateway and model; three short replies cannot
establish a small CPU regression or a general throughput effect.

Supported `Protocol` values are `claude-stream`, `codex-appserver`, `pi-rpc`, and
`agy-acp`. These keep stdin open and initialize a real session before readiness.
Claude uses `-p --input-format stream-json --output-format stream-json --verbose`,
Codex uses `app-server --stdio`, Pi uses `--mode rpc`, and agy uses `acp`.
Use the exact version-specific launch configurations in the result artifact.
For agy ACP, `Model` explicitly selects the model after `session/new`; its default
can differ from the TUI model. A one-shot command that exits after a reply is not
a zero-memory idle session and is not an acceptable substitute.

`LogicalSessions: 5` works with Codex app-server and agy ACP. It measures one
replied session at 30/300 seconds, creates and replies in four more sessions,
waits another 30/300 seconds, then submits another turn to the first session to
verify that it remains usable. Report the total process memory and the paired
increment `(five - one) / 4`; these are five idle contexts, not five simultaneous
model generations. The protocol clients do not expose session identifiers in
published results.

`Protocol: "pi-sdk"` uses the installed SDK through a thin Go-driven Node REPL
fixture (`node --interactive`), with `SDKModule` pointing to the package's
`dist/index.js`. It calls the public `createAgentSession`, `SessionManager.inMemory`,
`prompt` and `getLastAssistantText` APIs, retaining each session object in an array.
Go still controls measurement, protocol timing and process accounting; no product
or SDK source is changed. `Model` verifies the SDK's selected provider/model.
This fixture also supports `LogicalSessions: 5` and returning to the first object.
Default SDK resources differ from the bundled CLI's builtin extensions; label
the fixture explicitly rather than treating it as another CLI RPC mode.

For reclaim, set `ReclaimHighMiB: 64` and `CgroupParent` to a writable cgroup v2
directory with its memory controller enabled. The harness creates a fresh child
group and places its child there before exec. It measures a normal replied idle
session, times a second control reply, writes `memory.high`, requests 1 GiB via
`memory.reclaim`, waits another 30/300 seconds, restores `memory.high=max`, and
times a wake reply. It records swap, cgroup counters, CPU and major faults.
The request may return EAGAIN after partial reclaim; that is retained in JSON.
Raw syscalls are used so Go does not wait forever treating EAGAIN as pipe I/O.
The harness neither creates swap nor changes host-wide memory settings.

Only use a disposable group owned by this measurement. If a host workload
scheduler moves the child out, the result is rejected. On the measured Fennec
host, reclaim collectors were detached from the controlling workload before
launch, while the operator actively monitored them. Codex's native binary was
copied to a measurement path to avoid the scheduler's explicit installed-binary
classification; its pre/post reclaim comparison uses that same copied binary.
Changing the inode changes sharing with unrelated installed instances, so its
pre-reclaim PSS must not be substituted for the ordinary baseline PSS.

`memory.high` limits charged memory under pressure; it is neither an RSS cap nor
a PSS cap. Mapped executable pages can remain resident while being charged to
another cgroup. Swap reduces resident pages without removing the session's total
memory commitment. Compare the same trial before/after, include swap, and report
wake overhead. Existing disk swap was used; zram was not enabled by this script.

For Claude processes, `/proc/PID/smaps` is also grouped by mapping permissions and
backing file. These groups separate file-backed code/data, anonymous data,
anonymous executable mappings, libraries and stacks. They **cannot** distinguish
JavaScript heap from all native/wasm allocations, or JIT from wasm code. Do not
label anonymous RSS as a measured JS heap. The tested native Claude executable
uses Bun; Node/V8 flags do not describe that runtime.

Checkpoint JSON is overwritten while a run is in progress. New records set
`Finished` only after final cleanup; do not treat file existence as completion.
Early baseline artifacts predate that field and were verified from the completed
collector and full checkpoint sequence. Short pilots, failures and private
terminal transcripts must remain separate from formal successful measurements.
