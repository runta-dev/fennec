---
name: verify-fennec
description: Drive the Fennec `fen` CLI and its local daemon like a user on Linux, each run in a throwaway HOME, and keep transcripts and on-disk state as evidence. Use to prove, reproduce or demo a `fen` or daemon behavior end to end (settings, permission modes, local projects, sign-in and session answers, the picker TUI).
---

# Verify Fennec through `fen`

Run every command from the repository root with `S=.cursor/skills/verify-fennec/fenbox`.

## What this drives

- Driven: the `fen` binary built from `./cmd/fen`, its daemon (`fen daemon run`), and the picker TUI (bare `fen`) in tmux.
- Signed-out answers only: `fen login`, `fen sessions`, `fen launch`, `fen session ...`, and thread creation. A signed-in run needs a dedicated integration test account with its own cloud computer, never the user's production account or `shared-v1` computer.
- Not driven: the macOS menu bar (`native/macos/`), the Desktop window (`desktop/`), iOS (`ios/`), the `make dev` preview, and the website. The first three need macOS. On cloud VMs the start script runs the preview and the website in tmux sessions `fennec_preview` and `fennec_website`. Leave them alone.

## Launch

1. Run `$S build`. It runs `go build -trimpath -o $FENBOX_ROOT/bin/fen ./cmd/fen` and prints `BUILT <path> sha256=<sha> commit=<sha> dirty=<bool>`. Rebuild after every source change.
2. Run `$S launch <run>`. A run name is 1 to 32 lowercase letters, digits or dashes. Launch creates the empty HOME `$FENBOX_ROOT/runs/<run>/home`, runs `fen daemon start` and `fen status`, and prints `READY run=<run> pid=<pid> build=<sha> home=<dir> evidence=<dir>`.
3. Drive only after `READY`. It means the daemon answers from the current build in this HOME and `fen status` returned the account state. Rerun `launch` to restart a daemon that died. It prints `READY` again for a live one.

`FENBOX_ROOT` defaults to `/tmp/verify-fennec`. Each run gets its own control socket, board, settings and random loopback port, so runs can go side by side. Drive a run from one session only. Never point `fen` at your real HOME.

Every fen process of a run gets this environment, and the daemon inherits it: `HOME=<run home>`, `FENNEC_TEST_MODE=1`, `FENNEC_TELEMETRY=off`, `DO_NOT_TRACK=1`, `FENNEC_RUNTA_ENV=integration`.

## Doctor

Run `$S doctor <run>` first, and again whenever a result looks wrong. It never starts a daemon. Drive only when every line is PASS.

- `build`: `bin/fen` has the sha256 that `build` recorded.
- `daemon`: the daemon that answers this HOME runs `bin/fen` with that sha256 as its `build_id`.
- `data-dir`: the daemon's `HOME` is this run's HOME, and the control socket is in it.
- `isolation`: the daemon has `FENNEC_TEST_MODE=1`, `FENNEC_TELEMETRY=off` and `FENNEC_RUNTA_ENV=integration`.
- `ports`: the daemon owns the listening socket of `~/.config/fennec/ipc/computer.endpoint` on 127.0.0.1.
- `auth`: the account is `signed_out` or `signed_in`, the environment is `integration`, and telemetry is off. A journey that needs sign-in also needs `signed_in` here.

## Drive

Run one recorded `fen` call per user action, tagged with the step ID from the feature file:

```sh
$S fen perm --step PM2 -- sandbox ask
printf '%s' '{"method":"POST","path":"/v1/projects","body":{"name":"Fox den"}}' \
	| $S fen board --step PT2 -- control board.local.call
```

`$S fen` passes stdin through and exits with fen's exit code. `fen session` uses 0 ok, 1 failed, 2 invalid input, 3 sign-in required, 4 not found, 5 unavailable, and 6 conflict.

Drive a TUI in a tmux session named `vf-<run>-<purpose>`. Read it with `capture-pane`. Send named keys (`Down`, `Enter`, `Escape`, `x`, `r`), never screen coordinates.

```sh
tmux new-session -d -s vf-perm-picker -x 120 -y 30 "$($S prefix perm); echo EXIT=\$?; sleep 600"
tmux capture-pane -p -t vf-perm-picker
```

[features/README.md](features/README.md) lists each feature's journeys with exact commands and expected results.

## Evidence

Evidence goes to `$FENBOX_EVIDENCE/<run>/`, default `$FENBOX_ROOT/evidence/<run>/`. Set `FENBOX_EVIDENCE` to a durable directory when the proof must outlive a reboot.

- `transcript.log` has each fen call with its step ID, UTC time, arguments, stdin, stdout, stderr, exit code and duration.
- `manifest.json` has the binary sha256 and commit, host, kernel, run environment, and launch and cleanup times.
- `doctor.json` has the latest doctor result.
- `state/<label>/` has the copy that `$S snapshot <run> <label>` takes of `~/.config/fennec` (without `ipc/`) and `~/.fen`.
- `logs/` has the daemon log, copied at cleanup.

Proof standards:

- Act through `fen` commands, or through `fen control <method>` with the parameters a shipped client sends. Never edit files, call Go helpers or use test-only endpoints as the action.
- Record the action and the resulting state. Read the state back with a second command, such as `fen settings`, `fen sandbox` or `fen projects --local`.
- Check side effects on disk with `snapshot`. For a persistence claim, run `fen daemon stop`, then `fen daemon start`, then read the state again.
- Trust no exit code alone. `fen settings magpie on`, `fen settings env production` and `fen telemetry on` exit 0 in a run and change nothing.
- Report a journey as SKIPPED when it lacks a precondition, such as a test account or macOS, and give the reason. Report a wrong result as FAILED.

## Cleanup

Run `$S cleanup <run>` after every run, failed iterations included. It is safe to rerun.

1. It runs `fen daemon stop` when the control socket exists.
2. It stops each process whose `HOME` is this run's HOME, read from `/proc/<pid>/environ`, with SIGTERM and then SIGKILL after 3 seconds. It never matches by process name.
3. It kills the tmux sessions named `vf-<run>` or `vf-<run>-*`.
4. It copies the daemon log into the evidence, stamps `cleaned_utc` in `manifest.json`, and removes `$FENBOX_ROOT/runs/<run>`.
5. It prints `EVIDENCE <dir> (<n> files: ...)`. It never removes the evidence directory.

A cleaned run name cannot be launched again. Use a new name.

## Helpers

`fenbox` is an executable wrapper that builds `fenbox.go` with `go build` and runs it, so fen's exit codes survive.

```sh
$S build
$S launch <run>
$S doctor <run>
$S fen <run> [--step <id>] -- <fen arguments>
$S snapshot <run> <label>
$S prefix <run>
$S cleanup <run>
```

`$S prefix <run>` prints the `env -i ... <bin>` command that starts fen in the run, for tmux. Linux only. The doctor reads `/proc`. macOS starts the daemon through launchd, which this skill does not cover.
