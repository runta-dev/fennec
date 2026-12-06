# Sign-in

A user signs in with a device code. `fen login` prints a verification URL and a code, the user approves it in a browser, and Fennec stores the account. `fen status` shows the account state, and `fen logout` signs out.

## Sub-features

- `si-status` shows `signed_out`, `authorizing` or `signed_in`.
- `si-login` starts a device sign-in and prints the URL and code.
- `si-wait` waits for approval and fails at the timeout.
- `si-logout` signs out.
- `si-approve` completes sign-in after browser approval, which needs a test account.

## How to get to it (user POV)

- Run `fen login [--reauth] [--wait] [--timeout <duration>] [--json]`, `fen status` and `fen logout`.
- Sign in from the menu bar or the iPhone app. These entry points need macOS or iOS.

## Driving it with fenbox

Preconditions:

- Run `auth` is fresh and `$S doctor auth` is all PASS.

- **SI1 Signed out.** Run `$S fen auth --step SI1 -- status`. Exit 0, and stdout has `"status":"signed_out"` in `account`.
- **SI2 Start sign-in.** Run `$S fen auth --step SI2 -- login --json`. Exit 0, and stdout has `"status":"authorizing"`, a `user_code` like `PUTB-63WW` and `"verification_url":"https://dashboard.runta.xyz/device?code=<user_code>"`.
- **SI3 Pending.** Run `$S fen auth --step SI3 -- status`. The account has `"status":"authorizing"` and the same `user_code`.
- **SI4 Sign out.** Run `$S fen auth --step SI4 -- logout`. Exit 0, and stdout has `"status":"signed_out"`.
- **SI5 Wait times out.** Run `$S fen auth --step SI5 -- login --wait --timeout 3s --json`. After about 3 seconds it exits 1. Stdout has a new `user_code`, and stderr is `sign-in timed out before browser approval`.
- **SI6 Approve.** Run `$S fen auth --step SI6 -- login --json`. Open its `verification_url` in a browser signed in as the dedicated integration test account and approve. Then run `$S fen auth --step SI6 -- status`. The account has `"status":"signed_in"`. Without a test account, report SI6 SKIPPED.

## Gotchas

- Each `fen login` creates a new device code on the integration service. A code expires after 10 minutes.
- Never approve with the user's production account.
- `fen account` exits 1 with `control operation failed` while signed out.
- SI5 sometimes ends with `Fennec daemon is not running` instead of the timeout message. The daemon is still up; `fen daemon status` answers with the same PID. Report it as FAILED with the transcript.
