# Isolated QA machines on Jarvis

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

Run `fennec-test-slot` with a test VM. It creates
`~/.config/fennec/test-mode` and sets `FENNEC_TEST_MODE=1`.

## Slot leases

- **No heartbeat for 2 h** (`FENNEC_TEST_SLOT_STALE_AFTER`). Every command that
  uses a slot renews it (`ssh`, `scp-*`, `copy-app`, `open-app`, `screenshot`,
  input, `info`). If you hold a slot for longer without those commands, run
  `fennec-test-slot heartbeat <slot> --holder FEN-<n>`. It fails once the slot
  is no longer yours. A lease whose Tart VM process exited is stale too.
  Both `acquire` and `reclaim-stale` apply this rule.

Each reclaim stops the VM like `release` does (the patrol VM's disk is kept)
and appends one line to `~/.local/state/fennec-test-slots/reclaim.log`: the
time, the slot, the holder, the reason, how long it held the slot, and when
its last heartbeat was. `status` shows each lease's heartbeat age and the last
five reclaims. Live holders are never reclaimed.

## Worker setup

Install `test-slot.sh` as `~/.local/bin/fennec-test-slot` and build the VNC
helper as `~/.local/bin/fennec-vm-vnc` on Jarvis
(`go build -o ~/.local/bin/fennec-vm-vnc ./scripts/qa/vmvnc`). Keys over Tart VNC (`key <slot> <combo>`):
`Alt_L` is Command, `Meta_L`/`Option` is Option; the server drops Page Up/Down,
Home and End, so `key` posts combos with those inside the guest as CGEvents
(FEN-1090). It retains
the existing vm1/vm2/jarvis leases and never adds a third running VM. Acquire
with `--holder FEN-<request> --slot vm --persistent [--timeout <sec>]`; it waits up to
`--timeout` for another holder's patrol lease. Inspect the returned SLOT.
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

### Host key unavailable after reboot (FEN-976)

Read-only SSH investigation, 2026-12-05 08:52–08:55 (UTC+8): Jarvis runs
macOS 27.0.1 (26A434), arm64, Tart 2.42.0. Boot time: 00:46:55 (UTC+8).
`who` is empty, `/dev/console` belongs to root, and the user's GUI launchd
domain is absent. FileVault is already off; `autoLoginUser` is absent.

Existing `~/.local/state/fennec-test-slots/vm1.tart.log` error chain:

```text
VZErrorDomain Code=-9 "The virtual machine encountered a security error."
NSLocalizedFailure=Unable to access security information.
NSPOSIXErrorDomain Code=22 "Invalid argument"
NSLocalizedFailureReason=Failed to get current host key.
NSLocalizedFailureReason=Failed to create new HostKey.
```

Unified logs for `com.apple.Virtualization.VirtualMachine` at 05:19:21
(UTC+8) identify Secure Enclave operations (key identifiers omitted):

```text
SecKeyCreateSignature failed: NSOSStatusErrorDomain Code=-25308
unable to sign digest; AKSError=-536870174
SecKeyCreateRandomKey_ios failed: NSOSStatusErrorDomain Code=-25308
Failed to generate keypair; errSecInteractionNotAllowed
Interaction is not allowed with the Security Server.
```

`security show-keychain-info ~/Library/Keychains/login.keychain-db` also
returns `User interaction is not allowed.` Signing fails before replacement
HostKey creation. This identifies Apple's virtual-platform host identity
path; the private framework does not expose the exact keychain item label.
No credential contents were read. This does not establish that replacing a
particular keychain item would fix boot.

Persistent leases use
`~/.local/bin/fennec-test-slot acquire --persistent`, which launches
`nohup tart run --vnc-experimental --no-graphics --no-audio fennec-patrol`
(`--no-graphics` keeps Tart from opening a Screen Sharing window that `tart stop`
leaves behind, FEN-1261). Disposable slots
first clone local `fennec-base`. Storage is local
`~/.tart/vms/<name>/{config.json,disk.img,nvram.bin}`; `tart list` works.
Tart 2.42.0 `Run.swift` opens `VMStorageLocal`; `VM.swift` calls
`VZVirtualMachine.start`. Default NAT is used, not Softnet. VNC already
suppresses the local VM window. Registry passwords (`Tart Credentials` in
`KeychainCredentialsProvider`) are a separate path, not the failing operation.

The [Tart 2.42.0 headless FAQ](https://github.com/openai/tart/blob/2.42.0/docs/faq.md#headless-machines)
describes an unlocked login-keychain requirement from macOS 15 onward, with
terminal unlocking as an alternative to graphical login. Thus the installed
script's console-login-only hint is too strong. Also see
[upstream issue 1137](https://github.com/openai/tart/issues/1137) and
[versioned sources](https://github.com/openai/tart/tree/2.42.0/Sources/tart).

| Option | Security and effectiveness | Decision |
| --- | --- | --- |
| Interactive SSH unlock of existing login keychain | Upstream-supported, no desktop login or saved password; still needs a person after reboot and unlocks that user's other items. Use a private terminal prompt, without `-p`. | Candidate recovery; not tried on Jarvis. |
| LaunchAgent / LaunchDaemon | GUI agent waits for login; daemon runs earlier but supplies no keychain unlock. Root is not a bypass (same failure reported upstream). | No demonstrated fix. |
| Remove registry access / add `--no-graphics` / change networking | Local boot already avoids registry authentication and the local VM window. Does not address Apple's host identity failure. | Not a fix for this cause. |
| Separate keychain / dedicated VM host user | Adding a search-list keychain does not redirect Apple's login-keychain dependency; encryption still needs unlocking. Upstream's empty-password login-keychain recipe weakens protection. Separate user limits exposure but requires account/VM migration. | Security decision required; never replace the current login keychain or clone the authenticated patrol disk as a shortcut. |
| Password in a script, plist, environment file, or argument | Disclosure risk. Encryption with a key available to the same job is not independent protection; keeping the password in the locked keychain is circular. | Outside authorization. |
| External secret service delivering an unlock secret only in memory | Potentially avoids plaintext on disk; needs approved machine authentication, delivery/access policy, and verification of secure input to the unlock operation. Moves trust to service/bootstrap identity. | Architecture candidate only; no such integration established here. |
| Automatic login, then screen locking | Upstream-supported unattended workaround; changes login security and creates a user session after reboot. Locking afterward does not undo that exposure. | Outside authorization. |

No verified unattended solution meeting all three FEN-976 constraints was
found. This is a diagnosis, not a repaired boot path. No VM was started,
cloned, modified, or installed into; no Jarvis configuration, FEN-964 waiting
job, or MacBook was changed. No reboot, build, test suite, or CI wait.
Owner decision: retain human-assisted SSH unlocking or authorize a separately
reviewed unattended credential/security design. Recovery must be confirmed
by a successful leased VM boot, not merely console presence or keychain settings.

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

Install the latest notarized stable app inside the VM, not on the host. Sign in
with a dedicated test account through the normal device flow. Never send a test login
link to the person or use their identity, including on Integration. If test-account
access is missing, report the exact permission needed. An expired code must not
trigger repeated login attempts. Tokens stay
in the guest's normal credential store. The current client restores saved credentials;
it does not provide a refresh-token mechanism, so never promise indefinite validity.

Do not log slot `info`, VNC URLs/passwords, keychain output, or credential files.

## Lease recovery

Slot metadata and VNC logs are private (umask 077); acquire output omits VNC secrets.
If boot fails, persistent leases deliberately remain locked for manual inspection.
Check the named VM process before recovery; never steal a lease, stop another task,
or delete the disk to clear a lock. After confirming the VM is stopped, remove only
the failed lease and patrol lock, then retry. No automatic credential refresh or
authorization is attempted.

## VM egress after a Jarvis reboot (FEN-964)

Tart VMs share Jarvis's network through macOS Internet Sharing, whose pf rule
NATs `192.168.64.0/24` to `(en0:0)`, en0's first IPv4. en0 also carries a
link-local `169.254.x` address; when that comes first after a reboot, guests reach
the gateway and DNS but every HTTP/HTTPS request times out. `vm-nat-guard.sh`
(installed as root at `/usr/local/libexec/fennec-vm-nat-guard`, LaunchDaemon
`dev.runta.fennec.vm-nat-guard`, log `/var/log/fennec-vm-nat-guard.log`) runs at
boot, on network changes and every 30 s, and reloads only the
`com.apple.internet-sharing/shared_v4` anchor with en0's DHCP address. It does not
change interfaces, Wi-Fi, network services or the main pf ruleset. Before a scene,
check egress from the guest with
`curl -sS -m 15 -o /dev/null -w '%{http_code}' https://api.runta.xyz`; a timeout is
an environment wait, not a blocked ledger record.

### Screenshot colors (FEN-1231)

Tart screenshots use `test-slot.sh` → `fennec-vm-vnc` → RFB Raw pixels → PNG.
Virtualization.framework sends little-endian BGRX even when the client requests
RGBX. The helper now explicitly requests BGRX and decodes it at the RFB boundary.
Do not swap channels in downloaded PNGs or screenshot wrappers. Reinstall the
helper on Jarvis after changing `scripts/qa/vmvnc`; an app update does not update it.

Pre-fix VM captures (including FEN-1156 billing evidence and patrol screenshots)
may have red/blue reversed; the old Python helper had the same assumption.
Previously corrected images must not be corrected again. Native macOS/CUA,
Menubar bitmap snapshots, Desktop renderer snapshots, browser screenshots and
iOS simulator captures do not use this helper. The Linux desktop RFB client
already requests BGRA and decodes it correctly.
