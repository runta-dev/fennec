# Cloud memory headroom

## Build placement (FEN-763, FEN-771)

`fennec-terminal build-exec [--platform linux|any|macos] [--submodules] [--wait 10m] -- command args...`
runs one heavy build or test where there is room (`internal/placement`,
`internal/builddispatch`). Agents are told to use it whenever the user has
worker computers (`internal/runtime/fennec_builds.md`).

- **Who can take it.** Every worker computer the user added (Computers ›
  Worker computers), not only the primary one. The Mac running Fennec takes
  part only after the user turns on Settings › Tailscale › "Use this Mac when
  the cloud computer is busy" (`tailnet-this-mac.json`). The platform decides
  which machines are compatible: `linux` (default) is the cloud computer and
  Linux workers, `any` adds macOS workers, `macos` is macOS workers only (it
  never runs on the cloud computer).
- **Admission.** All candidates are sampled in parallel at invocation. The
  cloud keeps the command while it has 4 GiB or 25% of RAM available (the
  larger), CPU below 85% and load per CPU below 1. A worker has room with the
  same memory headroom, CPU below 70%, load per CPU below 0.8, at least 10 GiB
  of free disk, and a free slot: one per six cores and 16 GiB, at least one,
  counted from this cloud computer's live leases. Workers with room are tried
  by spare cores and memory, minus builds already sent there; the worker the
  thread was given at dispatch wins a near tie.
- **Busy, offline, failing.** All compatible workers busy: wait, sampling
  every 30 s up to `--wait`, then exit 75 with nothing run. No compatible
  worker online: run on the cloud computer under the shared build group
  (FEN-754). A worker that cannot start the command (connection, sync, lock,
  missing tool) is skipped for the next one, then the cloud computer. The
  worker prints a start marker right before the command; once it was seen, the
  command is never run again anywhere, whatever its exit status or a dropped
  connection.
- **Mac relay time limit (FEN-1225).** The Mac relay caps an ordinary
  command at 10 minutes. build-exec sends its build as
  `FENNEC_BUILD_EXEC=1 sh -c ...`; the relay gives such a command 6 hours
  instead. Either way the command's process group is killed as soon as the
  caller disconnects or signals. When the relay stops a command at its limit
  it writes `Fennec: the Mac relay stopped this command at its time limit
  (...)` to stderr; build-exec then says so and exits 124 instead of the bare
  130.
- **Source sync.** HEAD plus every tracked change and untracked, unignored file
  become one snapshot commit built with a private index (the caller's index
  and files are untouched). It is pushed over SSH to
  `~/.cache/fennec/build/<folder>-<hash>/mirror.git` on the worker and checked
  out in `src-<slot>`, which is kept between builds so caches stay warm
  (`git clean -fd` keeps ignored build output). Submodules are updated only
  with `--submodules`. Nothing is copied back but output and exit status; no
  credentials or environment variables are copied. On the worker, Cargo
  defaults to two jobs and Go to `-p=2`, keeping explicit settings. Each slot's
  `lock.<n>` holds its shell's pid; a lock whose pid is gone is taken over.
- **Dispatch.** When a thread's run starts on the cloud computer
  (`threadrunner.StartRun`), the agent session stays there (FEN-179) and
  dispatch records the worker its builds prefer: the online worker with the
  most room, counting threads given to it in the last two hours. It runs after
  the session is up, so it never delays a start.
- **Records.** Every thread dispatch and build-exec decision is one line in
  `~/.local/state/fennec/placement/decisions.jsonl` (rotated at 16 MiB to
  `decisions.1.jsonl`): time, kind, session, request, destination, reason,
  platform, the cloud's and every worker's sample and state, workers tried,
  wait, whether it started, exit status and duration. Arguments and output are
  never stored. `fennec-terminal placement-stats [--since 24h] [--json]`
  counts threads and commands per computer with the average load each had when
  picked. Leases of running builds are in `placement/active/` (flock held
  while running); the Computers page shows "Working on FEN-n" on a worker from
  them. FEN-763's `build-dispatch.jsonl` is no longer written.
- **Not covered.** Raw shell builds that bypass `build-exec`, old sessions'
  instructions, and moving a whole agent session to another computer.

Run `sudo bash deploy/cloud-memory/install-swap.sh` on a systemd Linux cloud
computer with no active swap and at least 8 GiB free disk. It reserves a
permission-restricted 4 GiB swap file and enables its systemd swap unit across
reboots. Existing swap configuration is left alone. It does not change
swappiness, restart agents, close browser tabs, or remove profiles.

Swap absorbs temporary compilation peaks and allows cold anonymous pages to
leave RAM; it is not additional physical memory or a cure for sustained
overcommit. Monitor `MemAvailable`, swap usage and `/proc/pressure/memory`.
RSS summed across processes double-counts shared pages; also record PSS from
`/proc/PID/smaps_rollup` and include child processes when attributing services.

The thread scheduler releases Claude/Codex terminals after a delivered request
has remained in review for 30 minutes and the labelled terminal has reported
done for at least 30 minutes. Working, blocked, background-active, needs-user,
manual and uncertain terminals are preserved. Request status, history and
agent conversation files remain; a follow-up uses the existing resume path.
This applies on each scheduler's own computer, without closing the request.

To remove the swap buffer, first ensure enough available RAM to read its used
pages back, then stop and disable `var-lib-fennec-swapfile.swap`, remove its
unit and `/var/lib/fennec/swapfile`, and run `systemctl daemon-reload`.
Never run swapoff while memory is under pressure.

## Compiles

Agents share one machine, so their compiles are capped together (FEN-754).
`fennec-terminal workload-exec`, which starts every agent and command
stream, sets `CARGO_BUILD_JOBS` and adds Go's `-p` to `GOFLAGS` unless they
are already set (also in `go env -w`'s file). The thread service moves
compilers started under `/sys/fs/cgroup/fennec/workload` (cargo, rustc,
clippy-driver, go and its compile/link, make, cc/ld, zig and so on) into
`/sys/fs/cgroup/fennec/build` within a second and sets their
`oom_score_adj` to 1000; a driver caught early starts its workers there.
Services, the browser and the control plane are never moved.

Sizes come from the machine (`internal/cpusched/builds_linux.go`): all compilers
together may hold a quarter of RAM (`memory.max`) and a quarter of swap; past
that the kernel kills one compiler inside the group (a third of RAM let a
contained build take available memory below 1 GiB next to 11 GiB of agents).
Default jobs fit that quarter at a heavy rustc's 2 GiB or a Go compile's
512 MiB, at most half the CPUs. On the 8-CPU, 16 GiB cloud computer: 2 Cargo jobs, 4 Go
jobs, 3.9 GiB max, 1 GiB swap. A build that needs more loses a compiler
(Cargo reports `signal: 9, SIGKILL`; retry with fewer jobs) instead of the
machine killing Chrome or an agent. The group sets no `memory.high`: once its
swap allowance was used, throttling stalled eight clippy-drivers at almost no
CPU for minutes, which would hang an agent rather than fail its build.
Make stays serial by default; an explicit `-j` is not limited but is still
confined. Sessions started before the change keep their old
environment, but their compiles are still confined.

`go run ./cmd/build-pressure` checks this from an agent session: with no
command it starts eight 2 GiB synthetic `clippy-driver`s (stopping them if
the guard does not take them within 5 s or available memory falls below
768 MiB); `build-pressure -out report.json -- cargo clippy ...` samples a
real build. It reports peak build-group memory, lowest `MemAvailable`, the
group's OOM events, global OOM kills in the kernel log, and whether
the browser, agents and model gateway survived.
