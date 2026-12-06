# Permission modes

A user picks one of three presets for what cloud agents may do: Ask for approval (`ask`), Approve for me (`auto`, the default) and Full access (`full`). The choice persists. Fennec derives the older `sandbox_mode` and `sandbox_network` fields from it. Pending approvals and the audit log are listed from the same place.

## Sub-features

- `pm-read` shows the current preset.
- `pm-ask` selects Ask for approval.
- `pm-full` selects Full access, which turns on sandbox network access.
- `pm-auto` returns to Approve for me.
- `pm-invalid` refuses an unknown preset and keeps the current one.
- `pm-persist` keeps the preset across a daemon restart.
- `pm-approvals` lists pending approvals and the audit log.
- `pm-decide` approves, denies or clears trust, which needs sign-in.

## How to get to it (user POV)

- Run `fen sandbox [status | ask | auto | full]`.
- Run `fen approvals`, `fen approve <id> [--always]`, `fen deny <id>` and `fen trust clear`.
- Run `fen audit [--blocked | --approved] [--limit <n>] [--clear]`.
- Choose a preset in the menu bar's Settings, Governance, `permission-mode` select. This entry point is macOS only.

## Driving it with fenbox

Preconditions:

- Run `perm` is fresh and `$S doctor perm` is all PASS.

- **PM1 Read the default.** Run `$S fen perm --step PM1 -- sandbox`. Exit 0, and stdout has `"permission_mode":"auto"`, `"sandbox_mode":"workspace"` and `"sandbox_network":false`.
- **PM2 Ask for approval.** Run `$S fen perm --step PM2 -- sandbox ask`. Exit 0, and stdout has `"permission_mode":"ask"`, `"sandbox_mode":"workspace"` and `"sandbox_network":false`.
- **PM3 Full access.** Run `$S fen perm --step PM3 -- sandbox full`. Exit 0, and stdout has `"permission_mode":"full"`, `"sandbox_mode":"full"` and `"sandbox_network":true`.
- **PM4 Unknown preset.** Run `$S fen perm --step PM4 -- sandbox bogus`. Exit 1, and stderr is `usage: fen sandbox [status | ask | auto | full]`. Then run `$S fen perm --step PM4 -- sandbox`. It still shows `"permission_mode":"full"`.
- **PM5 Stored on disk.** Run `$S snapshot perm pm-full`. The file `state/pm-full/.config/fennec/settings.json` in the evidence has `"permission_mode":"full"`.
- **PM6 Survives a restart.** Run `$S fen perm --step PM6 -- daemon stop`, then `$S fen perm --step PM6 -- daemon start`, then `$S fen perm --step PM6 -- sandbox`. Both lifecycle calls exit 0. The PID in `$S fen perm -- daemon status` changed, and the preset is still `"permission_mode":"full"`.
- **PM7 Approve for me.** Run `$S fen perm --step PM7 -- sandbox auto`. Exit 0, and stdout has `"permission_mode":"auto"`, `"sandbox_mode":"workspace"` and `"sandbox_network":false`.
- **PM8 Approvals and audit.** Run `$S fen perm --step PM8 -- approvals` and `$S fen perm --step PM8 -- audit --limit 5`. Both exit 0. The output is `{"approvals":[]}` and has `"entries":[]`.
- **PM9 Decisions need sign-in.** Run `$S fen perm --step PM9 -- approve abc`, `$S fen perm --step PM9 -- deny abc` and `$S fen perm --step PM9 -- trust clear`. Each exits 1 with stderr `Sign in first`.

## Gotchas

- `seatbelt_available` is `false` on Linux. The macOS Seatbelt sandbox is not exercised.
- The approvals list stays empty without a signed-in cloud session that asks for permission. A non-empty list needs a test account.
- The menu bar select is the main user entry point and is macOS only. Report it SKIPPED on Linux.
