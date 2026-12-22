# Cloud disk guard

`cloud-disk-sweep.timer` runs the installed guard every 15 minutes. The guard preserves session data under `~/.fen` and leaves project checkouts in place.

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
