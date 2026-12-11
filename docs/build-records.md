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
`dev-build-ready` alongside the controller under `STATE/tools/SOURCE_SHA/`.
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

## Delivery to the user's MacBook (FEN-847)

There is no acceptance step between a package and the user. The cloud service
`deploy/ci/fennec-macos-delivery.{service,timer}` runs
`scripts/deliver-macos-batch.sh` from the clean checkout
`/root/repos/runta-dev/fennec-delivery-runtime`, 30 seconds after the
previous run:

1. `dev-build-ready` on Jarvis, over a plain read-only ssh call (no build-exec
   admission, so a busy Jarvis never delays delivery), selects the newest
   successful Desktop package on main by ancestry.
2. The signed bundle is staged on the cloud computer
   (`~/.cache/fennec-delivery/stage/SHA-desktop1`, about two minutes from
   Jarvis, kept for retries). The cloud-to-MacBook relay carries only about
   125 KB/s (measured 2026-12-04), so the whole 150 MB bundle would take about
   20 minutes. Instead the service hashes every file on both sides and sends
   only the files that differ from the installed app, gzip-compressed, plus the
   full file list. The MacBook rebuilds the bundle in
   `~/.cache/fennec-dev-install/delivered-artifacts/SHA-desktop1` from an APFS
   clone of `/Applications/Fennec.app`, applies the changed files, removes
   files absent from the new bundle, and checks it with
   `codesign --verify --deep --strict`. A broken transfer exits 75 and retries.
3. The MacBook's worktree `~/repos/runta-dev/fennec-delivery`, checked out at
   the package commit, runs `dev-install-mac.sh` with
   `FENNEC_DEV_REUSE_ONLY=1` (never compiles on the MacBook) and
   `FENNEC_DEV_BACKGROUND=1` (`open -g --background`: no window activation,
   theme or input change). The installer keeps its lock, backups, SKIP and
   ancestry checks, signature checks and daemon verification.
4. After the installed commit is confirmed to contain the package commit, one
   line goes to `~/.cache/fennec-delivery/deliveries.jsonl` on the cloud
   computer: `build_id`, `source_sha`, `installed_sha`, `version`, `built_at`,
   `delivery_started_at`, `installed_at` (UTC+8) and `covered_threads`.

5. The coding agent waits on `scripts/wait-delivered.sh <sha>`, verifies that
   the installed commit contains the pushed commit, and reports resolved with
   the installed version and both commits. It inspects and fixes build failures
   itself. The delivery service does not change thread status, append installation
   comments or issue failure follow-ups (FEN-907, user #4062).

`scripts/wait-delivered.sh <sha>` reads that ledger and prints
`DELIVERED <installed-sha> <version> <installed_at> <build_id>`. A MacBook that is offline makes the
service exit 75 and retry; a package whose install failed twice is skipped
until a newer one exists. Packages touching `ios/` still go to TestFlight from
the thread. Build-to-installed time is `installed_at - built_at` in the ledger.

The former Tart VM acceptance service (`fennec-macos-acceptance`), its
consumer `cmd/batch-acceptance` and the `acceptance/` manifests were removed in
FEN-847.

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
including Nightly tests, keeps the normal gate.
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

## Development installation and running builds (FEN-1257)

After acquiring the existing install lock and ruling out an identical or older
package, the Mac development installer publishes its PID in
`~/.cache/fennec/build-install.pending`. Workload samples expose
`dev_install_pending`; normal and reserved build placement both treat that Mac
as busy. Dead installer PIDs do not block admission.

Mac build-exec commands take a shared lease on
`~/.cache/fennec/build-install.lock` before preparing their checkout, then
recheck the pending PID. They retain that lease until the command exits. The
installer takes an exclusive lease and retains it through installation and
readiness verification. This closes the race between a workload sample and
actual execution, without changing the existing installation or build-slot locks.

The installer waits up to 900 seconds for build leases
(`FENNEC_DEV_BUILD_WAIT_SECONDS`). It still checks relay activity for clients
that predate leases. A busy or unreadable relay status, or a build lease timeout,
defers installation with exit 75 and a `DEFERRED` result; it does not force a
restart. The delivery timer retries without incrementing the package's failure
count. Pending markers are removed only by their owning installer; app startup
does not inherit its lease. No already-started build is replayed.

This applies only to development delivery. Release downloads and in-app updates
retain their existing behavior. Both the installer and cloud build-exec binary
need this revision for the full admission protocol; older running commands are
covered by the conservative relay-idle check during rollout.
