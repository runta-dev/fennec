# Bounded worker validation

Use this only for batch/nightly or explicitly requested validation, following `AGENTS.md`. Resource admission remains outside the watchdog:

```sh
fennec-terminal build-exec --platform any -- bash scripts/long-verify.sh --startup 30m --total 60m -- make build
fennec-terminal build-exec --platform macos -- bash scripts/verify-ios.sh OWNED_SIMULATOR_UUID -only-testing:FennecUITests/SomeTests
```

`verify-ios.sh` assumes the Xcode project and Go framework have been generated (`make ios`). Full preparation and nightly exclusions remain in `check-ios.sh`, which calls the same entry point. Use a dedicated simulator; `with-ios-simulator.sh` only shuts down a device it booted. Do not use another task's device.

The iOS entry uses project simulator ad-hoc signing (explicitly enabled), serial tests, diagnostics disabled in Xcode, and a unique run directory under `$HOME/Library/Developer/FennecValidation`. `diskutil` must confirm internal storage and a write probe must succeed. `FENNEC_IOS_VALIDATION_ROOT` may change that root but cannot select an external disk; no external CI cache is used for DerivedData. Each run has its own DerivedData and xcresult to avoid cross-task collisions. Remove old run directories when no longer needed.

| Limit | Default | Meaning |
| --- | --- | --- |
| `--startup` | 20m | From launch until testing starts; for generic builds, until completion or an explicit phase marker |
| `--test` | 3m | Each observed XCTest, including time spent stuck reporting a failure |
| `--total` | 60m | Whole command, regardless of output |
| `--idle` | 5m | No recognized progress; duplicate lines do not count |
| `--report` | 2m | Failure/result reporting phase |
| `--diagnostics` | 30s | Xcode diagnostics phase; also the separate upper bound for watchdog evidence collection |
| `--grace` | 5s | SIGTERM grace before SIGKILL |

The command deadline is followed by at most the diagnostic budget and termination grace. Xcode also receives `-test-timeouts-enabled YES` and both per-test allowances of 180 seconds (`FENNEC_VERIFY_TEST_SECONDS`). Xcode fails a test that runs out its allowance and moves on; the watchdog drops that test when Xcode prints `exceeded execution time allowance`, and for iOS its `--test` is the allowance plus 60 seconds, so it only fires when Xcode itself does not stop a test (FEN-864: with both at 180 seconds, one slow test ended the whole nightly iOS round with 124). For iOS, override `FENNEC_VERIFY_STARTUP`, `FENNEC_VERIFY_TOTAL`, `FENNEC_VERIFY_IDLE`, `FENNEC_VERIFY_DIAGNOSTICS` or integer `FENNEC_VERIFY_TEST_SECONDS`. Generic commands accept the flags directly. Limits start after the small Go launcher build and resource admission.

Output identifies `startup` (tests not started), `testing`, `failure-report` and `diagnostics`. XCTest lifecycle/build lines and owned diagnostic subprocesses drive Xcode mode; arbitrary log noise does not extend its progress deadline. Generic commands use changing output as progress and can emit `FENNEC_PHASE testing`, `FENNEC_PHASE report`, or `FENNEC_PHASE diagnostics`. Silent long operations need an appropriate explicit idle budget. The whole-round deadline always applies.

Before timeout termination, the watchdog preserves `command.log`, an owned process inventory and stacks: macOS `sample`, Linux `/proc` kernel stack/wait-channel/status (kernel permissions may deny stacks). With `--device`, it also samples Fennec app/runner services in that dedicated simulator, which are not necessarily xcodebuild descendants. Diagnostic command errors are saved alongside stack files. Only the launched process group is signaled; no global `pkill` or simulator shutdown is performed by the watchdog.

Every managed exit emits `LONG_VERIFY_COMPLETE` JSON and writes `completion.json` in the artifact directory. Success is 0, child failure preserves its code, timeout is 124, artifact failure is 125, command launch failure is 127, and interruption is 128 + signal. `--output` requires a new directory; otherwise one is created in the system temporary directory. The launcher build has a separate 120-second limit and emits `launcher-error` on failure before the watchdog starts. Logs remain on the executing worker: `build-exec` returns output/status, not files, so retrieve the printed artifact path when needed. The terminal completion event allows an agent-native background tool to finish; it does not itself post a thread reply or register a wakeup. SIGKILL, host loss and unavailable storage cannot guarantee a completion record.

Focused regression checks (only when authorized): `go test ./cmd/long-verify` on Linux/macOS, and `bash scripts/tests/long-verify-xctest.sh` on macOS, both through `build-exec`. The latter compiles a tiny native XCTest fixture, verifies success and ordinary failure, then injects an infinite test and requires a timeout completion plus a sampled stack containing the test method. It does not boot a simulator or touch the production app/account.
