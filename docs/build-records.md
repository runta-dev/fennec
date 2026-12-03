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

This instrumentation does not yet implement a batch controller, preemption,
nightly regression reporting, or an SLA dashboard. Do not infer push-to-ready
p95 from queue timestamps when verified push times are missing, count reused
artifacts as fresh warm builds, or infer a zero waiting peak from an empty
registry. Those metrics require a complete observation window.
