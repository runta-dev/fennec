# Persistent authenticated inspection on Jarvis

FEN-686 separates fresh-install tests from authenticated UX inspection. The
`daily-e2e-ux` routine retains its hourly schedule and twelve-scene rotation.

## Test and user isolation (FEN-697)

All tests, inspections, and QA harnesses must stay strictly isolated from the
user's daily production environment:

- **Independent machine**: run tests only on dedicated test machines (Jarvis
  Tart VMs `vm1`/`vm2`/`fennec-patrol`, `fennecqa`, or an isolated CI/sandbox
  machine). Never touch the user's MacBook windows, settings, or sessions.
- **Independent account and cloud computer**: authenticated tests and
  inspections must use a dedicated test account and an independent cloud
  computer (such as `FENNEC_PURPOSE=isolated-v1` on Integration with sandbox
  billing, or a separate test account's cloud computer). Never log a test VM,
  Grok Bot sandbox, or Lima VM into the user's production account and shared
  cloud computer (`shared-v1`).
- **Routing and primary-device guard**: `fennec-test-slot` automatically creates
  `~/.config/fennec/test-mode` and sets `FENNEC_TEST_MODE=1` in test VMs. With
  that marker or env var set, the daemon never writes `board/routing.json` or
  claims primary local scheduler ownership. In addition, non-primary peers
  cannot modify `routing.json`, and the cloud board's `Store.Sync` rejects
  `routing.json` mutations from any non-owner device or replica.

## Slot leases: heartbeat, reclaim, priority (FEN-681)

A lease that nobody uses any more is taken back automatically. A holder is
stale when either is true:

- **Its thread's session is no longer running.** Jarvis cannot read the board,
  so `scripts/qa/slotsweep` checks this on the cloud computer every 5 minutes
  (`fennec-test-slot-sweep.timer`). It reads each `FEN-<n>` holder's thread
  with `fennec-terminal thread read`. Only runs in state `running` or `asking`
  count as alive, and a failed lookup never reclaims. It then reclaims that
  exact lease (`reclaim <slot> --holder --acquired --reason`).
- **No heartbeat for 2 h** (`FENNEC_TEST_SLOT_STALE_AFTER`). Every command that
  uses a slot renews it (`ssh`, `scp-*`, `copy-app`, `open-app`, `screenshot`,
  input, `info`). If you hold a slot for longer without those commands, run
  `fennec-test-slot heartbeat <slot> --holder FEN-<n>`. It fails once the slot
  is no longer yours. A lease whose Tart VM process exited is stale too.
  Every `acquire` and the sweeper's `reclaim-stale` apply this rule.

Each reclaim stops the VM like `release` does (the patrol VM's disk is kept)
and appends one line to `~/.local/state/fennec-test-slots/reclaim.log`: the
time, the slot, the holder, the reason, how long it held the slot, and when
its last heartbeat was. `status` shows each lease's heartbeat age and the last
five reclaims. Live holders are never reclaimed.

The nightly perf-guard (`scripts/perf-guard/vm-input.sh`) acquires with
`--priority`. While it waits, no other acquire may take `vm1`/`vm2`; agents
get "a priority request (nightly perf-guard) is waiting" and should retry
later. The `jarvis` slot stays available. Its `--timeout` (1 h) is the
fallback, and a waiter that dies blocks nobody.

Install the sweeper once on the cloud computer:

    git -C ~/repos/runta-dev/fennec worktree add --detach ../fennec-slot-sweep origin/main
    cp scripts/qa/fennec-test-slot-sweep.{service,timer} /etc/systemd/system/
    systemctl daemon-reload && systemctl enable --now fennec-test-slot-sweep.timer

## Worker setup

Install `test-slot.sh` as `~/.local/bin/fennec-test-slot` on Jarvis. It retains
the existing vm1/vm2/jarvis leases and never adds a third running VM. Acquire
with `--holder FEN-<request> --slot vm --persistent`; inspect the returned SLOT.
Only one persistent lease can exist. A busy slot is not an authentication failure.

The fixed VM `fennec-patrol` is cloned from the signed-out `fennec-base` once.
All subsequent leases boot that same disk; release shuts it down without deleting
it. Keep its login keychain and user profile. Do not snapshot/clone an authenticated
disk, restore an old token, copy credentials, reset it, or run sign-out tests there.
Give the guest the computer name `Fennec Patrol QA`. Do not join Tailscale or change
the account's primary worker. Use an independent test account and an independent
cloud computer (never the user's production `shared-v1` cloud computer), and
keep `~/.config/fennec/test-mode` present so the guest can never publish shared
routing or claim primary execution.

### Stable-only patrol machine (FEN-897)

Never install development or batch packages on `fennec-patrol`, including signed
development builds. Changing the credential helper's signing identity can make
the saved test login unreadable. For build acceptance acquire
`fennec-test-slot acquire --holder FEN-<request> --slot vm` **without**
`--persistent`; use the returned disposable vm1/vm2 clone.

`copy-app` checks the lease's actual VM name before any destination changes.
Patrol updates require a numeric stable version, the Fennec Developer ID
signature (team `4J499G24H7`), deep strict signature verification and Gatekeeper
acceptance, and must target `/Applications/Fennec.app`. Download the current
stable app from `https://runfennec.com/download/fennec/latest`.
`scp-to` is disabled for patrol because arbitrary archives and executables cannot
be verified as releases; `open-app` only accepts the installed app path.
Do not bypass these guards through raw SSH, tar, curl, another installer, or a
renamed bundle. SSH remains available for health checks and owner recovery;
these safeguards prevent accidental installation, not malicious guest access.

Persistent acquisition marks `/Library/Application Support/Fennec/patrol-machine`.
`dev-install-mac.sh` and `deliver-macos-batch.sh` reject installation on marked
machines or a guest named `Fennec Patrol QA`, including `--force` and reused
batch artifacts. Keep the marker across upgrades.

Owner recovery uses Jarvis's protected test account at
`~/.local/state/fennec-patrol-test/account.json` (directory 0700, file 0600)
with `FENNEC_PATROL_SLOT=<leased-slot> ~/.local/libexec/fennec-patrol/patrol-auth`.
Its source lives beside the binary;
the old `~/.cache/fen686/patrol-auth` location is not durable. Never print the
account file or tokens. After stable reinstall and recovery, verify the expected
Integration identity and isolated runtime, reboot the VM, verify `healthy` again,
then call `record-auth healthy` against the existing daily-e2e-ux state directory.

Install the latest notarized stable app inside the VM, not on the host. Sign in
with a dedicated test account through the normal device flow. The owner agent
approves it using protected test-account credentials. Never send a test login
link to the person or use their identity, including on Integration. If test-account
access is missing, report the exact permission needed. An expired code must not
trigger repeated hourly attempts. Tokens stay
in the guest's normal credential store. The current client restores saved credentials;
it does not provide a refresh-token mechanism, so never promise indefinite validity.

Build `go build -o fennec-patrol ./scripts/qa/patrol` on the cloud. Cross-compile
with `GOOS=darwin GOARCH=arm64` for the guest and install as
`/usr/local/bin/fennec-patrol`. This helper prints only a health classification.
Do not log slot `info`, VNC URLs/passwords, keychain output, or credential files.

## Every authenticated inspection

1. Acquire the persistent lease and open its installed app. Run in the guest:
   `/usr/local/bin/fennec-patrol health /Applications/Fennec.app/Contents/MacOS/fen`.
   This asks the normal daemon for the account profile and then checks its status;
   a server rejection invalidates the cached session. Profile caching lasts at most
   five minutes, shorter than the hourly interval. A network/daemon failure is
   `unavailable`, not evidence of expiry.
2. On the cloud run `FENNEC_TRIGGER_STATE=<routine-state> fennec-patrol record-auth
   <result>` using the exact health result. `reauth-needed` is created exclusively:
   only the first failure in an episode returns `notify_owner:true`. Record the
   result in the Routine run. The owner restores test-account authentication in FEN-686;
   hourly agents never call `account.login`. `healthy` clears the incident marker;
   `unavailable` preserves it. Do not suppress infrastructure failures as passes.
3. Only `healthy` permits signed-in scenarios. Use a dedicated QA project, and
   record actual live results and screenshots separately from fixtures/code review.
4. Release with `fennec-test-slot release <slot> --holder FEN-<request>`. It stops
   the guest, preserving its disk and keychain. Never delete `fennec-patrol`.

Before signed-in coverage, verify the recorded test user ID, Integration
environment and selected isolated-v1 runtime. Integration alone does not isolate
the person's account. Stable 0.5.35 predates the FEN-697 routing guard, so its
test-mode marker does not replace account and runtime isolation.

Only the fresh-install scene uses the ordinary disposable VM path. An unavailable
test-account login is skipped; continue signed-out coverage without reissuing codes.
Settings tests on the persistent machine must not include sign-out.

## Structured inspection results (FEN-865)

Every hourly inspection must finish by recording one JSON object on the **Jarvis
host**, including blocked runs, before resolving its thread. The host ledger is
`~/.local/state/fennec-patrol/results.jsonl` (directory 0700, file 0600). It is
independent of disposable guests and lease cleanup. Do not store credentials,
device codes, VNC URLs or private user content in it. All isolation rules above
continue to apply; metrics collection never acquires a VM or signs in.

`scripts/qa/patrolmetrics` implements two commands. Install its binary as
`~/.local/libexec/fennec-patrol-metrics` on Jarvis through the worker build lane;
install `patrol-record.sh` and `patrol-pass-rate.sh` as
`~/.local/bin/fennec-patrol-record` and `~/.local/bin/fennec-patrol-pass-rate`.
The shell wrappers never compile or download anything. The read command opens
the ledger read-only, takes a shared lock and prints one JSON line. The append
command takes an exclusive lock, validates all records, appends and fsyncs.
Identical retries return `appended:false`; conflicting results for the same
thread fail instead of changing the denominator. Errors exit nonzero on stderr,
never masquerading as zero percent. An optional positional path selects a ledger;
`FENNEC_PATROL_METRICS_BIN` selects an installed binary.

At the end of the inspection, prepare `result.json` with this schema (replace
the illustrative values with actual evidence):

```json
{"schema":1,"thread":"FEN-123","completed_at":"2026-12-04T15:06:00+08:00","time_basis":"observed","scene":"first-project-request","version":"0.5.35","result":"blocked","evidence":"partial_live","source":"FEN-123 final inspection report","blocked_reason":"Dedicated test provider credentials unavailable; first request could not run.","findings":[],"backfilled":false}
```

```sh
ssh -o BatchMode=yes -o ConnectTimeout=10 shiqis-jarvis \
  '~/.local/bin/fennec-patrol-record' < result.json
```

Save the JSON and append acknowledgment in the thread. If SSH or recording fails,
retain the payload in the thread, report progress and retry; do not resolve the
inspection with an unrecorded result. Never fabricate a record for a run that has
no report. The hourly trigger includes this completion step in every new request.

- `completed_at`: actual inspection end in RFC3339 with `+08:00`. Historical
  reports without an exact end use their report timestamp and `time_basis:report`.
- `thread`: unique hourly request, one record per thread. Rechecks and fixes do
  not replace its original outcome. `version` is the version inspected before
  fixes, or `unknown` when the historical report does not establish it.
- `pass`: the assigned scene completed live, without a product defect or an
  untested required step. Code review, previews and unit tests cannot prove pass.
- `fail`: a product defect observed live in the assigned scene, even if fixed
  later in that thread. A live defect takes precedence over incomplete coverage;
  keep remaining blockers in `blocked_reason` and use `partial_live` evidence.
- `blocked`: authentication, capacity, infrastructure or harness limitations
  prevented completion and there is no live product defect. Preview/code-only
  findings remain in `findings` but do not become failed E2E coverage.
- `evidence`: `live`, `partial_live`, `fixture`, `code_review`, or `none`.
  Each finding contains `summary` and `fix_threads` (an array, empty if unassigned).
  `source` identifies the report and evidence boundary; `backfilled` marks history.

Stable scene IDs, in rotation order:

1. `install-onboarding`
2. `first-project-request`
3. `request-lifecycle`
4. `forms-files`
5. `project-history`
6. `settings-language-appearance`
7. `routines-roadmap`
8. `usages-quotas`
9. `network-sleep-recovery`
10. `menubar-computers`
11. `notifications-unread`
12. `keyboard-navigation`

The owner monitor on the cloud needs just one SSH command, with no model call,
VM boot, repository update or report parsing:

```sh
ssh -o BatchMode=yes -o ConnectTimeout=10 shiqis-jarvis \
  '~/.local/bin/fennec-patrol-pass-rate'
```

`scripts/qa/patrol-kr-monitor.sh` wraps this read-only SSH call as a Fennec
script trigger (hourly, `O4.KR1`): it validates the JSON payload, exits
non-zero when Jarvis or the ledger is unavailable, uses the reading itself
(without `as_of`) as the trigger `key`, and emits a fire line only when the
reading changes relative to `FENNEC_TRIGGER_STATE/last-reading.key`.

`last_24h` and `last_7d` use `(as_of - duration, as_of]`. `pass_rate` is a fraction
`pass/(pass+fail)`, not a percentage. `blocked` is excluded from that denominator.
`covered_scenes` counts distinct scenes with pass/fail evidence; `recorded_scenes`
also includes blocked-only scenes, out of `total_scenes:12`. Neither means all
steps of those scenes passed. No decided samples gives `status:"no_data"` (no
data), `pass_rate:null`, never 0%. Missing files also give `ledger_missing:true`;
malformed records, invalid dates and duplicate IDs fail loudly. Monitor
`latest_completed_at`, sample counts and coverage alongside the rate: missing
hours are not implicit passes or blocked runs, and a stale ledger is not health.

The reviewed seed file `patrolmetrics/backfill-2026-12-04.jsonl` contains only
hourly reports FEN-596 through FEN-687 with identifiable evidence. Import each
line with the record command, never by overwriting the ledger. FEN-581's original
daily multi-scene walk, FEN-686 infrastructure acceptance and FEN-704 catch-up
are excluded from the hourly denominator. Older reports predate FEN-697 isolation;
their provenance records that limitation, not permission to repeat it. Backfill
does not imply complete historical coverage or that fixes are in today's release.

## Routine deployment and recovery

From the cloud repository root run `go run ./scripts/qa/install -project <ID>`.
This updates the existing Routine declaration under the store lock, preserving
its schedule, history and `state/idx`. Optional `-what` and `-expect` arguments
update the localized description. The supervisor writes `patrol.sh` and `patrol.go`
from that declaration; editing only `src/` is overwritten on its next run.
The wrapper builds its cached binary in the routine state directory when missing
or when its source changes, replacing the old embedded Python implementation.
Do not advance the real index while smoke-testing; use a temporary
`FENNEC_TRIGGER_STATE` directory.

Slot metadata and VNC logs are private (umask 077); acquire output omits VNC secrets.
If boot fails, persistent leases deliberately remain locked for manual inspection.
Check the named VM process before recovery; never steal a lease, stop another task,
or delete the disk to clear a lock. After confirming the VM is stopped, remove only
the failed lease and patrol lock, then retry. No automatic credential refresh or
authorization is attempted.

Acceptance still requires the real FEN-603 checks in stable 0.5.35 or later:
two Return presses create one project; a new project includes all available agents;
the floating panel displays the form rather than its raw JSON.
