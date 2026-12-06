# Cloud sessions

A user runs Codex, Claude Code and other agents on the cloud computer and returns to them from any terminal. Bare `fen` opens a picker of live sessions. `fen launch` starts one, `fen attach` reattaches, and `fen read`, `fen send` and `fen stop` work on a session without attaching. Every part needs sign-in and a prepared cloud computer.

## Sub-features

- `cs-picker` opens the session picker.
- `cs-list` lists sessions as JSON.
- `cs-launch` starts an agent session in the cloud.
- `cs-attach` reattaches to a session.
- `cs-io` reads, sends to or stops a session.

## How to get to it (user POV)

- Run `fen` for the picker. Keys: `Up`/`Down` or `j`/`k` select, `Enter` attaches, `x` kills, `r` refreshes, `Escape` quits.
- Run `fen sessions`, `fen launch <agent> [-- <agent arguments>]` and `fen attach <session-id>`.
- Run `fen read <session-id>`, `fen send <session-id> <text>`, `fen send --enter <session-id>` and `fen stop <session-id>`.
- Use Sessions in the menu bar or the iPhone app. These entry points need macOS or iOS.

## Driving it with fenbox

Preconditions:

- Run `cloud` is fresh and `$S doctor cloud` is all PASS.

- **CS1 Picker.** Run `tmux new-session -d -s vf-cloud-picker -x 120 -y 30 "$($S prefix cloud); echo EXIT=\$?; sleep 600"`, then `tmux capture-pane -p -t vf-cloud-picker`. The pane shows `sign in with fen login first` and `EXIT=1`.
- **CS2 List.** Run `$S fen cloud --step CS2 -- sessions`. Exit 1, and stderr is `Sign in before accessing sessions`.
- **CS3 Launch.** Run `$S fen cloud --step CS3 -- launch codex`. Exit 1, and stderr ends with `Sign in before accessing sessions`.
- **CS4 Attach a bad ID.** Run `$S fen cloud --step CS4 -- attach nope`. Exit 1, and stderr is `invalid session ID`.
- **CS5 Session I/O.** Run `$S fen cloud --step CS5 -- read nope`, `$S fen cloud --step CS5 -- send nope hi` and `$S fen cloud --step CS5 -- stop nope`. Each exits 1 with stderr `Session identity required`.
- **CS6 Signed-in launch.** With `$S doctor cloud` showing `signed_in` and `fen runtime status` showing `"stage":"ready"`, start `fen launch codex` in tmux session `vf-cloud-launch`. The Codex TUI becomes ready for input. Detach, and the shell prints `fen attach <session-id>` after the TUI leaves the alternate screen. The picker then lists that session. Without a test account and its cloud computer, report CS6 SKIPPED.

## Gotchas

- `fen launch` while signed out prints `launch <generated name> not confirmed; inspect this request before retrying:` before the sign-in message, for example `launch armor-focal not confirmed`. The prefix is internal wording. Report it, and do not treat it as expected copy.
- The picker exits right away while signed out, so `sleep 600` keeps the pane open for `capture-pane`.
- CS6 starts a real agent process on the test account's cloud computer. Stop it with `fen stop <session-id>` before cleanup.
