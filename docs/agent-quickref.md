# Coding agent quick reference

Verified against repository sources on 2026-12-04 (UTC+8), for FEN-852. Read root `AGENTS.md` for policy; root `CLAUDE.md` imports both documents.

## Delivery and machines

- Refresh `origin/main`, edit/review, commit as the existing Git identity, refresh again and push normally to `main`; preserve other agents' changes. Do not compile or run tests per thread (FEN-789, FEN-816); after pushing, wait for verified MacBook installation before the final report (FEN-907, #4062).
- Packages belong to the shared main batch (`scripts/run-macos-batch-cloud.sh`, `scripts/run-macos-batch.sh`). `scripts/deliver-macos-batch.sh` installs them; the coding agent waits using `scripts/wait-delivered.sh <sha>`, confirms the installed commit contains its change, then reports resolved with version and commits. If the batch build fails, inspect the log and fix it yourself. No delivery-specific product state, automatic installation comment or targeted follow-up mechanism (FEN-907, #4062). iOS goes to TestFlight. Documentation alone needs no app install.
- Complete tests run nightly at 02:30 (UTC+8), via `.github/workflows/nightly-tests.yml`; static checks run on pushes to main (FEN-936). Neither is a thread completion gate. Do not dispatch nightly to close an ordinary development thread.
- The cloud batch probes JarvisData before entering the worker checkout (FEN-944). An unavailable mount, failed directory read or timeout reports one failure and latches `$HOME/.cache/fennec-batch-runtime/worker-volume-unavailable` on the cloud computer; later ticks exit 75 without touching Jarvis. Recover the volume and verify directory reads, then remove that marker to resume. A successful `diskutil mount` alone does not establish recovery.
- Edit and use Git on Linux/cloud; native macOS, Desktop, signing and iOS/Xcode work goes to Jarvis (`shiqis-jarvis`). Heavy commands below are references for batch/nightly or explicitly requested diagnostics: invoke through `fennec-terminal build-exec --platform linux|macos|any -- <command>`, choosing one platform, and retain script-level build-pool locks; exit 75 means wait, not bypass admission.
- Authorized long validation uses `sh scripts/ci-guard.sh --label check -- command args...` inside `build-exec`. iOS reproduction uses `bash scripts/verify-ios.sh <owned-simulator-uuid> -only-testing:Target/Class`; it shares the nightly Xcode settings and outer guard. See [long validation](long-validation.md) (FEN-936).

## Module map

| Component / directory | Responsibility and entry points |
| --- | --- |
| Go daemon / CLI | `main.go` → `internal/cli/cli.go`, `internal/cli/control_daemon.go`; `internal/control*` handles control/RPC, `internal/board` stores projects, threads and knowledge; public CLI: `cmd/fen/main.go`. |
| Desktop (`desktop/`) | Rust/GPUI window and terminals: `src/main.rs`, `src/app.rs`, `src/app/`; native dependencies in `vendor/`. |
| Menubar (`native/macos/`) | AppKit host `Fennec.swift`; WebView `UI/index.html`, `UI/panel.js`, `UI/panel.css`; shared strings `UI/translations.json`. |
| iOS / shared Go client | `ios/Fennec/FennecApp.swift`, XcodeGen `ios/project.yml`; `mobile/` binds Go into `ios/Frameworks/FennecCore.xcframework`. |
| Cloud worker / thread-service | `cmd/fennec-terminal/main.go` dispatches `thread-service run`; `internal/threadrunner/{runner,start}.go` executes assigned runs, `internal/agents/owner/` runs the owner; `internal/runtime/` carries agent prompts. |
| Worker computers / build admission | `internal/builddispatch/command.go`, `internal/tailnet/workers.go`; `scripts/macos-build-pool.sh` controls native build slots. |
| Website / Cloudflare Worker | `website/app/page.tsx` and `components/`; `website/deploy/worker.js` serves site/downloads and HTTP integrations, configured by `worker.toml`. |
| Cloud image / deployment | `cmd/fennec-cloud/main.go`, `deploy/byoc/Dockerfile`; `deploy/` holds BYOC, CI, nightly, computer and resource-guard deployment configuration. |
| Computer use (`cua/`) | Separate Go module; macOS host entry `cmd/fennec-cua/main.go`, platform code in `native/`; start with its `README.md` and skill. |
| Tooling / reference | `scripts/` builds, packages and checks; `cmd/` Go tools; `.github/workflows/` automation; `docs/` design/reference, `skills/` task instructions; `third_party/` vendored resources, `bin/` build output. |
| Trailer (`trailer/`) | Separate Go module `cmd/trailer/main.go`; `web/trailer.js` renders scenes from `timeline.json`; commands in `trailer/README.md`. |

## Build, test and lint references

Commands start at repository root unless stated; these are not a per-thread checklist. Sources: `Makefile`, `scripts/check-{linux,macos,ios}.sh`, `website/package.json`.

| Scope / platform | Build | Tests / lint |
| --- | --- | --- |
| Daemon, CLI, threads / Linux or macOS | `make build`; `go build ./cmd/fennec-terminal` | `make test` (race), `make check` (vet, gofmt, English/localization); Linux nightly: `sh scripts/check-linux.sh`. |
| Menubar / Jarvis macOS | `make macos` | `sh scripts/check-macos.sh package`; `sh scripts/check-macos.sh platform`; WebView syntax/behavior: `make check-ui` (also Linux). |
| Desktop / Jarvis macOS | `FENNEC_BUILD_DESKTOP=1 make macos` | `sh scripts/check-macos.sh desktop` runs `cargo test --workspace --locked`; no separate Desktop lint target in the root Makefile. |
| iOS / Jarvis macOS | `make ios` binds Go and generates the Xcode project (not an archive); packaging: `scripts/package-testflight-ios.sh` | `bash scripts/check-ios.sh` generates/builds/tests on the dedicated simulator; shared source/localization check: `make check`. |
| Website / Worker / Linux or macOS | In `website/`: `npm ci`, `npm run build` | In `website/`: `npm run typecheck`; root `make check-ui` includes Worker Node tests; no npm lint script. |
| BYOC / Linux + Docker | `docker build -f deploy/byoc/Dockerfile -t fennec-cloud:e2e .` | `make test-e2e-byoc`; nightly delegates to `.github/workflows/byoc-image.yml`. |
| CUA / Jarvis macOS | `scripts/package-cua-release-macos.sh` | Packaging check includes `go -C cua test -race ./cmd/cua-package`; see `cua/README.md` for platform checks. |
| Invariants / Linux or macOS + Java | — | `sh scripts/check-invariants.sh` runs the TLA+ models, guards, fuzz targets and counterexample reproductions in [the invariant inventory](invariants/README.md). |

## Pitfalls (one sentence per source)

- English source/docs are mandatory: `check-english` also scans non-ignored untracked files, and UI strings belong under stable English IDs in `native/macos/UI/translations.json`, never hidden in Unicode escapes (FEN-831, FEN-843; `cmd/check-english/main.go`).
- Desktop needs initialized `desktop/vendor/ghostty` and `desktop/vendor/herdr-core` submodules plus Rust and Zig 0.16; plain `make macos` does not opt into Desktop (`AGENTS.md`, `scripts/check-macos.sh`).
- Low Jarvis CPU does not establish capacity: disk, memory and pool locks can block admission; preserve active builds and unpushed work, and consult the pool/cache/guard scripts before reclaiming space (FEN-789, FEN-829; `scripts/macos-{build-pool,ci-cache,disk-guard}.sh`).
- iOS runtimes must support the chosen device type, simulator apps need ad-hoc signing for Keychain, and cleanup must affect only the task's dedicated simulator (FEN-828; `scripts/check-ios.sh`, `scripts/with-ios-simulator.sh`).
- Investigating an external user's cloud computer is read-only unless separately authorized: do not modify/restart it or contact the user; use existing telemetry and record missing evidence (FEN-844, follow-ups #3526/#3528; project knowledge `owner-stall-fen844.md`).
- Tests need an independent account/cloud runtime with `FENNEC_TEST_MODE=1`, never the user's production `shared-v1` or foreground MacBook session (FEN-697; root `AGENTS.md`).
- Pin GitHub Actions to full commit SHAs or repository policy rejects job setup (FEN-541; project knowledge `working-in-the-repo.md`).
