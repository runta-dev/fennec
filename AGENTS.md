# Fennec agent rules

`make check` enforces the conventions a program can catch (`cmd/check-english`, `cmd/check-agent-rules`); their errors name the fix. This file keeps what no check can catch.

## Delivery

- Work directly on `main` and push to `origin/main` unless the user asks for another workflow. Refresh `origin/main` before editing and again before pushing, integrate concurrent commits without overwriting them, commit only task-relevant changes, push fast-forward, and verify the remote commit matches yours. Keep the matching cloud and Mac worktrees in sync.
- Do not compile or run tests in a feature or bug-fix thread, and do not wait for CI. Compilation belongs to the shared main batch build and complete tests to nightly (FEN-789, #3299). If your change breaks main or nightly, fix it promptly.
- After pushing, stay active until the batch build is installed on the user's MacBook: `scripts/wait-delivered.sh <sha>`. Confirm the installed commit contains yours, then report resolved with the installed version and both commits. If the batch build fails, read its log and fix it. Resource or offline waits are progress, not failure (FEN-907, #4062). Documentation-only changes need no install. `ios/` changes upload to TestFlight from the thread without waiting for App Store processing.
- There is no agent-side acceptance step: do not wait for screenshots, Jarvis capacity or nightly, and do not add screenshot, acceptance, delivery-status or follow-up scripts (FEN-847, #3533).
- Report the pushed branch and commit, remaining validation failures, and any blocked push or pending sync.

## Machines and resources

- Edit and use Git on Linux. Native macOS, Desktop, signing and iOS/Xcode work runs on Jarvis (`shiqis-jarvis`) through `fennec-terminal build-exec --platform linux|macos|any -- <command>`; exit 75 means wait, never bypass admission or build-pool locks.
- Heavy work keeps resource admission, machine-local locks and Linux memory limits. Low CPU is not capacity; preserve active builds and unpushed work before reclaiming disk. No new paid resources, foreground-window changes or network changes.
- Shut down only the iOS simulators your task booted, from an EXIT handler.

## Safety

- Preserve uncommitted changes, existing credentials and cloud sessions. Never put secrets in argv, logs, RPC responses, prompts or the repository.
- Tests, QA and external-client checks use an independent machine and cloud computer (a dedicated test account or `FENNEC_PURPOSE=isolated-v1`) with `FENNEC_TEST_MODE=1`, never the user's production account, `shared-v1` cloud computer, settings, device list or MacBook windows (FEN-697).
- An external user's cloud computer is read-only unless separately authorized: do not modify or restart it or contact the user (FEN-844).
- Performance results carry the provenance listed in `docs/benchmarks/README.md`.
- New implementation, tools and tests are Go. Swift/AppKit, WebView JavaScript and build shell keep their existing roles.

## Orientation

Before changing builds, signing, installation, setup or Magpie, credentials, sessions or transport, permissions, or the menu-bar UI, read `skills/fennec-macos-development/SKILL.md`; it holds runtime invariants tests do not cover yet. Service tools (Discord, Gmail, Google, Notion, Linear, GitHub, Fennec Analytics, App Store Connect, patrol) live in `.agent/skills/<name>/SKILL.md`; read the one you use first.

| Area | Entry points |
| --- | --- |
| Daemon / CLI | `main.go`, `internal/cli/`, `internal/control*/`; projects, threads and knowledge in `internal/board`; public CLI `cmd/fen` |
| Cloud worker | `cmd/fennec-terminal` (`thread-service run`), `internal/threadrunner/`, owner agent `internal/agents/owner/`, agent prompts `internal/runtime/` |
| Menu bar | `native/macos/Fennec.swift`; WebView `native/macos/UI/` (`index.html`, `panel.js`, `panel.css`, copy in `translations.json`) |
| Desktop | `desktop/` (Rust/GPUI); needs `desktop/vendor` submodules, Rust and Zig 0.16, and builds only with `FENNEC_BUILD_DESKTOP=1` |
| iOS | `ios/` (XcodeGen `ios/project.yml`); `mobile/` binds the Go client |
| Website / Worker | `website/app/`, `website/deploy/worker.js` |
| Separate modules | `cua/` (computer use), `trailer/` |

Commands (references for batch, nightly and requested diagnostics, not a per-thread checklist): `make build`, `make test`, `make check`, `make check-ui`; native `make macos`, `sh scripts/check-macos.sh package|platform|desktop`, `bash scripts/check-ios.sh`; website `npm run typecheck` in `website/`. Long validation goes through `sh scripts/ci-guard.sh` inside `build-exec`; see `docs/long-validation.md`.
