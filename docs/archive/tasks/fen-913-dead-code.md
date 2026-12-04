# FEN-913: conservative dead-code cleanup

Source: FEN-911 inventory; owner authorization in FEN-913. Reviewed against
main at `49581993` on 2026-12-04 (UTC+8).

Before deletion, searched tracked repository contents with `git grep` and
hidden non-vendor working-tree contents with `rg`, including scripts,
workflows, deployment files, systemd units and server configuration. Searched
candidate filenames, command names and relevant symbols, not just imports.
Also checked local systemd, cron and nginx configuration where present.
References internal to a removed tool pair do not create a retained caller.
No claim is made about untracked installations on other machines.

## Removed

| Item | Deleted lines |
| --- | ---: |
| `cmd/credential-receiver/main.go` | 21 |
| `cmd/dev-build-benchmark/main.go` | 325 |
| `cmd/inspect-login-metadata/main.go` | 70 |
| `cmd/preview-reconnect/main.go` | 143 |
| `cmd/reconcile-credentials/main.go` | 94 |
| `cmd/reconcile-entries/main.go` | 44 |
| `cmd/serve-update-fixture/main.go` | 86 |
| `cmd/verify-control/main.go` | 164 |
| `scripts/benchmark-build-cache.sh` | 66 |
| `scripts/benchmark-macos-pool.sh` | 13 |
| `scripts/macos-ci-service.sh` | 36 |
| `scripts/profile-launch.py` | 111 |
| `scripts/profile-ssh-requests.go` | 83 |
| `scripts/profile-terminal-channel.py` | 98 |
| `scripts/sweep-macos-build-cache.sh` | 35 |
| `scripts/terminal-channel-prototype.py` | 100 |
| `native/macos/DesktopWindow.swift` empty update method | 3 |
| `native/macos/Fennec.swift` no-op update calls and unused state | 21 (2 replacement lines) |
| `website/app/globals.css` product-demo-only rules and obsolete comment | 123 (1 replacement line) |

The receiver/reconciler, benchmark wrapper/command and terminal-channel
profiler/prototype pairs have no callers outside their respective removed
groups. The retained `cmd/profile-launch` is distinct from the deleted Python
script and remains used by Makefile and operation tests.

Removed seven empty, untracked directories with `rmdir` (zero lines; no Git
change): `cmd/fen692-route-repair`, `cmd/fen767-smoke`,
`cmd/fen767-model-check`, `cmd/fen767-pty`, `cmd/fen767-dispatch`,
`cmd/fen621-probe`, `scripts/fen655-wire-probe`.

The macOS method was empty. Only its inputs, private caches and call sites
were removed; language state, approval invalidation, account handling and
session rendering remain. No component source contains `product-demo`;
only exclusively scoped rules were removed, preserving shared selectors.

## Skipped because references remain or safety is not established

| Inventory item | Evidence and reason |
| --- | --- |
| `internal/formvault`, `cmd/fennec-form-vault`, board secret support, `mobile/forms.go` | `cmd/fennec-terminal/main.go` calls `SealSubmission`; `internal/board/forms.go` uses `Target` and `SealedReference`; board vault/form tests also use it. An empty client key does not make its public types and call sites removable independently. |
| Updater components and `cmd/release-components` | `internal/updater/service.go` calls `FetchComponents`; `stage.go` calls `stageComponents`; build, package and verify scripts invoke release-components. Retained the entire connected path, including whole-bundle fallback, rather than modifying update behavior without further analysis. |
| `internal/cli/control_computers.go` | `control.go` calls `installCloudComputers`; `control_computers_test.go` uses its types. It is registered RPC code, not a file with no callers. Cloud and worker-computer functionality is unchanged. |
| `website/app/reference-design.css` | Imported by `layout.tsx`; its `:root` defines global colors, typography and variables. Deleting the whole file could alter the site. Shared/unscoped rules in globals.css also remain. |
| iOS AgentsView, Governance, openAgents | `ProjectsView.swift` registers the agents route, constructs `AgentsView` and passes `openAgents`. Conservatively retained the connected settings code; no iOS files changed. |
| `ios/DESIGN.html` | Referenced by Theme.swift, AppIcon-Dark.svg and check-english. Retained under the owner's skip-on-reference rule. |
| `deploy/nightly/nightly-signing-output.txt` | Linked as captured signing evidence by nightly-signing-verification.md. |
| Desktop win32_keys.rs | terminal.rs calls enter/escape; main.rs declares the module. |
| Desktop upstream_test_menu.rs | main.rs includes it as the test macos module for the upstream terminal suite. |
| Desktop mods.rs | app.rs consumes overlay requests and publishes terminals; terminal.rs resolves addresses; drag_paths.rs submits overlays. This is active integration code. |
| desktop-archive-visual.yml and desktop-archive-shots.sh | scripts/tests/ci-workflow.mjs reads the workflow; the workflow invokes the script. |
| scripts/qa/patrol.sh and backfill JSONL | scripts/qa/install/main.go reads the wrapper; scripts/qa/README.md documents the reviewed seed. Broken downstream assumptions do not establish zero references. |
| cmd/profile-magpie-switch | Referenced by archived release and model-read acceptance procedures. |
| cmd/profile-model-ops | Referenced by archived onboarding and model-read acceptance procedures. |
| cmd/profile-resume | Referenced by docs/archive/macos-acceptance.md. |
| Worker /api/preparation-failure | worker.toml routes it; preparation-failure.test.js is run by Makefile; docs/telemetry.md documents it, and older released clients posted there. |

## Review and delivery

Reviewed the diff and searched for residual references to removed symbols and
tools before adding this report. `git diff --check` passed. Per repository
policy, no per-thread compilation or tests were run; compilation and install
belong to the shared macOS batch. Delivery is reported in FEN-913 only after
the installation receipt identifies a descendant of the cleanup commit.
