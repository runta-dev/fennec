# Agents Wrapped desktop dialog diagnosis

Updated 2026-12-02 23:55 (UTC-8), TASK-72 / COD-100.

## How a click reaches fen (CONFIRMED)

The desktop app does **not** spawn `fen wrapped` and does **not** look fen up on `PATH`.

1. The consent page posts `wrapped-open:{read_consent,ask_agents}` (`native/macos/UI/wrapped.js`).
2. Swift forwards that as a control call to `wrapped.open` (`native/macos/Fennec.swift`, `openAgentsWrapped`).
3. `ControlClient.start` launches the bundled binary by absolute path: `<app>/Contents/MacOS/fen start` (`native/macos/ControlClient.swift:17`).
4. That registers a LaunchAgent whose program is `<installed app>/Contents/MacOS/fen control-daemon` (`internal/cli/control_daemon.go:31`, `:61`).
5. The daemon handles `wrapped.open` in `internal/cli/wrapped_control.go`.

App binary name from the bundle: `Contents/MacOS/Fennec` (`scripts/build-macos.sh:76`, `:88`). fen is `Contents/MacOS/fen`.

## Root cause of the silent click (CONFIRMED from code)

**Primary:** a flat **30s** budget on every control method (`internal/control/server.go`, former `budget := 30 * time.Second`) plus a matching 30s socket timeout in `ControlClient.request`. Collect and Chrome PNG render ignore that context until `write` checks `ctx.Err()` (`wrapped_control.go` before this fix). A run that takes longer than 30s was discarded and never opened the page. Terminal `fen wrapped` has no such budget, which matches “Terminal works”.

**Primary amplifier:** the dialog closed immediately on click (`wrapped.js` posted then `dialog.close()`), and Swift only `NSLog`’d faults (`mutate` with `done=nil`). The person saw nothing.

**Confirmed silent browser open:** `_ = r.io.open(page)` dropped open errors.

**Ruled out:** “GUI PATH cannot find fen”. fen is always the bundled absolute path.

**Confirmed secondary (ask opt-in only):** the LaunchAgent sets no `EnvironmentVariables`, so agent CLI lookup uses launchd’s minimal PATH. That can hide askable CLIs; it does not prevent base Wrapped generation.

## INFERRED (no access to the colleague’s machine)

Most likely her run exceeded 30s (large local history and/or Chrome card render), or she had the agent-note opt-in on. Either way the control call failed and only hit the unified log.

## Fix (this change)

- Read consent is plain info text (local counts only), not a fake checkbox.
- Ask opt-in stays a real checkbox, unchecked by default; disabled with a reason when no askable CLI is present.
- `wrapped.open` starts one background job (15 minute safety cap) and returns immediately; the panel polls `wrapped.status` for stage + heartbeats.
- Liveness wait (shared numbers in `internal/wrapped/liveness.go`): stall 60s normally, 180s during ask; no fixed 120s/330s budget; overall safety cap 15 minutes.
- Dialog stays open with stage text + witty lines until done; errors show Retry, Terminal `fen wrapped` chip, and Show log.
- Launch log: `~/.config/fennec/logs/wrapped-launch.log` (JSON lines: time, ask flag, agent count, stage timings, fault code). No session content.

## Reproduce on a Mac (read-only)

```bash
log show --last 2d --style compact --predicate 'process == "Fennec" AND eventMessage CONTAINS "wrapped"'
time env -i HOME="$HOME" PATH=/usr/bin:/bin:/usr/sbin:/sbin /Applications/Fennec.app/Contents/MacOS/fen wrapped --yes --no-open
```

## Tests / CI

- Go: `go test -count=1 ./internal/wrapped/ -run 'Liveness|CopyScript|IntroConsent'` and `./internal/cli/ -run 'Wrapped'`
- JS: `node scripts/tests/agents-wrapped.cjs` (also via `make check-ui` on the `check` job)
- macOS job `macos_test` (“macOS arm64 platform tests”) also runs the Agents Wrapped node test after this change
