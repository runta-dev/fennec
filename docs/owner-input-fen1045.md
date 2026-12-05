# FEN-1045: owner input re-measurement

Measured on the production cloud computer with
`fennec-terminal owner-usage -project fennec-c98514 -window 24h`.
Window: 2026-12-05 04:45:30 through 2026-12-06 04:45:30 (UTC+8).
This starts after FEN-959's deployment at 2026-12-05 04:42 (UTC+8).
The workload is 314 recorded owner runs, 920 successful model calls,
all labeled `claude/claude-opus-5-5`, routed through Magpie. This is
production usage accounting, not a network benchmark or controlled replay.
Cloud hosting provider/region and upstream provider infrastructure were not
recorded. The window may include later deployments; it is not an isolated
comparison of two source revisions.

## Result: still above 100,000 tokens

The FEN-959 definition is the sum of `groups.all.metrics` means:

- Uncached input: 7.1274.
- Cache reads: 115,280.9331.
- Cache writes: 13,146.6624.
- Total per wake: **128,434.7229** (40,328,503 / 314).
- Median total: 70,183.5; p95: 437,965 (nearest rank, raw run totals).
- Reused runs: 198/314; no missing-usage calls or incomplete trailing record.

FEN-959 reported 133,358 over 538 runs: this is about 4,923 fewer tokens
per wake (3.69%). Calls/wake rose from 2.30 to 2.93. Pure work sessions
now account for 100 runs at 211,593.86 tokens/run; routine wakes account
for 93 at 57,154.77, and thread events for 95 at 91,563.96. Different
workload composition prevents attributing the overall change solely to
the previous patch.

## Sources

These are transmitted visible-text estimates per wake, summed over calls
(ASCII/3.7 plus non-ASCII characters), not provider token attribution.
They total 78,856.38; do not scale them into supposedly exact billed tokens.

| Source | Estimated tokens/wake | Share of visible text |
| --- | ---: | ---: |
| Tool schemas | 17,335.1 | 22.0% |
| Replayed tool results | 15,790.6 | 20.0% |
| Taste and agenda | 15,142.8 | 19.2% |
| System | 12,787.7 | 16.2% |
| Events, turns and other input | 8,499.5 | 10.8% |
| Channel history | 3,619.8 | 4.6% |
| Board summary | 3,236.7 | 4.1% |
| Assistant history | 2,444.2 | 3.1% |

Historical instrumentation combines GLOBAL_TASTE, TASTE and AGENDA in
`agenda_taste`, so their individual 24-hour means cannot be recovered.
New tool outputs, counted once rather than on every replay, are led by
thread_read (352,971 estimated tokens), watcher (141,331), thread_list
(89,678), knowledge (75,319) and thread_search (74,634).

## Bounded change and estimate

- Deduplicate schema descriptions already present in the system's Tools
  policy or the history source parameter/result warning. Retain parameters,
  enums, authorization and untrusted-content rules. This removes 656 ASCII
  bytes per call: about 177 estimated tokens/call or 519/wake at this
  window's call count.
- Lower the default reuse cap from 55,000 to 40,000. Fresh requests still
  carry current instructions, preferences, roadmap and board state; older
  history remains available through lookup tools. Keep the environment
  override and existing cache-cost comparison. The production service had
  no `FENNEC_OWNER_MAX_CONTEXT` override when inspected.

Static counterfactual: hold each recorded run's calls and later context
growth fixed. For reused runs whose recorded context plus first-call new
input exceeds 40,000, replace that starting input with the mean fresh
prefix + dynamic input (31,011.51, from 116 fresh runs). Subtract
`max(0, context + message - fresh_input) * calls` from each affected run.
129 runs qualify; the estimated saving is 15,387.77 tokens/wake,
giving **113,046.95 tokens/wake** before the small schema reduction.
Assuming fresh input of 28k–35k gives roughly **110.4k–116.5k**.

This is an estimate, not a post-deployment result or a confidence interval.
The runtime uses estimated new-message size when deciding reuse; this
counterfactual uses recorded first-call input. Changed decisions propagate
to later sessions, and fresh starts can change calls and cache writes.
Lower total input can increase equivalent input cost. The patch does not
cap tokens within a long wake. Even the estimate is above the target.

Reviewed the diff and whitespace only; no compilation, tests or CI wait,
per the thread's delivery instructions. Push does not establish deployment.
Repeat the same production measurement after the deployed revision has
served a full 24-hour window before claiming success.
