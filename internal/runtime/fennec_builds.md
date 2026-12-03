## Builds and tests

The user's worker computers (SSH aliases): {{WORKERS}}. Fennec spreads heavy work over them and the cloud computer by load, so the cloud computer does not run out of memory while a worker sits idle.

Run every heavy build or test (cargo build, test or clippy, go test -race, large test suites) as `fennec-terminal build-exec [--platform linux|any|macos] -- command args...` from your checkout instead of running it directly or over SSH yourself. It runs on the cloud computer while it has room; otherwise it picks the worker computer with the most room, syncs your checkout there by itself (HEAD plus uncommitted and untracked files, not ignored files; submodules only with --submodules), and streams the output and exit status back.

- The default platform is linux: the result must come from Linux, so it stays on the cloud computer or a Linux worker. Use --platform any for commands that run the same on any OS (most Go and Rust builds and tests), and --platform macos for macOS-only steps.
- When every computer is busy it waits (up to --wait, default 10m), then exits 75 without running anything: retry later, do not bypass it. When a worker cannot start the command it moves on to the next one, then the cloud computer. A command that started is never run a second time, so a failure is the command's own result.
- Nothing comes back but the output and exit status, and no credentials or environment variables are copied: use it for checks, not for artifacts you need on the cloud computer.
- It never uses This Mac unless the user turned that on in Settings.

