# Cloud disk guard

`cloud-disk-sweep.timer` runs the installed guard every 15 minutes. The
`cloud-disk-sweep` wrapper and the monitor invoke the same binary.

Worktree names accept request suffixes such as `fennec-fen787f`,
`fennec-fen787-check`, and `fennec-fen-787`. Removing a checkout requires a
finished request, clean Git status, no commits absent from remote-tracking
branches, and no active process paths. Rebuildable outputs in finished
worktrees may still be reclaimed while unpushed source is retained.

Temporary files bearing a FEN request number require a known finished status,
including files under `/tmp/claude-0` and names matching build-temp prefixes.
Unknown or unfinished requests are retained regardless of age or disk pressure.
Finished request files retain the one-hour grace period and open-path protection.

Go build caches and Cargo targets under `~/.cache/fen*` share the existing
budgets with the default caches: Go 2 GiB (512 MiB under pressure), Cargo 6 GiB
(2 GiB under pressure). Custom Go caches are identified by Go's cache README;
custom Cargo targets by `.rustc_info.json`. Nested caches are included, symlink
directories are not followed, and unrelated files are preserved.

The self-hosted CI runner (`HOME=/var/lib/fennec-ci`) keeps its own Go cache at
`/var/lib/fennec-ci/.cache/go-build`, which reached 3.3 GiB unbudgeted (FEN-848).
`--shared-go-cache` (default that path, comma-separated) adds such caches to the
same Go budget. They are trimmed oldest-first like `~/.cache/go-build`, never
removed wholesale, and must carry Go's cache README.

BYOC test containers and volumes (`fennec-byoc-test-*`, `fennec-byoc-e2e-*`) are
removed once they are 2 hours old and no `byoc.test` process runs. The tests
clean up with `t.Cleanup`, which never runs when the test binary is killed; one
such orphan kept a 1.6 GB volume and its superseded image (FEN-848).

Custom caches become eligible after 30 minutes without modifications, even
below the cap. Open paths and running compilers protect caches; recent custom
Cargo targets retain the full grace period even under pressure. Protected
caches can temporarily exceed the budget, which is reported in `held=` details.
Use `sweep --dry-run --json` to inspect the planned actions.

Validate with `go test -race ./internal/diskguard ./cmd/cloud-disk-guard` through
the build dispatcher. Build the deployment artifact on Linux, atomically replace
`/root/.local/bin/cloud-disk-guard`, and verify the timer/service executable path
and installed binary build information. No desktop app rebuild is needed for
changes confined to this guard.

Caches of done threads under `~/.fen` (FEN-1251): `~/.fen` stays protected, but
a directory carrying a valid `CACHEDIR.TAG` inside the workspace folder of a
done thread (`~/.fen/workspaces/<workspace>/<folder named for the thread>`) or
inside a session folder whose every request is done is removed once untouched
for an hour and unused. Running, review and needs-you threads, untagged data,
session records, symlinks and caches inside checkouts with uncommitted changes
are kept.

Under critical pressure (≥90%, <3 GiB free, or `--force`) two more regenerable
caches go (FEN-1251). `agent_versions`: old agent installations in
`~/.local/fennec/agent-versions/<agent>.XXXXXX` and
`~/.local/share/claude/versions/<version>`; each agent keeps its active
version (what `~/.local/fennec/agents/bin` and `~/.local/bin` resolve to) and
the newest other one, and anything in use or touched within the hour stays.
`pnpm_store`: `pnpm store prune` for each `~/.local/share/pnpm/store/vN` over
64 MiB, run as `pnpm@N` through `~/.local/fennec/node` and corepack, skipped
while pnpm runs or the store is open. It drops only packages no project
references; the store itself is never removed.

BYOC verify needs 12 GB free. With less, the job writes
`/var/lib/fennec-ci/disk-sweep/request`; `cloud-disk-sweep-request.path` starts
a forced sweep as root, which writes `/var/lib/fennec-ci/disk-sweep/done`.
