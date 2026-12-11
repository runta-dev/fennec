# Jarvis cache sweep (FEN-1194)

## Incident evidence

At 2026-12-08 06:56:59 (UTC+8), a read-only sample of PID 32334
showed all 781 samples in `fts_read -> fts_build -> open$NOCANCEL`.
It had started at 03:30:05 (UTC+8). The path passed to `find` was
`/Users/shiqi/repos/runta-dev/fennec-build/desktop/target/debug/deps`.
`fennec-build` is a symlink to
`/Volumes/JarvisData/FennecBuilds-FEN789/shiqi/fennec-build`, on local APFS.

TCC logs at 03:30:05.860 and 03:30:05.866 (UTC+8) attribute the access to
`com.apple.find`, PID 32334, with responsible process PID 32297,
`/opt/homebrew/Cellar/bash/5.3.15/bin/bash`. At 03:30:05.869 (UTC+8),
`AUTHREQ_PROMPTING`, message `174.7155`, requests
`kTCCServiceSystemPolicyRemovableVolumes` for that bash executable.
This identifies a removable-volume privacy prompt in the launchd execution
context. Successful SSH directory reads do not establish launchd access.
There is no evidence here of a network mount or iCloud placeholder.

The installed helper opened all three shared build locks as descriptors 7–9
before running `find`. `lsof` showed both helper PID 32320 and find PID 32334
with those descriptors. There was no deadline. The daily log contains a start
at 03:30:05 (UTC+8) and no end for this run.

The outer job, helper and launchd plist were machine-local, absent from the
repository. The unchanged schedule is now recorded in
`scripts/launchd/local.jarvis.disk-sweep.plist`: daily 03:30, local Jarvis time,
running `/Users/shiqi/.local/bin/jarvis-disk-sweep`. Its outer script invokes
the shiqi helper and then `/Users/fennecci/sweep-build-cache.sh` with sudo;
both installed helpers had the same unbounded three-lock implementation.

## Replacement

`scripts/fennec-build-cache-sweep.sh` uses `cmd/cache-sweep-guard` for a
two-minute total budget, including discovery, lock acquisition and deletion
across all slots. Busy slots are skipped, and only one slot is held at a time.
Timeout/cancellation terminates only the process group created by this guard,
with TERM followed by KILL, and returns 124. Children retain the one lock so
an unexpectedly surviving child cannot delete concurrently with a build.
The guard also cancels when its parent disappears.

Paths under `/Volumes` and paths containing a symlink component are skipped
before traversal. Components are checked from the top down; the known Jarvis
symlink is rejected without opening its external target. `find -P -xdev`
also avoids following links encountered inside the tree or crossing devices.
This deliberately leaves external build caches untouched by this unattended
job. It does not grant Full Disk Access or change TCC settings.

Unmapped shared CI caches are no longer swept by this helper: their users
cannot be safely protected by one particular build-slot lock. Existing
separate CI/disk maintenance remains responsible for them. The outer job's
Go cache, temporary-directory and weekly housekeeping remain unchanged and
do not inherit build locks. Each of its two build-cache helper calls has its
own two-minute budget; this is not a deadline for all outer housekeeping.

Pool wait messages now include the last recorded owner (explicitly marked
possibly stale) and bounded `lsof` output with live PIDs and commands for each
lock file. Open descriptors are diagnostic evidence, not a new lock authority.

## Deployment (not performed by FEN-1194)

Build the guard from the pushed commit on the cloud with
`GOOS=darwin GOARCH=arm64 go build -o fennec-cache-sweep-guard ./cmd/cache-sweep-guard`.
This small command uses only the standard library. Install that binary at
`/Users/shiqi/.local/bin/fennec-cache-sweep-guard` and
`/Users/fennecci/.local/bin/fennec-cache-sweep-guard`, owned by the respective
user and executable. Install the shell script at both existing helper paths:
`/Users/shiqi/.local/bin/fennec-build-cache-sweep` and
`/Users/fennecci/sweep-build-cache.sh`. Use atomic replacement; preserve owners
and permissions. Both accounts need the guard because sudo resets HOME.
`FENNEC_CACHE_SWEEP_GUARD` can override the binary path, and
`FENNEC_CACHE_SWEEP_TIMEOUT` overrides the default `2m` budget.

No launchd reload is needed: the outer path and schedule are unchanged, and
the next invocation reads the replacement helper. Do not reload or kickstart
the current job. Existing processes do not gain a timeout retroactively;
their disposition remains with the separately authorized FEN-1190 work.
While an old invocation remains running, launchd will not start a duplicate
scheduled invocation. To avoid changing its later sudo helper call midway,
deploy both replacements after that invocation has exited.

The recorded plist is a reference, not an installer. Only changing the actual
plist's schedule or environment requires a later authorized launchd reload.
Pool diagnostics reach builds when normal batch tooling picks up this commit.
No Jarvis write, reload, process termination, lock removal, Relay action or
Mac restart was performed in this task.

## Validation and observation

`go test ./cmd/cache-sweep-guard ./scripts/buildpool` exercises a hung fake
find that ignores TERM and starts a descendant, verifies release after the
deadline, checks that slots 2 and 3 remain available while slot 1 is swept,
and preserves an unrelated process. It also covers busy-slot skipping,
external/symlink exclusions, exit status and cancellation. Run these small
fixtures on the cloud; no production paths or Jarvis processes are used.

After deployment, observe `~/.local/state/jarvis-disk-sweep.log` and its
launchd stdout/stderr companions. Expect explicit external/symlink skips,
individual acquire/release records, and completion or exit 124 within the
two-minute budget plus about 1.2 seconds of shutdown per helper. Confirm
waiting builds acquire other slots during cleanup and the swept slot after
exit. Verify TCC does not request removable-volume permission again for this
helper. Monitor disk growth because external and shared CI caches are now
excluded; restoring external cleanup needs an explicit storage/access plan.

An uninterruptible kernel operation can survive signals. In that exceptional
case a surviving child retains only its own slot until it exits; the guard
logs a failed reap. Never delete that lock or release it under a still-live
deleter. Excluding the observed TCC-triggering path prevents this incident's
specific hang without weakening mutual exclusion.
