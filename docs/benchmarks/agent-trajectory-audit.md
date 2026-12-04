# Owner and worker trajectory audit (FEN-591)

Evidence cutoff: 2026-12-02 17:40 (UTC+8). This is a retrospective of
retained project data, not a claim that every historical model request survived.
The full user-facing report is in the project's knowledge bundle under
`agent-trajectory-audit.md`.

## Coverage and method

The project retained 386 requests preceding FEN-591. Their run/session IDs were
joined to Claude, Codex and Antigravity native logs by workspace and initial
request. Structured records were scanned for inputs, tools, responses, errors,
compaction and usage. 382 requests had matching trajectories; FEN-3, FEN-283,
FEN-543 and FEN-573 did not. Of 247 requests updated since 2026-11-30 00:00
(UTC+8), 244 had matches. FEN-283 used Inkwell; FEN-585 used Antigravity and was
included despite the original request emphasizing Claude and Codex.

Deep review covered the reported incidents and cost/recovery outliers; the
mechanical scan is not equivalent to a semantic review of every line. Missing
records are not evidence of inactivity. Gateway copies and forked/replayed
history are not added to native worker totals. No raw credentials, device
login codes, tool outputs or cross-project transcripts are published here.

Archived channel files plus the current channel yielded 1,681 unique messages:
431 human, 724 owner, 462 system and 64 agenda, from 2026-12-01 01:54:50 to
2026-12-02 17:39:39 (UTC+8). Earlier channel history was not fully available.

Owner usage covers 564 runs and 1,442 calls beginning 2026-12-01 17:02:19
(UTC+8). 295 runs have exact wake provenance, 235 historical labels are
inferred and 34 remain unknown. Twelve recoverable native gateway transcripts
contain owner material starting at 2026-12-02 15:16:01 (UTC+8); these include
duplicated history and cannot be equated to twelve runs or full run coverage.
Historical system prompts, tool schemas and full request/result payloads lack
a unified durable run ledger. Usage alone cannot reconstruct them.

## Findings, ordered by expected benefit

1. **Reassess manual prerequisites before asking for more human work.**
   FEN-538 channel #1669 asked for a second credential copy at 17:29:36;
   #1670 records the person's `cannot` at 17:30:10; #1671 asks which upload
   step failed at 17:30:21. All times are 2026-12-02 (UTC+8). This was not an
   unanswered timed reminder: the event explicitly instructed the owner to
   ask what blocked the person. #1672 and #1673 reject the prerequisite twice.
   FEN-556 also proposed a separate secrets service before the person pointed
   to existing Runta secrets (#1518). Confirmed lower bound: two threads.

2. **Preserve verification boundaries in acceptance summaries.**
   FEN-538 #1668/#1674 described login as available based on reaching the
   authorization page. At 17:38:51 the worker still read a deployment contract
   refusing session admission without token custody; at 17:39:12 it started
   the decoupling patch. A redirect is not a completed login callback.
   FEN-559's 15:04 report explicitly excluded desktop interaction acceptance;
   #1587 at 16:43 reported blank rendering/input capture. Conversely,
   FEN-556's 14:01 report explicitly said it had not pushed or installed: this
   audit does not classify that as a fabricated push. Times: 2026-12-02 (UTC+8).

3. **Distinguish invisible progress from inactivity.**
   FEN-585 opened at 17:12:38; #1679 asked for status at 17:35:52, 23m13s later.
   The native Antigravity transcript has progress at 17:27:40 (step 143),
   17:30:56 (162), 17:31:58 (167), 17:34:52 (179, pushed `f66382a4`) and
   17:35:02 (181). The thread still contained only the request before the
   person's follow-up. #1680 therefore incorrectly described the worker as
   still investigating without a conclusion. Times: 2026-12-02 (UTC+8).
   A nonterminal thread-progress path is a proposed protocol/UI change, not
   implemented here. `thread reply` releases the execution slot and must not
   be repurposed as a heartbeat.

4. **Escalate recovery when the failure condition does not change.**
   FEN-540's native Claude session ended with the same interactive-initialize
   502 at 16:15:29, 16:32:15, 16:46:19, 16:57:15, 17:13:11 and 17:24:08:
   six failures spanning 68m39s. #1663 at 17:28:35 confirms six no-progress
   turns and two patrol nudges in the current run. Times: 2026-12-02 (UTC+8).
   Cross-run error fingerprints, progress-based resets and checkpoint-aware
   recovery remain proposals. FEN-580's owner-reply retry is a different path.

5. **Do not turn an implementation guess into a delegated requirement.**
   FEN-559 requested an Errand reference, but the 13:49 delegation prescribed
   inline interaction and a separate expanded window, reinforced at 15:04.
   #1559, #1587 and #1594 then corrected the interaction, culminating in
   read-only inline preview and a full-screen interactive desktop. Times:
   2026-12-02 (UTC+8). Later refinements to FEN-556's Other field differ from
   its original request and should not all be labeled prior violations.

6. **Keep recommendation criteria stable.**
   Naming discussion #1655, #1658, #1660 and #1662 changed the first choice
   four times between 17:25:44 and 17:28:20, 2026-12-02 (UTC+8). Some changes
   followed explicit new priorities; the problematic part was reversing a
   categorical claim about Services without preserving the criteria. No
   naming/product change is made by this audit.

7. **Reduce low-action review wakes using evidence, not arbitrary intervals.**
   Of the 271 post-FEN-525 runs with tool-result coverage, 25 invoked only
   `finish`; 14 of 20 pure routine-review runs did so. Those 14 consumed
   1,130,707 prompt tokens. Examples: #1498 at 15:23:30 (160,063), #1623 at
   17:04:15 (133,555), #1681 at 17:36:12 (61,590), 2026-12-02 (UTC+8).
   No action is not proof of no value. Removing all 25 would be an upper bound
   of 4.9% prompt / 4.7% normalized equivalent input in this window, not an
   achieved saving. Shadow evaluation of evidence-based deduplication is
   proposed; thresholds and scheduler behavior are unchanged.

8. **Bound reads and waits.** FEN-556 had truncation markers in 78/514 tool
   results; FEN-559 had 69/538. FEN-556's first four large reads were already
   truncated. FEN-532 issued 58 `write_stdin` calls, 33 with a one-second wait,
   among 252 function calls from 10:56:27 to 12:32:09, 2026-12-02 (UTC+8).
   FEN-472 contains unbounded cross-SSH screenshot polls; its existing
   playbook documents an empty-path loop lasting approximately two hours.
   That duration is prior evidence, not a new timing measurement. Repeated
   tests after genuine edits are not automatically wasted tests.

9. **Correct conflicting current knowledge.** The owner architecture note's
   summary and Where paragraph still directed agents to Codex-first
   `board.ProviderOrder`, despite its current section and source using
   Claude-first `OwnerModelOrder`. The knowledge entry was corrected in place.

## Token accounting

All numbers include repeated context; they are not unique text volumes,
subscription allowance or dollars. Input/cache semantics differ by provider.

| Owner window | Runs | Prompt mean | Prompt median | Calls/run | Equivalent input mean |
| --- | ---: | ---: | ---: | ---: | ---: |
| All retained usage to cutoff | 564 | 145,962 | 119,935 | 2.56 | 36,013 |
| 2026-12-02 10:08 to cutoff (UTC+8) | 271 | 147,069 | 112,570 | 1.94 | 33,005 |

All-window totals: 82,322,695 prompt, 76,027,763 cache-read, 5,936,477
cache-write, 358,455 uncached input, 814,035 output. Models: 333 recorded Opus
runs, 34 Astra, 197 unrecorded. The post-deployment cohort has 229 reused runs.
FEN-525's 31.3% matched replay saving remains valid for that experiment; it
does not establish a production mean below 100k. The changing workload,
call count and reuse mix prevent a causal before/after claim here.

| Codex thread at cutoff | Cumulative input | Cached input | Output | Tool calls |
| --- | ---: | ---: | ---: | ---: |
| FEN-538 | 55,452,062 | 54,190,208 | 222,490 | 561 |
| FEN-556 | 53,468,742 | 52,231,424 | 257,543 | 534 |
| FEN-559 | 54,202,098 | 52,937,856 | 211,186 | 553 |

These Codex values come from the last `token_count.info.total_token_usage`
before cutoff, not sums of cumulative counters. Gateway replay copies are
excluded. Truncation counts inspect tool-result envelopes; command strings
containing test names are not counted as executed tests.

## Reproduction and remediation

Use `fennec-terminal owner-usage -project fennec-c98514 -window 720h -until
2026-12-02T17:40:00+08:00 -infer` for the retained usage, and add `-from
2026-12-02T10:08:00+08:00` for the post-deployment cohort. Exact sources are
the project's `owner-usage.jsonl`, deduplicated channel/day message files,
request JSON run mappings, and agent-native JSONL logs. Keep raw logs private.

This change updates the generic cannot-event guidance and owner instructions:
check existing authorized setup before requesting manual work; reassess a
cannot response; preserve original/reference behavior; explain changed
recommendation premises; separate push/deployment/journey evidence; inspect
activity before calling work stalled; change approach after repeated failures.
It does not change retry counts, scheduling thresholds, product names,
credential storage or automatic acceptance permissions.

Validation: board/owner race suites pass; the existing exactly-once form test
checks the new guidance. `TestLiveOwnerCannotReassessesSatisfiedSetup`, run
at 2026-12-02 18:07:47 (UTC+8), passed against Opus in 7.84 seconds: one model
call, two tools, 26,402 prompt tokens and 325 output tokens. The owner withdrew
the duplicate-secret prerequisite without another troubleshooting form.
This is one isolated behavioral sample, not a guarantee against future errors.
English/localization checks also pass. Deployment evidence is recorded in the
project knowledge report after installation.
