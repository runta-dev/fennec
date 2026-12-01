# Owner agent response time: Grok 4.7 (Cursor) vs GPT-6-Astra vs Opus 5.5 (FEN-485, #858, 2026-12-02)

Reproduce: `scripts/owner-latency-bench.sh --reference` (~45 min, real tokens). Raw samples:
[2026-12-02-owner-latency-samples.txt](2026-12-02-owner-latency-samples.txt) (one line per message, ping and first-token replay).

**Setup.** Models (exact Magpie ids, provider in front): `cursor/grok-4.7@256k` (Cursor; `grok/grok-4.7` is the Grok
provider, signed out, not used), `codex/gpt-6-astra` (Codex), `claude/claude-opus-5-5` (Claude Code). The real owner
agent (`Runner.answer`, same system prompt, tools, FEN-420 reuse) on scratch copies of the generated 225-thread bench
board, the real Magpie on the cloud computer, each model pinned. No real channel, knowledge or agenda touched; the
production model choice unchanged. 6 rounds; each round every model gets the same 3 messages (plain question; a tool
task that files a thread; a thread lookup), model order and task order rotated per round. The first message of a round
is **cold** (fresh conversation), the next two come 15 s after the previous run ended and go on in it (**warm**;
reused 12/12 on every model). Every model call goes through a recording proxy.

**What is measured.** *Answer* = the person's post → the owner agent's first post in the channel, i.e. what the person
waits for. It includes every model call and every tool before the post (thread_search, thread, thread_read; tools run
in process, ~30 ms per message in all). The runner's own overhead before the first request (3–27 ms, cold board
render included) is reported separately and is not model latency.

## Answer time (s)

| model | phase | n | failed | mean | median | p95 |
|---|---|---:|---:|---:|---:|---:|
| Grok 4.7 (Cursor) | cold | 6 | 0 | 16.44 | 14.40 | 28.02 |
| GPT-6-Astra | cold | 6 | 0 | 10.00 | 7.36 | 18.07 |
| Opus 5.5 | cold | 6 | 0 | 9.28 | 9.44 | 12.76 |
| Grok 4.7 (Cursor) | warm | 12 | 0 | 15.25 | 14.01 | 23.63 |
| GPT-6-Astra | warm | 12 | 0 | 8.96 | 7.96 | 14.94 |
| Opus 5.5 | warm | 12 | 0 | 6.65 | 6.07 | 9.79 |

No failures or timeouts (5 min limit). p95 of n=6 is the maximum.

## Where the time goes

| model | per model call (median s) | calls/msg | output chars/msg (median) | ping (median / p95 s) | first token, any (s) | first answer token (s) | posts/msg |
|---|---:|---:|---:|---:|---:|---:|---:|
| Grok 4.7 (Cursor) | 4.85 | 3.5 | 1246 | 3.24 / 16.03 | 1.86 | 4.16 | 1.17 |
| GPT-6-Astra | 3.58 | 3.3 | 186 | 1.41 / 2.60 | 2.36 | 2.36 | 1.00 |
| Opus 5.5 | 3.00 | 3.3 | 1359 | 2.28 / 4.39 | 3.87 | 3.87 | 1.00 |

- *ping*: one tiny call without our prompt or tools: provider + wrapping floor. *First token*: the round's first real
  request replayed with streaming (the owner agent's own calls don't stream); "any" counts reasoning text.
- Output chars include reasoning text and tool arguments. Astra writes ~7× less yet is slower per call than Opus:
  its time is not output length. Grok streams reasoning at 1.9 s but its answer starts at 4.2 s: Cursor's wrapping
  (its own agent, dynamic tool catalog, reasoning first) costs ~2 s a call, and its ping has a 16 s tail.
- Model calls are ~99.7% of a run on all three; network/runner time outside the calls is ~0.03 s per message.

## Per task, median answer (s)

| model | plain cold | plain warm | tool cold | tool warm | lookup cold | lookup warm |
|---|---:|---:|---:|---:|---:|---:|
| Grok 4.7 (Cursor) | 9.75 | 10.26 | 14.40 | 14.01 | 14.71 | 20.71 |
| GPT-6-Astra | 4.85 | 7.13 | 13.25 | 10.97 | 7.36 | 6.11 |
| Opus 5.5 | 5.14 | 4.41 | 11.01 | 8.47 | 9.44 | 6.07 |

(cold n=2, warm n=4 per cell.) Grok once (r0 lookup, warm) posted 4 times and its run took 66 s; its first post came at 16 s.

## The earlier 6-message run, again (reference)

`TestTokenBenchLive`, 6 messages 30 s apart, mixed questions, s/msg = whole run per message:

| model | runs (reused) | calls/msg | prompt/msg | s/msg (2026-12-02 01:00 UTC+8) | s/msg (now) |
|---|---:|---:|---:|---:|---:|
| Grok 4.7 (Cursor) | 6 (5) | 3.2 | 33.4k* | – | 17.6 |
| GPT-6-Astra | 6 (5) | 3.2 | 107.6k | 12.1 | 16.1 |
| Opus 5.5 | 6 (5) | 4.0 | 219.9k | 9.3 | 15.1 |

*Cursor reports partial usage through Magpie (0 on small calls), so Grok's token figures are a floor.
The order Opus < Astra reproduces, but not the 3 s gap: today it was 1 s, both slower (n=6 per model, one run each:
one long answer moves the mean by seconds). The 18-message rotated run above is the better estimate: Opus is ~1.9 s
faster at the median warm, ~equal cold (Astra 7.4 vs Opus 9.4 median, Opus better at p95).

## Reading

- For response time: **Opus 5.5 ≤ GPT-6-Astra < Grok 4.7 (Cursor)**. Astra is ~2 s slower than Opus on warm turns
  (each of ~3.3 calls is ~0.6 s slower: Codex's per-call latency, not output). Grok through Cursor is ~2× Opus on
  every task and has the worst tail.
- Recommendation: keep the production order (Codex first) for quota; the cost is ~2 s per warm answer. If response
  time should outweigh quota, Opus is the faster choice while Claude has allowance. Don't add Grok via Cursor as an
  owner model: slowest, longest tail, under-reported usage, and once it posted 4 times for one question.
