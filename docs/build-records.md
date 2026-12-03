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

For development Desktop builds, warm means the persistent Desktop debug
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
not measured optimal values. Each new request is checked against both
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

Automatic failure attribution/bisection, nightly build-regression reporting,
and an SLA dashboard are still outstanding. Do not infer push-to-ready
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

After the package queue drains, `dev-build-ready` selects the newest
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
