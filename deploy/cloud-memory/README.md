# Cloud memory headroom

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

The queue scheduler releases Claude/Codex terminals after a delivered request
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
are already set (also in `go env -w`'s file). The queue service moves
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
