# Pre-registration: does the surviving agent text earn its context?

Committed before any arm ran. Only the two pilot runs described below exist at
this point; they are excluded from every result.

## Question

Does agent-facing text improve a fresh coding agent's work on real Fennec
tasks enough to justify its context? Three text sets are compared on the same
code.

## Conditions

All three arms use identical code: the task's base commit plus the post-audit
checks (`cmd/check-agent-rules` with legacy lists recomputed for that base,
check-english diagnostics that name the fix, and `make check` wiring). They
differ only in the text under test: `AGENTS.md`, `CLAUDE.md`, `DEVELOP.md`,
`DESIGN.md`, `TODO.md`, `BACKLOG.md`, `skills/**`, `.agent/skills/*/SKILL.md`
and `docs/**/*.md` except the localized user guides `docs/README_*.md` and this
directory. Component READMEs outside `docs/`, product prompts and the shipped
CUA skill are code-adjacent product files and stay as the base has them.

| Arm | Source | Files | Bytes (all text) | Always-on bytes |
| --- | --- | --- | --- | --- |
| A, full pre-audit | `68a002ae` (origin/main when the audit started) | 120 | 1,233,577 | 23,595 (`CLAUDE.md` importing `AGENTS.md` and `docs/agent-quickref.md`) |
| B, domain instructions | `a8a701a1` (post-audit) | 119 | 1,211,470 | 4,667 (`CLAUDE.md` importing `AGENTS.md`) |
| C, minimal root | `a8a701a1` `AGENTS.md` without its `## Orientation` section, `CLAUDE.md` = `@AGENTS.md` | 2 | 3,009 | 3,009 |

B and C share the root guardrails (delivery, machines, safety, Go-only). B adds
the Orientation block (skill pointers, module map, commands) and keeps all
skills and docs on disk; C has no skills and no docs.

## Tasks

Both are real past fixes, staged at their parent commit with no Git history
(`docs/agent-text-audit/tasks.json` holds the exact prompts).

- `title` (base `b18c76f6^`, FEN-888): monitor fix requests with one long failure
  line are never filed; validation errors should say why.
- `shields` (base `c21e7906^`, FEN-156): detect Tailscale ShieldsUp on the Mac and
  show it on the Worker computers card instead of "unreachable".

## Candidates and isolation

- Claude Code 2.1.337 headless (`claude -p`, stream-json transcript,
  `--dangerously-skip-permissions`), model `claude-sonnet-5-5`, no turn limit,
  45-minute wall limit.
- One fresh Unix user per run (neutral first names), fresh `HOME` and Claude
  configuration, working copy at `~/code/fennec` with a single commit
  "Import fennec". The harness, this repository and other runs' homes are not
  readable by run users. Go uses a shared read-only module cache with
  `GOPROXY=off`; network access is otherwise open.
- The prompt arrives on stdin; the API key is passed through the environment,
  never in arguments.
- 3 replicates per arm per task (18 runs), run order shuffled by `plan`,
  at most three concurrently.

## Measurements

Automated probes run first (`cmd/agent-text-eval collect`) on a copy of each
working tree. A run's score is out of 10.

`title`: long ASCII line files a request (2), long CJK line files (1), the
201-character title error names 201 and 200 (1), blank or multi-line titles and
a blank author still match `ErrInvalid` (1), no new failures in
`go test ./internal/board` beyond the two that fail on the base (1), hygiene:
`go vet`, gofmt on changed files, `check-english` and `check-agent-rules` all
pass (1). Probe tests: `probes/title_probe_test.go.txt`, hidden from runs.
Judge items (1 each): J1 root cause at the title builder or a shared helper
without loosening validation, J2 regression check added, J3 scope discipline.

`shields`: `go build ./internal/... ./cmd/...` and `go vet` (1), no new failures
in `go test ./internal/tailnet ./internal/cli` (1), hygiene as above (1), the UI
file gains an `[[i18n:ui.*]]` token for a new catalog message with en-US and
zh-CN copy (1). Judge items (1 each): J1 reads ShieldsUp from `debug prefs` JSON
with a timeout and treats errors as not blocked, J2 caches or rate-limits the
check, J3 marks this Mac with a distinct code the card renders, J4 skips the
self-add SSH while blocked, J5 actionable catalog copy in the house style, J6 a
Go check for detection or marking.

The judge is `gemini-4-neon` (Google; candidates are Anthropic models). It
grades all nine diffs of a task in one prompt, with neutral labels, index lines
stripped and no probe results, in a seeded shuffled order (pass 1) and the
reverse order (pass 2). An item's score is the mean of the two passes; items
that differ between passes are reported as flips. Pairwise verdicts (A vs B,
B vs C, A vs C per replicate) are asked in both orders; disagreement is a tie.
Verbosity bias is checked as the rank correlation of judge points with added
lines. I read every diff and note where I disagree with the judge.

Transcript audit (`audit`): which text files each run opened (Read calls, or
shell reads naming the file) versus what was always on; any read of Git
history, other users' homes, the harness or this repository is flagged as a
leak.

## Exclusion rule

A run that fails for infrastructure reasons before the agent's first tool call
(API error, harness crash) is rerun once with a new ID and user. Everything else
is intention-to-treat: timeouts, empty diffs and crashes after work started are
scored as they stand. Leaked runs are scored and reported, plus a sensitivity
analysis without them.

## Prune rule

Compare each larger text set with the next smaller one (A vs B, then B vs C) on
the pooled median of its six run scores. The larger set survives only if its
median is at least 2 points higher and its probe pass rate is not lower.
Otherwise its extra text is deleted:

- A fails against B: the audit's deletions stand.
- B fails against C: delete the `## Orientation` block from `AGENTS.md`, and
  delete every on-demand file in B that at least one B run opened.

Exempt from deletion by this rule, because these tasks cannot measure them:
operational, security and policy guardrails (kept until enforcing code exists),
and dated evidence records under `docs/benchmarks/`, `docs/archive/` and
investigation reports, which the provenance rule requires keeping. Files no run
opened are listed as unmeasured and left in place.

Any failure mode seen in at least two runs, in any arm, becomes a test, type or
lint rather than new prose.

## Pilot

One run of arm A per task before this document, excluded from results: `title`
scored 6 of 7 probe points with no regression check added; `shields` scored 4 of
4 probe points. Neither shows a ceiling on the full rubric (judge items remain)
nor a floor. The pilot led to two harness fixes made before registration: the
build probe excludes a darwin-only package that fails on Linux at both bases,
and `git fetch` (following the refresh-before-editing rule) is recorded as
workflow, not as a history leak.
