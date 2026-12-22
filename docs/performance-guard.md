# On-demand performance checks

Run `scripts/perf-guard/nightly.sh [commit]` on the cloud computer for an
explicitly requested measurement. The script defaults to the latest
`origin/main` and uses a separate checkout and an exclusive results lock.
The timer stays disabled.

The guard collects three groups of measurements.

- The cloud browser uses an isolated profile and a local synthetic site. It
  measures tab creation, page readiness, DOM snapshots, form interaction,
  screenshots and file transfer. The profile is removed after the run.
- The macOS worker measures cold and warm popup latency in a non-activating
  panel using the bundle returned by the batch builder for the chosen commit.
- The build report uses the last 24 hours of batch events. A missing build
  sample is marked as skipped.

The default results directory is `~/.fen/perf-guard`. Override it with
`PERF_GUARD_RESULTS`. The guard retains raw reports, writes `latest.md` and
`latest.json`, appends to `history.jsonl` and stores each report in `runs/`.
Keep the measured commit, host, time and measurement boundary with results.

The limits are in `scripts/perf-guard/judge.go`. Missing required data and
over-budget p95 values fail the check. A median more than 20% above the last
five clean runs and beyond the noise allowance triggers a warning on the first
run and a failure on the second consecutive run. To compare an identical
workload on another commit, pass its report to `judge` with `-compare-source`
and `-compare`. An equally slow baseline can explain a median change. The
absolute p95 limits still apply.
