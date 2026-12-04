# Development build records

`scripts/dev-install-mac.sh` records build attempts and artifact reuse in
`$FENNEC_DEV_STATE_DIR/builds.jsonl`, defaulting to
`/Users/shiqi/.cache/fennec-dev-install/builds.jsonl` on Jarvis. This state
stays on the internal disk when build caches move to external storage.
Each JSON object occupies one line. Writers share a file lock and sync
the log before returning. Consumers should ignore an incomplete final line
after a machine crash and resume from their last complete line.

Schema version 1 fields:

| Field | Meaning |
| --- | --- |
| `schema`, `event` | Version 1; `start`, `finish`, or `reuse` |
| `at` | Event time, RFC3339 with `+08:00` offset |
| `build_id`, `machine`, `slot` | Attempt identity and executing machine/slot |
| `source_sha` | Full source commit of the actual artifact |
| `desktop` | Whether this artifact includes Desktop |
| `started_at`, `finished_at`, `duration_ms` | Build-through-publish boundary; omitted for reuse |
| `cache_state` | `cold`, `warm`, `reused`, or `unknown` |
| `covered_threads` | Registered requests whose source commits are ancestors of this SHA |
| `artifact` | Published bundle path; on start/failure it may still be a prospective path |
| `preempted`, `failure_reason`, `exit_code` | Attempt outcome; successful finish/reuse is required before installation |

Since FEN-829, `start` and `finish` also carry `previous_sha`, the commit
the slot's worktree held before this build (absent for a new worktree), and
`finish` carries `compile`, the automatic compile attribution:

| Field | Meaning |
| --- | --- |
| `compile.rebuilt_units`, `compile.rebuilt` | Cargo units whose fingerprint files were written during this build, across `desktop/target` and vendored target directories |
| `compile.commits` | Non-merge commits in `previous_sha..source_sha` |
| `compile.triggers` | Each commit that changed the sources of a rebuilt local crate (deepest crate directory containing the file, or every crate inside a changed submodule), or a lockfile/toolchain file when registry crates rebuilt |
| `compile.rebuilt_without_direct_change` | Rebuilt units no commit touched, usually dependents of a triggered crate |
| `compile.verdict` | `source`, `dependency`, `environment` (rebuilt although no commit touched them: path move, mtimes, toolchain), `no_rust_recompile`, or `new_worktree` |

Attribution never fails a build; errors land in `compile.error`.

For development Desktop builds, warm means the persistent Desktop release
target existed before this attempt. It does not assert an sccache hit or
guarantee that every dependency is cached. Duration starts after acquiring
the build slot and preparing its worktree, and includes compilation,
signature checks and artifact publication. It excludes installation.
Neither a start record nor its coverage list proves a usable artifact.

`--tag FEN-N` registers the requested SHA before waiting for its artifact.
Request files live at `requests/FEN-N.json` beside the log. They contain
`thread`, `source_sha`, and the original `queued_at`. An optional
`pushed_at` must come from a verified push event, never a commit timestamp.
The recorder CLI accepts `--event request --thread FEN-N --sha <full-sha>
--pushed-at <RFC3339> --state <directory> --repo <repository>` for ingestion.
Repeated registration retains queue time. Source ancestry is checked with
Git; an unrelated or unmerged commit is never declared covered.

Existing signed artifacts may satisfy older requested commits when the
requested SHA is an ancestor of the artifact SHA and the artifact belongs
to `origin/main`. Desktop-enabled and native-only artifacts stay separate.
The installer still verifies signatures before reuse. Artifacts are
immutable copies, independent of the next build's output directory.

`cmd/dev-build-batch` consumes these requests and starts a containing main
batch through `dev-install-mac.sh --build-only`. Run the controller inside
the admitted macOS build pipeline. It takes `--repo`, `--state`, `--slots`,
`--estimate`, `--poll`, `--stagger`, and `--preempt-below` (default 0.30).
Its five-minute estimate and fifteen-second stagger are initial settings,
not measured optimal values. The batch uses three slots (FEN-829 benchmark,
2026-12-04 09:06-09:38 UTC+8, Jarvis, one sample per N, incremental signed
Desktop build after touching desktop/src/main.rs, two Cargo jobs per slot):
N=2/3/4/5 finished all builds in 152/206/317/390 s, 47.3/52.3/45.4/46.1
builds per hour. Throughput does not grow past three slots; four or five
push each build past five minutes. Machine `slots` files on Jarvis say 3. Each new request is checked against both
published artifacts and active batch SHAs. Unrelated pushes do not cause
preemption. Builds below the configured fraction, or still waiting to
start compiling, may be replaced; older builds finish. Only process groups
created by this controller receive cancellation signals. Failed SHAs are
not repeatedly rebuilt during the same controller run.

`batch-events.jsonl` in the same directory contains queue snapshots,
dispatches, preemption requests, completions, and controller errors.
Each attempt has its own log in `attempts/`. Count completed cancellations,
not merely cancellation requests, as preemptions. Queue snapshots are
observed samples, not proof of a continuous waiting-peak bound.

## Push times and the KR numbers (FEN-829)

The cloud batch service records every main push from GitHub's repository
activity API (`repos/runta-dev/fennec/activity`, types push, force_push,
pr_merge, merge_queue_merge) in `pushes.jsonl` (`after`, `before`,
`pushed_at`, `type`) and copies it with `push-tracking-since` beside the build
log on Jarvis. Pushes before `push-tracking-since` are not counted. The
controller builds every main head without a containing package, not only
registered requests, so each push gets a package. A SHA that failed twice
(or once within ten minutes) is not rebuilt until main moves.

Push-to-installable is per push: the GitHub push time to the first
successful Desktop artifact, published after the push, whose source contains
the pushed SHA. A push still waiting longer than ten minutes counts with its
current age, so a stuck queue cannot hide behind missing samples.

`scripts/build-kr.sh` (cloud) prints the numbers as one JSON line:
`push_to_installable_p95_ms`, `warm_build_p95_ms`, `observed_waiting_peak`,
`compile_verdicts` and `slow_builds` (over five minutes, with triggering
commits). The nightly perf-guard (04:10 UTC+8) records the same with
`--format perf-guard` as budgets `build.push_to_installable_s` (600),
`build.warm_build_s` (300) and `build.waiting_peak` (3) in
`~/.fen/perf-guard/latest.json` and `history.jsonl` on the cloud computer;
breaches and two-night regressions go through the existing perf-guard
failure routine.

Automatic failure attribution/bisection is still outstanding. Do not infer push-to-ready
p95 from queue timestamps when verified push times are missing, count reused
artifacts as fresh warm builds, or infer a zero waiting peak from an empty
registry. Those metrics require a complete observation window.

The batch setup builds `dev-build-record`, `dev-build-metrics` and
`batch-acceptance` alongside the controller under `STATE/tools/SOURCE_SHA/`.
Development threads reuse these binaries without compiling them. Run
`dev-build-metrics --state STATE --window 24h` to produce one JSON line.
It reports sample counts, warm-build and verified-push-to-ready p95 in
milliseconds, completed preemptions, failures, and the observed queue peak.
Missing measurements are null, not zero. A queue peak is a sampled lower
bound, not proof of continuous coverage. `metrics.json` is a startup snapshot;
monitoring should rerun the prebuilt command for current data. The ready
boundary is signed artifact publication, not installation or acceptance.

`deploy/ci/fennec-macos-batch.{service,timer}` runs on the existing cloud
computer, using a dedicated clean checkout at
`/root/repos/runta-dev/fennec-batch-runtime`. The service updates that checkout
to main and admits the pipeline through `build-exec --platform macos`.
The controller releases its worker reservation after one idle minute, and
the timer checks again one minute after service completion. This bounds
idle resource retention and adds at most one timer interval before a new
admission attempt, excluding resource and network waits. Exit 75 retries
on the next timer tick. The controller's machine-local lock prevents two
instances from building the same queue. Installation and acceptance are
separate from a successful package record; never report either as complete
merely because this service exits successfully.

Since FEN-829, installation and acceptance run from their own cloud service,
`deploy/ci/fennec-macos-acceptance.{service,timer}`
(`scripts/run-macos-acceptance-cloud.sh` admits
`scripts/run-macos-acceptance.sh` on Jarvis from the clean checkout
`/root/repos/runta-dev/fennec-acceptance-runtime`), every two minutes after
the previous run. Packaging no longer waits for a VM. `dev-build-ready` selects the newest
successful Desktop artifact on main by ancestry, preserving its exact JSON
record. `scripts/accept-macos-batch.sh` installs that artifact in a leased
disposable Tart VM, verifies signatures and source identity, runs the
prebuilt FEN-816 consumer, copies evidence to
`STATE/acceptance/BUILD_ID/evidence`, and releases the VM on exit. Each VM
uses two CPUs and 6144 MiB, leaving the persistent authenticated patrol VM
unchanged. Source and signed bundles travel by tar so symlinks survive;
plain recursive SCP does not preserve the bundle seal. The guest receives
the host's existing standalone Git binary for source verification, without
installing Xcode or compiling anything in the guest.

A completed blocked report is retained rather than repeatedly installing
the same package. Missing manifests, unavailable iOS artifacts and failed
publication/session fences remain blocked; none count as acceptance passes.
The cloud owner publishes the copied evidence with the prebuilt
`batch-acceptance --mode publish` consumer. Installation automation does
not bypass its session fences or close an owner-posted development request.

The cloud service bootstraps a private terminal binary through Linux build
admission, then uses `build-exec --worker shiqis-jarvis` to keep the central
registry on its established machine. This optional selector accepts only
configured workers and retains all resource gates; it never falls back to
another computer. The globally installed terminal is left intact.

## Reserved admission and the internal-disk guard (FEN-829)

`build-exec --worker ALIAS --reserve` is the main batch lane. When that worker
is over the CPU/load gate (CPU 70%, load 0.8 x cores) but has memory headroom
and disk, the command still runs, as the worker's single reserved run (a lock
under `~/.local/state/fennec/build-reserve/` on the cloud computer). The
command sees `FENNEC_BUILD_ADMISSION=reserved`; `run-macos-batch.sh` then
packages with one slot instead of three. Every other build-exec caller,
including the acceptance service and Nightly tests, keeps the normal gate.
The placement record's reason is `reserved_lane`.

`scripts/macos-disk-guard.sh` runs as root on Jarvis from the LaunchDaemon
`deploy/macos/com.fennec.disk-guard.plist` (installed as
`/usr/local/libexec/fennec-disk-guard`, every five minutes). Below 15 GiB free
on the internal disk it removes the least recently used fennecci CI caches
(`~/.cache/fennec-ci-internal`: cargo targets, iOS DerivedData, .xcresult)
and Xcode DerivedData project folders until 17 GiB is free, skipping anything
used in the last hour and anything of a user whose compilers or xcodebuild
are running. Removals go to `/Users/Shared/fennec-build-pool/disk-guard.jsonl`;
`dev-build-metrics` reports them as `disk_guard`, and the nightly perf-guard
judges `build.disk_guard_runs` (budget 6 a day).


Reproduced on 2026-12-04 under a manually started Nightly tests run: a main push while Jarvis was over the load gate (FEN-829).
A second push while the batch service was idle and Jarvis over the gate measured admission through the reserved lane.
