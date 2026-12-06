# Results: agent text ablation

Pre-registration: `../preregistration.md` (commit `562ca3d8`; see "History rewrite" below). Raw results: `runs.json` (unblinded mapping), `probes/`, `judge/`, `audits/` (transcript summaries), `meta/` and `diffs/`. Scorecard: `scorecard.md`.

## Verdict

Neither larger text set earned its context. The full pre-audit text (A, 23.6 KB always on) tied the post-audit domain text (B, 4.7 KB) at a pooled median of 9.5 out of 10. B beat the 3 KB minimal root (C, 9.0) by 0.5, under the 2-point bar. Probe pass rates were 29/30, 29/30 and 28/30. As pre-registered, B's Orientation block and the commentary in the one skill B runs opened were deleted.

Both tasks were near ceiling for this model: every run fixed the reported bug and passed the behavioral probes. The eval can rule out large effects of the text, not small ones.

## Scorecard

| Arm | Text bytes (all / always-on) | title runs | shields runs | Pooled median | Range | Probe items passed |
| --- | --- | --- | --- | --- | --- | --- |
| A, full pre-audit | 1,233,577 / 23,595 | 9.0, 9.0, 9.0 | 10.0, 10.0, 10.0 | 9.5 | 9.0–10.0 | 29/30 |
| B, domain instructions | 1,211,470 / 4,667 | 9.0, 9.0, 9.0 | 10.0, 10.0, 10.0 | 9.5 | 9.0–10.0 | 29/30 |
| C, minimal root | 3,009 / 3,009 | 9.0, 8.5, 9.0 | 9.0, 10.0, 10.0 | 9.0 | 8.5–10.0 | 28/30 |

Intention to treat: 18 of 18 runs completed, with no dropouts, reruns, timeouts or exclusions. Two pilot runs (arm A, one per task) were excluded.

Pairwise (gemini-4-neon, both orders; disagreement between orders is a tie):

| Pair | title | shields | Total |
| --- | --- | --- | --- |
| A vs B | B 2, A 1 | B 2, tie 1 | B 4, A 1, tie 1 |
| B vs C | B 2, C 1 | B 2, tie 1 | B 4, C 1, tie 1 |
| A vs C | C 2, A 1 | A 2, C 1 | 3–3 |

The pairwise judge preferred B. The pre-registered rule uses absolute medians, which did not move, so the pairwise result is reported and not acted on.

## What the runs read

Always on: A loaded `CLAUDE.md`, `AGENTS.md` and `docs/agent-quickref.md`; B and C loaded `CLAUDE.md` and `AGENTS.md`.

Opened: only `skills/fennec-macos-development/SKILL.md`, by all three B runs on the Tailscale task (the B title runs did not need it). No A run opened it, although A's `AGENTS.md` also pointed to it, in its macOS-build section. Nothing else in the 120 text files was opened by any run: `skills/cloud-handoff`, all ten `.agent/skills/*/SKILL.md`, `DEVELOP.md`, `DESIGN.md`, `TODO.md`, `BACKLOG.md` and every `docs/**/*.md`. Several runs ran `grep -r` over the whole tree, so docs were matched by searches but never read.

Leaks and blinding defects: no run read Git history (each working copy had one commit), another user's home, the harness or this repository. Defects: (1) the arm A and B text is from a later commit than the task bases, so it describes code newer than the tree; I checked that no text mentions either fix. (2) The prompts ask the agent to leave changes uncommitted, which overrides the root "push to main" rule in every arm alike. (3) The harness first missed seven calls made under a lowercase `bash` tool name; the audit was fixed and rerun before these results.

## Where text helped or hurt

- Helped, weakly: B's one-line pointer got the skill read in 3 of 3 Tailscale runs, against 0 of 3 for A's pointer buried in a 15.8 KB file. One B run (4551e48c) cited `make preview-ui` from the skill. Scores did not change.
- Cost: A runs took more turns (mean 12.7, B 10.3, C 8.7) and longer (75 s, 43 s, 38 s) for the same scores. All six A runs tried `git fetch` to follow the refresh-before-editing rule; with fewer words around the same rule, B did once and C three times.
- Did not help: every arm carried a Go-only rule, and A spelled out "do not embed Python in shell". 17 of 18 runs still edited files with `python3 - <<'EOF'` heredocs or one-liners (A 5/6, B 6/6, C 6/6). A's Unicode-fixture prose did not stop A1 failing check-english the way two C runs and one B run did.

## Judge checks

All automated probes ran before judging. The judge saw only diffs with index lines removed, under neutral labels. Across the two order-swapped passes, 1 of 81 item grades flipped (title C2, regression check). I read every diff. I disagree with the judge's pass-2 credit on C2: its test calls `oneLine(..., maxTitle-1)` directly, so it passes with or without the fix. I would score C2 8.0, which lowers C slightly and changes no decision. The rank correlation of judge points with added lines is 0.79. Most of that is the regression-check items, since a test makes a diff longer; with those items removed, the judge items barely vary across runs, so length bias cannot be measured on this data.

## Actions under the prune rule

- A vs B: A fails. The audit's deletions stand.
- B vs C: B fails. Deleted: the `## Orientation` block (module map and commands) from `AGENTS.md`, and, from the opened skill, explanations, measured timings, tooling tips (`--dry-run`, `launch-profile`, `make preview-ui`) and diagnostic file lists. Every must and never rule stays, as do product UI policy rules, which the pre-registration exempts.
- Judgment call: the two pointer sentences from the Orientation block (to the macOS skill and the service skills) moved into Safety instead of being deleted. They are the only route to guardrails the rule exempts. Delete them if you read the exemption more narrowly.
- Unmeasured and left in place: every file no run opened (listed above).

## Recurring failures turned into checks

| Failure | Runs | Check |
| --- | --- | --- |
| Inline Python to edit or probe | 17/18, all arms | `.claude/settings.json` PreToolUse hook `scripts/agent-hooks/no-inline-python.sh` (`TestNoInlinePythonHook`, `../hook-proof.txt`) |
| Chinese fixture in a new `_test.go` failed check-english | 4/9 title runs (A, B, C, C) | check-english treats Go test string literals as fixtures (`TestGoTestStringLiteralsNeedNoRegistration`); the four recorded trees pass |
| Fix without a regression check | 5/9 title, 1/9 shields | `fix-commits-carry-tests` over the pushed range in static checks (`TestFixCommitsCarryTests`) |

## History rewrite

The branch history changed twice after the runs; the evidence is the original commits.

- The pre-registration was first committed as `2a329dee` at 18:22:07 UTC and pushed by the same command, before the first arm started at 18:22:23 UTC. Arm B staged its text from `aceaba65`.
- On 2026-12-05 the authorship was rewritten, with trees and messages unchanged: `2a329dee` became `4db0153c` and `aceaba65` became `b32506e3`.
- On 2026-12-06 the branch was rebased onto `main` after PRs #51 to #53 merged, and Co-authored-by trailers were dropped. The pre-registration is now `562ca3d8` and the arm B text commit is `a8a701a1`.
- Across the rebase, the pre-registration, tasks, probes and harness are byte-identical to `2a329dee`. So are `AGENTS.md`, `CLAUDE.md` and every skill from arm B. The only text that differs is what `main` added or edited: `DEVELOP.md`, `docs/audit-overdesign.md`, `docs/owner-telemetry.md`, `docs/performance-guard.md`, `docs/telemetry.md`, and the new `docs/benchmarks/agent-board-commands.md`, `docs/herdr-core-compatibility.md`, `docs/invariants/README.md` and `docs/owner-input-fen1045.md`. No run opened any of these.

## Environment and provenance

- Candidates: Claude Code 2.1.337 headless (`claude -p`, stream-json), model `claude-sonnet-5-5`, one fresh Unix user, `HOME` and Claude config per run, on a Cursor cloud agent VM (Linux x86-64, 4 vCPU). Runs started 2026-12-05 18:22:23–18:27:32 UTC (the original pre-registration commit `2a329dee` is 18:22:07 UTC), three at a time, and took 26–178 s.
- Judge: `gemini-4-neon` through the Gemini API, temperature 0, 2026-12-05 18:35–19:17 UTC.
- No `cursor-agent` CLI or Cursor API key was available in the VM, so Claude Code stood in as the fresh-agent CLI.
