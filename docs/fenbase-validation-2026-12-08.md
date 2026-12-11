# Fenbase CLI and Desktop validation

FEN-1224, 2026-12-08 (UTC+8). Work started from `origin/fenbase`
`5d35ca158e49b6eabee403f54c97409df74ec770` in an independent worktree.
Temporary binaries, server data and probes live outside the repository.
Only the `fenbase` branch is a delivery target.

## Fixes

- The FEN-1202 session-list test did not compile because `listing2` was unused.
  It now compares the actual listings as well as their stamps after reordering.
- The round-trip fixture supplied an existing non-private directory to the
  store and a password shorter than the minimum. It now uses a new private
  subdirectory and a sufficiently long fixture password. Production checks
  remain intact.
- Desktop's test binary could not compile because `typing_bubble_tests.rs`
  omitted the `Focusable` trait import. The one-line fix matches main; no UI
  behavior changes.
- The first interactive prompt raced native harness initialization:
  `session.start` returns `starting`, not readiness. The immediate input could
  become an uncertain operation without reaching the model. `session.runtime`
  now exposes `ready`, and the shared client waits before attach auto-start
  sends, `/start` completes, or Desktop start/resume completes. Desktop initial
  message errors are returned instead of ignored. Read failures, stopped hosts
  and cancellation are covered. An uncertain input is never automatically
  resent.

SCRAM/HBA, grants, credentials scope and Linux confinement are unchanged.

## Build and test boundary

All heavy commands used `fennec-terminal build-exec`.

| Check | Result |
| --- | --- |
| Linux `go build ./fenbase/... ./internal/... ./cmd/...` | Passed |
| Linux `go vet ./fenbase/... ./internal/... ./cmd/...` | Passed |
| Linux root CLI and standalone Fenbase server build | Passed |
| `go test -race ./internal/fenbaselink ./internal/controlplane ./fenbase/...` | Passed |
| `go test -race ./internal/cli -run Fenbase -count=1` | Passed |
| macOS Desktop `cargo build --locked` | Passed on primary worker Jarvis |
| macOS Desktop `cargo test --locked sessions::` | Passed: 8 tests, 0 failures |

Desktop is native GPUI/Rust; its UI is compiled by Cargo. There is no separate
npm frontend build for this application. Use the toolchain pinned in
`.zig-version` through `ZIG=$HOME/.local/opt/zig-aarch64-macos-0.16.0/zig`.
Jarvis's default Homebrew Zig 0.17 fails Ghostty's version check. The first
automatically placed MacBook build was interrupted (exit 130); subsequent
attempts were explicitly restricted to Jarvis. No app installation or window
launch was performed.

Global English and agent-rule checks still report existing branch issues,
including missing plan translations, localized source/design strings, design
Python files and sentence-ending UI punctuation. These unrelated files were
not changed. The known board/cloudops/runtime/threadrunner suites were not
run as part of this scoped validation.

## Actual end-to-end results

The server ran on cloud Linux loopback with `--insecure-loopback`, an isolated
data directory, a random temporary Fenbase password and the repository's
mock-provider profile for the native Codex harness. Neither a production
account nor personal model credentials were used. CLI/daemon homes were
isolated and test mode enabled.

| Step | Observation |
| --- | --- |
| `fen login`, `fen context current --check` | Authenticated and connected to the selected workspace |
| `fen call session.create`, interactive `fen attach`, first prompt | `FENBASE_MOCK_OK` streamed and turn completed after readiness fix |
| Daemon `sessions.list` / `sessions.wait` | Included the same canonical session through the Desktop listing adapter |
| Daemon `sessions.start` with initial message / `sessions.read` | Model turn completed and appeared in durable history |
| Daemon stop / resume / immediate send / read | Second mock turn completed without the initialization race |
| `fen context use` | Daemon runtime changed from `fenbase:first` to `fenbase:second` |
| Context switch during an in-flight `sessions.wait` | Wait woke and returned the second workspace |
| `fen logout` | Fenbase status became unconfigured; the old session path returned its normal sign-in-required error for the isolated unsigned-in account |
| Server restart and offline output | The original attach process reconnected and replayed every intervening sequence exactly once |
| New prompt after reconnect | Live streaming continued successfully |

The reconnect probe deliberately paused the attach process, stopped and
restarted the real server, and completed a second turn while the follower was
paused. On resuming the same process, event sequences remained contiguous:
first completed turn at 31, recovered turn at 66, next live turn at 87.
This verifies event backfill, not automatic replay of uncertain mutations or
resumption of an interrupted model turn.

The UI-related rows are **daemon interface verification**, not interaction
with a running Desktop window. No rendering, focus, keyboard or real-account
Runta cloud integration claim follows from these results.

## Before merging into main

At main `f7f0cfa60cd1e383c9bfc5f28883b1aa7ad72fac`, a read-only
`git merge-tree --write-tree HEAD origin/main` reports one textual conflict in
`fenbase/push.go`. The notification goroutine needs to preserve the branch's
direct `store.Notify` behavior and main's shutdown/wait-group completion;
blindly choosing either side is insufficient. Automatically merged areas
also include Desktop app state/preferences, daemon control/services, server
lifecycle/store/harness and translations. Refresh and repeat this analysis
against the then-current main before integrating.

Priority order for remaining work:

1. Resolve the integration conflict, review the automatic merges and clear
   the branch's existing repository-rule failures before a main merge.
2. Validate actual Desktop interaction and legacy signed-in Runta behavior.
   No-context and logout routing are covered here, but a real legacy account
   and a running UI were deliberately outside this isolated test.
3. Complete product coverage before treating Fenbase as a full replacement:
   thread/board clients, Menubar and iOS still use the old protocol; hosted
   Fenbase creation is unavailable; plain cloud shell and Desktop model/project
   forwarding remain unsupported. Menubar design approval remains separate.

Without a current Fenbase context, the hooks decline handling and preserve the
old session route. Bare Runta login/logout remain distinct. The scoped tests
and isolated logout check support this compatibility claim, but do not prove
every existing user's workflow. Existing CLI environment/context overrides
are intentionally effective only for that command; the daemon follows the
saved current context.
