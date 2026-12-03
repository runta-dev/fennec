# Persistent authenticated inspection on Jarvis

FEN-686 separates fresh-install tests from authenticated UX inspection. The
`daily-e2e-ux` routine retains its hourly schedule and twelve-scene rotation.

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
the account's primary worker. Connect to the existing default cloud computer.
The menu bar enumerates this Mac, its cloud computer, and explicitly added Tailscale
workers, not every Mac logged into the account. Verify that no extra cloud computer
was provisioned before acceptance.

Install the latest notarized stable app inside the VM, not on the host. Sign in
once through the normal device flow, posting only the authorization URL and code
to the owning thread. Approval belongs to the person. Keep the flow alive until
approved or expired; an expired code must not trigger repeated prompts. Tokens stay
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
   result in the Routine run. The owner coordinates reauthorization in FEN-686;
   hourly agents never call `account.login`. `healthy` clears the incident marker;
   `unavailable` preserves it. Do not suppress infrastructure failures as passes.
3. Only `healthy` permits signed-in scenarios. Use a dedicated QA project, and
   record actual live results and screenshots separately from fixtures/code review.
4. Release with `fennec-test-slot release <slot> --holder FEN-<request>`. It stops
   the guest, preserving its disk and keychain. Never delete `fennec-patrol`.

Only the fresh-install scene uses the ordinary disposable VM path. An unapproved
device-code step is skipped; continue signed-out coverage without reissuing codes.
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
