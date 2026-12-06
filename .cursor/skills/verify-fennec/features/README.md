# Fennec verification map

Each file here is the recipe for one user-facing `fen` feature. Read this index, then drive the matching file. Run commands from the repository root with `S=.cursor/skills/verify-fennec/fenbox`.

## Baseline preconditions

- `$S build` printed `BUILT` for the commit under test.
- `$S launch <run>` printed `READY` for a run name used only by this recipe.
- `$S doctor <run>` printed PASS on every line.
- The run is signed out unless the recipe says otherwise. Signed-in steps need a dedicated integration test account.

## Driving conventions

- Start each recipe from a fresh run. Name the run after the recipe, for example `perm` or `board`.
- Run each user action as `$S fen <run> --step <ID> -- <fen arguments>`, with the step ID from the recipe.
- Pipe JSON to `fen control` with `printf '%s' '<json>' |`. Keep commands literal.
- Drive a TUI in tmux session `vf-<run>-<purpose>` started with `$S prefix <run>`. Send named keys only.
- Run `$S cleanup <run>` at the end, also after a failed run.

## Proof and skip reporting

- A step passes when its exit code and output match the recipe and the follow-up read shows the stated state.
- Report each step ID as PASS, FAILED or SKIPPED, and cite `transcript.log` in the run's evidence directory.
- SKIPPED needs the unmet precondition, such as no test account or macOS only.
- Never prove an entry point through a different entry point. A step on the macOS menu bar stays SKIPPED on Linux.

## Feature entry contract

A feature file starts with an H1 title and one paragraph of user-visible behavior. It then has exactly four H2 sections, in this order:

1. `Sub-features` lists short IDs, one line each.
2. `How to get to it (user POV)` lists every user entry point.
3. `Driving it with fenbox` starts with `Preconditions:` and has labeled bullets that pair a user action with an exact command and its observable result.
4. `Gotchas` lists traps that waste or invalidate a run.

Keep implementation details out. When a precondition is missing, the step reports FAILED or SKIPPED and the reason goes in `Gotchas`. Never weaken a step to make it pass.

## Features

- [Permission modes](permission-modes.md): `fen sandbox` presets, approvals and audit.
- [Settings](settings.md): appearance, language, updates, Fennec Desktop and telemetry.
- [Projects and threads](projects-and-threads.md): the local board, cloud projects and `fen session`.
- [Sign-in](sign-in.md): `fen login`, `fen status` and `fen logout`.
- [Cloud sessions](cloud-sessions.md): the picker, `fen launch`, `fen attach` and session I/O.
