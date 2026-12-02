# Owner wake token baseline (FEN-519)

## Recorded baseline

The Fennec project recorded **264 Go owner runs** from 2026-12-01 17:02:19
through 2026-12-02 08:51:13 (UTC+8). The reporting boundary is run start,
including the last run's calls that finished at 08:52:03. A run may contain
several model calls and follow-up turns; a reused conversation may contain
several runs. Do not group by session ID as though it were a wake ID.

All numbers below are **mean / median**, rounded to whole tokens. Input is
uncached input; total prompt is input + cache read + cache write. Cache tokens
are already included in total prompt, not additional to it.

| Wake type | Runs | Total prompt | Input | Output | Cache read | Cache write |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| All | 264 | 141018 / 128988 | 1352 / 8 | 1567 / 1306 | 128906 / 118752 | 10761 / 4388 |
| Human | 111 | 144228 / 138860 | 1162 / 8 | 1519 / 1346 | 135686 / 131270 | 7380 / 2884 |
| Thread event | 74 | 122352 / 107796 | 1367 / 6 | 1596 / 1420 | 105102 / 90638 | 15882 / 13090 |
| Work session | 3 | 169701 / 139261 | 6 / 6 | 594 / 654 | 167418 / 137028 | 2277 / 2227 |
| Demand review | 3 | 265170 / 197741 | 10 / 8 | 3622 / 3945 | 241271 / 194285 | 23889 / 14740 |
| Routine | 8 | 125340 / 91237 | 165 / 7 | 650 / 516 | 118019 / 83648 | 7156 / 7466 |
| Routine review | 30 | 69123 / 50327 | 1286 / 4 | 343 / 260 | 64905 / 48165 | 2933 / 1931 |
| Human + thread event | 1 | 174822 / 174822 | 8 / 8 | 2305 / 2305 | 153749 / 153749 | 21065 / 21065 |
| Unknown | 34 | 223813 / 189412 | 2552 / 12 | 2838 / 2480 | 203571 / 170406 | 17690 / 17431 |

The token totals are provider-reported, as saved by the owner loop. **All 230
historical type labels are inferred**, not observed: only single-turn runs
whose message count matches channel messages within five seconds before the
start are labeled. The other 34 remain unknown. Mixed groups are exclusive.
There are no observed agenda-alignment samples in this window. Three samples
are not enough for a stable demand-review or work-session distribution.

170/264 runs reused a conversation (64.4%). Cache reads are 91.4% of aggregate
prompt tokens. The recorded equivalent-input cost, including output at the
runtime's model/TTL prices, is 37940 / 28142 tokens per run. This is a cost
comparison unit, **not subscription quota or a bill**.

Model changes make the combined baseline unsuitable for judging a model switch:

| Recorded model | Runs | Prompt mean / median | Output mean / median | Equivalent-input mean / median |
| --- | ---: | ---: | ---: | ---: |
| Claude Opus 5.5 | 33 | 163862 / 161362 | 1613 / 1154 | 50208 / 44143 |
| GPT-6-Astra | 34 | 132874 / 115235 | 401 / 346 | 24695 / 21431 |
| Model field absent | 197 | 138597 / 128969 | 1760 / 1470 | 38171 / 29788 |

The machine-readable artifact is `owner-wake-baseline-2026-12-02.json`, including
per-model/per-type groups and sums. No historical model field is invented.

## Context composition and limits

A current fresh-prompt snapshot on the real board, with a synthetic next human
message, estimates 29726 visible text tokens:

| Component | Estimated tokens | Share |
| --- | ---: | ---: |
| System prompt | 11530 | 38.8% |
| Tool definitions | 7404 | 24.9% |
| Agenda and both TASTE notes | 5150 | 17.3% |
| Recent channel history | 4352 | 14.6% |
| Compact board | 1253 | 4.2% |
| Synthetic new message and turn instructions | 36 | 0.1% |

These are **text estimates**, ASCII characters / 3.7 plus non-ASCII characters,
matching the existing benchmark's approximation. They exclude image tokens,
protocol framing and provider-added instructions (notably Claude Code's prompt).
They do not partition the historical billed prompt or its cache. Historical
tool results were not recorded, so their share is unknown, not zero.

New records add `wake_types`, `message_ids`, `finished`, `missing_usage_calls`
and `component_estimates`. Components sum the visible request text for each
successful model call, including retained tool results and assistant history;
they therefore expose repeated context across calls. They are measured after
the response, outside the wake-to-first-request path. Only counts are stored,
not prompt or tool-result bodies. Image and hidden-provider tokens remain
unattributed. Runs containing calls with missing usage are flagged; requests
that fail without returning usage cannot be counted as measured token spend.

After cloud deployment of `6badc476`, the organic human wake at 2026-12-02
09:08:12 (UTC+8) finished at 09:08:28 and recorded the new fields: one run,
three calls, 118361 total prompt tokens (6 uncached, 104925 cache read, 13430
cache write), 1347 output tokens. Visible text estimates across those three
calls: system 34654, schemas 22212, agenda/TASTE 15426, channel 6240, board 2937,
assistant history 981, tool results 138, other 164. This validates the live
measurement path; **one fresh human wake is not an after-optimization sample**
and must not be compared with the mixed historical mean as a claimed saving.
The tool-result share of this particular run was only 0.17%; it does not
establish the share of historical demand reviews or long conversations.

## Read it without calling a model

```sh
fennec-terminal owner-usage -project fennec-c98514 -window 24h
fennec-terminal owner-usage -project fennec-c98514 -window 24h -infer -snapshot
fennec-terminal owner-usage -project fennec-c98514 \
  -from 2026-12-01T08:00:00+08:00 -until 2026-12-02T08:52:00+08:00 -infer
```

The default reads only `owner-usage.jsonl`, with no network, model inference or
board writes. `-infer` additionally reads archived channel files for old rows;
`-snapshot` reads current board state. Neither starts the owner. A routine can
parse `groups.all.metrics.prompt.mean`, `groups.all.metrics.equivalent_input.mean`
and the `model_wake/` groups. Compare matching model/type windows, require enough
samples and check `component_runs`, `inferred_wake_types` and
`missing_usage_calls`. No alert threshold or schedule is added here.

A single cloud-local CLI invocation over this 264-row window took 9 ms wall
time (shell `time`, warm filesystem, built binary, no model calls). This is an
observed diagnostic-read cost, not a latency percentile or a service budget.

Malformed complete log lines fail visibly; an incomplete final append is
reported as `incomplete_tail`. Empty windows have an empty groups object.

## Highest-value subtractions to evaluate

1. **System and tool descriptions (about 18.9k visible tokens per fresh call).**
   Several large tool guides repeat explanatory material in system instructions.
   Shorten descriptions or load specialized tools only when needed. This changes
   model behavior and tool availability: proposal only, with task-success and
   dispatch regression tests before changing it.
2. **Replace whole-document refreshes with targeted changes.** Reuse already
   sends a compact board delta, but any knowledge change sends all three fixed
   notes again (about 5.15k tokens in this snapshot). Preserve complete initial
   notes and prototype document-level deltas. Also inspect repeated channel
   event summaries (4.35k visible tokens at a fresh start). Both affect what the
   model sees, so neither is silently changed.
3. **Inspect the new tool-result share before reducing read payloads.** Use the
   existing pagination of thread/history reads and prefer the newest relevant
   section for long threads. Do not truncate results blindly: the historical
   records cannot establish their contribution. Demand reviews are the largest
   measured type, but only three samples and their extra calls are not proof
   that a particular tool is responsible.

This change adds measurement without changing prompts, tools, model choice,
cache TTL, reuse thresholds or Magpie's warm pool. It claims **no measured token
reduction**: before/after savings are not meaningful until a behavior-preserving
subtraction or an approved prompt change is tested on matched workloads.

## Provenance

- Artifact produced on 2026-12-02, approximately 00:55 UTC (08:55 UTC+8).
  Exact run timestamps and requested window are in the JSON artifact.
- Client: cloud-local Ubuntu 24.04 host `runta`; upstream network/provider and
  physical location are not verified. No Mac or remote-client timing is involved.
- Server: local Magpie at loopback, version `v0.1.4177-runta.7`, Go 1.26.8;
  upstream model hosting region/zone is unknown. This is token usage, not latency.
- Historical owner binary versions varied across deployments and were not saved
  per row. At inspection, the running binary reported
  `v0.5.28-0.20261202004905-42f2a98fe290`, Go 1.27.1; this must not be applied
  retrospectively to all samples. Snapshot source: `0f2b820a` plus FEN-519's
  read-only reporting code.
- Sources: the Fennec project's `owner-usage.jsonl`, archived daily channel JSON,
  and current board snapshot. The owner records aggregate usage returned by the
  Magpie Go agent loop, not CLI or unrelated project calls.
- Workload: organic channel traffic, no synthetic inference; 264 completed
  recorded runs in the selected start-time window. Failed calls with no returned
  usage and unlogged in-flight runs are outside the measurement.

The separate idle-dispatch issue is tracked by FEN-520. Work-session records at
2026-12-02 06:46 and 07:17 (UTC+8) say `Quota: tight` despite listing a Claude
account at 100% weekly allowance and Codex accounts at 77% and 100%. This is
evidence to inspect quota aggregation, not a token budget exhausted by this
report. No scheduling policy is changed here.
