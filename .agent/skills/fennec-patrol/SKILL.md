---
name: fennec-patrol
description: Walk Fennec as a new user on the Jarvis patrol machine, one scene at a time, and record the result in the patrol ledger. Development of runta-dev/fennec only; run on demand (for example after each stable release), never as a standing monitor.
---

# fennec-patrol

This is a repository development tool, not a Fennec product feature. The adjacent `fennec-patrol.ts` is its complete implementation: Bun and `ssh` only, no package dependencies, product imports or Fennec Terminal calls. It replaces the retired hourly `daily-e2e-ux` monitor (FEN-964; #4143 no standing non-builtin monitors, #4159 project scripts live in `.agent/skills`). Do not register it as a monitor.

## When to run

The owner agent runs it on demand: after a new stable release, or when the pass-rate reading is stale. Start one request per scene; each inspection is a real walk on a test machine, so one at a time (the persistent patrol VM is a single lease).

## Run

From this directory on the cloud computer:

```sh
bun run fennec-patrol.ts plan                       # scenes, stalest first, with their latest ledger record
bun run fennec-patrol.ts brief <scene> --thread FEN-n   # the full inspection brief for one request
bun run fennec-patrol.ts rate                       # current 24h / 7d pass rate (read-only)
bun run fennec-patrol.ts record-auth <healthy|reauth_required|unavailable>
bun run fennec-patrol.ts record --file result.json  # append the one result for this request
```

`FENNEC_PATROL_HOST` (default `shiqis-jarvis`) selects the Jarvis SSH alias; `FENNEC_PATROL_STATE` (default `~/.local/state/fennec-patrol`) holds the cloud-side `reauth-needed` marker, so only the first login failure in an episode returns `notify_owner:true`.

## What it relies on

On Jarvis (see `scripts/qa/README.md`): `~/.local/bin/fennec-test-slot` (persistent `fennec-patrol` lease), `~/.local/bin/fennec-patrol-record` and `~/.local/bin/fennec-patrol-pass-rate` (ledger `~/.local/state/fennec-patrol/results.jsonl`), and in the guest `/usr/local/bin/fennec-patrol health`. Test-account recovery and its protected credentials stay on Jarvis; never print or copy them.

## Boundaries

- Dedicated Integration test account and isolated cloud computer only; never the person's MacBook, account, windows or production cloud computer.
- Stable releases only on `fennec-patrol`; development and batch builds go to disposable `vm1`/`vm2` clones.
- Scenes that need model replies stay blocked until a test-only provider credential exists; never borrow a personal credential.
- Real scroll-wheel input: post it inside the guest with JXA `CGEventCreateScrollWheelEvent2` + `CGEventPost` via `osascript -l JavaScript` over `fennec-test-slot ssh` (FEN-1064; recipe in the daily-e2e-inspection note), not through VNC.
- Keys: `fennec-test-slot key vm1 <combo>` covers the whole keyboard scene. `Alt_L` is Command (`Alt_L+k` = ⌘K, FEN-989), `Meta_L`/`Option` is Option (`Option+Up` = ⌥↑), and `Page_Up`, `Page_Down`, `Home`, `End` (alone or with those modifiers, e.g. `Shift+End`) are posted inside the guest because Tart VNC drops them (FEN-1090). Do not record these keys as blocked. The only remaining harness limit is VNC wheel events (use the in-guest recipe above).
