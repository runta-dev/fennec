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
  with `fennec-terminal queue read`. Only runs in state `running` or `asking`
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
