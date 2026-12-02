# Terminal keyboard cleanup (FEN-503)

The detach screenshots contain fragments such as `112;1:3u` and `105;1:3u`:
CSI-u key-release events reaching zsh after the attachment ends. Existing Grok
recordings in `internal/predict/testdata/traces/` include `CSI =3;1u`, enabling
disambiguation and event reporting. The old terminal reset disabled mouse and
focus reporting and restored termios, but did not disable keyboard reporting.

`terminalstate.Restore` now empties the kitty keyboard stack, explicitly sets
flags to zero, and disables xterm modifyOtherKeys. It does this before and after
leaving the alternate screen because the main and alternate screens have
independent keyboard stacks. A single pop does not handle nested pushes; setting
flags alone allows a later pop to revive an older mode. The explicit zero also
handles implementations that support setting flags without a stack. Cleanup
still flushes queued input before restoring termios, including when output fails.
It deliberately does not issue RIS or change colors, themes, or scrollback.

The shared restore runs after stream workers stop, on normal exit, detach,
transport failure, and cancellation. Reconnect keeps one terminal owner until
the attachment ends. Cold startup also catches SIGHUP while it owns raw input,
before handing off to the regular stream owner. SIGKILL cannot run cleanup.

## Regression checks

```sh
go test ./internal/terminalstate ./internal/launcher ./internal/runtime
go test -race ./internal/terminalstate ./internal/launcher -run 'Test(Restore|CtrlCDetach|ExitFrame|DisconnectedStream)'
make check
```

The PTY tests cover Ctrl+C input, SIGINT, SIGTERM, SIGHUP, normal remote exit,
socket loss, queued key-release reports, output failure, and termios restoration.
The existing reconnect tests also exercise detach during retry and handshake.

For an actual terminal-emulator check, compile the test binary and run it in a
dedicated terminal with kitty keyboard support enabled:

```sh
go test -c ./internal/terminalstate -o /tmp/fennec-terminal-state.test
FENNEC_TEST_TERMINAL=1 /tmp/fennec-terminal-state.test -test.run=TestLiveKeyboardReset -test.v
```

When the terminal title becomes `FEN503_KEYS`, type `p`, `i`, Return, Shift+A,
and Ctrl+A. The probe first demonstrates that the previous reset leaves flags
at 3. It then verifies direct-set and nested-stack cleanup on both screens,
pops again to detect stale modes, enables the protocol
again as on reattach, resets it, and checks the exact resulting input bytes.
Run the test binary directly: a normal `go test` invocation can capture output
instead of delivering protocol sequences to the terminal. Redirecting stdout
to a file also prevents protocol negotiation; use `tee` if recording output.

Protocol reference: https://sw.kovidgoyal.net/kitty/keyboard-protocol/
