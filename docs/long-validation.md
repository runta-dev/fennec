# Bounded validation

FEN-936 replaces long-verify with `scripts/ci-guard.py`, launched by
`scripts/ci-guard.sh`. Python 3 is required on the self-hosted runners.
The guard creates one process session, preserves the command exit status,
and sends INT, TERM, then KILL to the entire process group on completion,
cancellation, parent loss or its single outer deadline (150 minutes by
default, including build-pool waiting). Cleanup takes up to four additional
seconds for one simulator. The GitHub job's 180-minute timeout remains the
infrastructure ceiling and can cancel a step earlier after preceding steps.
Guarded pool admission uses this same deadline instead of a second wait budget.
The unused external-cache probe is no longer run by the iOS entry point.

Use `sh scripts/ci-guard.sh --label check --timeout 900 -- command args...`
inside `fennec-server run` for explicitly authorized diagnostics. Do not nest guards
or start a separate process group inside the guarded command.

For iOS use `bash scripts/verify-ios.sh OWNED_SIMULATOR_UUID` with optional
Xcode test filters. Both it and `check-ios.sh` enter the guard if necessary;
inside nightly they reuse the existing guard. Xcode owns the per-test
allowance (180 seconds by default); there are no output-parsing, startup,
idle or per-test watchdogs. Internal storage, unique result bundles,
ad-hoc signing and simulator cleanup remain enabled.

The check-ios parent holds the pool lock while make and the simulator/test
subtree run with descriptor 9 closed. An orphan xcodebuild therefore cannot
retain the build lock. Cancellation still kills the owned process group,
including descendants that ignore TERM, and shuts down registered simulators.
A forced SIGKILL of the guard itself cannot run cleanup; no persistent reaper
or stale-session sweep is installed. Do not use SIGKILL for ordinary cancellation.

Full tests remain nightly. Do not build or test ordinary feature threads.
