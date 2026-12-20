# Nightly validation and main batches

Feature and bug-fix threads write and review code, then push main directly.
They do not run tests, compile, dispatch CI, or wait for a check. Compilation
and installation happen in the shared main batch pipeline. Acceptance uses
an existing signed artifact containing the thread's merged commit.

`.github/workflows/nightly-tests.yml` is named **Nightly tests**. It runs
daily at 02:30 (UTC+8), using cron `30 18 * * *`, and can be dispatched
manually for the first observation or an explicitly requested rerun. It
only runs on main. Linux, macOS and BYOC each have a separate concurrency
group that preserves active jobs. An offline Jarvis can delay the macOS
result without holding up Linux or BYOC in later runs. A full pass still
requires all three jobs to succeed.

- Linux: `fennec-cloud-linux`, labels `self-hosted,Linux,X64,fennec-ci`.
  Full Go/race/UI/performance checks pass through Linux build admission.
- macOS/iOS: one Jarvis runner with `fennec-nightly`, running package,
  platform, Desktop and iOS suites sequentially. Each suite leases a
  shared machine slot; a second runner is not occupied by this workflow.
  CI uses only the last configured pool slot, preserving the earlier slots
  for acceptance packaging when the pool has more than one slot. Internal
  cache fallback retains this machine-wide slot identity and disk admission;
  it must not reset the CI slot to slot 1 and contend with acceptance there.
- BYOC: the existing image workflow is called after Linux checks, with
  `run_tests: true`. Its image, browser, bootstrap and end-to-end checks
  run on the existing Linux machine. Ordinary main pushes no longer
  build or test BYOC images; explicit release tags retain publication.

The old push/PR `Check` workflow was removed. The archived-footer visual
workflow is manual-only and no longer runs its extra test loop. Normal
main pushes have no compile/test gate or gate duration. This does not imply
that a build artifact is already available: batch queue and build time are
reported separately in `docs/build-records.md`.

The existing `ci-main-standing-fix` watcher polls completed workflows on
main every ten minutes. It discovers all workflow names, including
`Nightly tests`, reports failed jobs/steps/log excerpts, and deduplicates
by run ID. Nightly failures remain real failing GitHub conclusions; no
`continue-on-error` converts them to success. The watcher retains its
existing fix-request policy; no extra paid service is required.

Nightly iOS uses the dedicated `Fennec Nightly Tests` simulator and
`scripts/with-ios-simulator.sh`, which shuts down only a simulator it booted.
DerivedData and xcresult bundles use the persistent CI cache, including
external-storage fallback. Tests retain `FENNEC_TEST_MODE=1` and do not use
the user's production account, windows, or network configuration.

The initial nightly run result and real batch latency must be reported
from the deployed workflows, not from local development test runs.
