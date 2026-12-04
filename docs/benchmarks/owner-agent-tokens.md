# Owner agent tokens (FEN-420)

How many tokens the project channel's owner agent spends per channel
message, and what FEN-420's three savings do to it.

## Run it

```sh
scripts/owner-token-bench.sh            # all scenarios and strategies, simulated (~1 min, no model calls)
scripts/owner-token-bench.sh --quick    # the burst scenario only (what `go test ./internal/agents/owner` checks)
scripts/owner-token-bench.sh --live     # also the real Magpie: 6 messages 30 s apart, old way vs FEN-420 (real tokens)
```

The report is printed and written to `/tmp/owner-token-bench.md`
(`FENNEC_TOKEN_BENCH_OUT`). On the cloud computer the script also reads
Magpie's usage log (`~/.config/magpie/usage.jsonl`, the owner agent's real
calls) and the real board (`~/.fen/board`, prompt sizes before and after).
`FENNEC_TOKEN_BENCH_LEDGER`, `FENNEC_TOKEN_BENCH_BOARD` (a home directory) and
`FENNEC_TOKEN_BENCH_PROJECT` point it elsewhere. The live mode's size is
`FENNEC_TOKEN_BENCH_LIVE_MESSAGES` and `FENNEC_TOKEN_BENCH_LIVE_GAP`.

The code is `internal/agents/owner/tokenbench_test.go`; the replayed channel
day is `internal/agents/owner/testdata/tokenbench/replay-2026-12-01.json` (when
the person posted and when thread events came on the Fennec channel, no
text).

## What it measures

Per owner agent run: input, cache read, cache write and output tokens, model
calls and tool calls, and a cost in **base input tokens**:
`input + r·read + w·write (+ o·output)`, with r, w and o the model's prices
as multiples of its input price. They come from Magpie's `/v1/models`
pricing for `claude/claude-opus-5-5` (on 2026-12-01: r 0.05, w 1.25 for a
5-minute write, o 5; a 1-hour write is 2, Anthropic's ratio, as Magpie lists
no separate price for it). The tables give the cost per channel message
(person's message or thread event), with and without output.

### How the owner agent's calls are cached

The owner agent calls Magpie's chat completions. For `claude/...` models
Magpie runs the real Claude Code (magpie `internal/gateway/claude_subscription.go`):

- Our system prompt is appended to Claude Code's (`--append-system-prompt-file`)
  and our tools are an MCP server in its tool list. Claude Code places the
  cache marks itself, with a **1-hour TTL**; Magpie ignores a client's
  `cache_control` on chat completions. So the stable prefix (Claude Code's
  and our system prompt, the tools) is cached as long as it is
  byte-identical, and nothing we send can add a breakpoint.
- A conversation's next request is matched to the Claude Code Magpie kept
  for it (idle up to an hour, at most 6 idle on the machine), which is told
  only the new messages: it reads its whole conversation from the cache and
  writes only what is new. A fresh conversation reads only the stable prefix
  and writes its whole first message.

### The simulation

`TestTokenBench` runs the real owner agent code (`Runner.answer`: prompts,
reuse decision, tools) on a generated board shaped like Fennec's (225
threads with agent reports, 350 channel messages), against a fake Magpie:

- a scripted model: a person's message asks one of five things (status,
  file a thread, chat, look up a thread, search the history), each a fixed
  sequence of tool calls, a reply and the end (3 calls on average, as
  measured); a thread event gets a reply;
- tokens counted the way Magpie's Claude Code path caches them (above): a
  call that goes on from an earlier one, its cache warm, reads that call's
  prompt and writes the rest; a new conversation reads the stable prefix if
  cached and writes the rest. Token counts are estimates (3.7 bytes per
  English token, one per CJK character). Claude Code's own prefix is set so
  a fresh conversation's stable prefix is the measured 8.5k.
- a simulated clock: a scenario of hours runs in seconds.

The simulated baseline (about 25k base tokens per message) matches what
Magpie's log shows the owner agent spent on 2026-12-01 (27.3k per run,
162 runs).

Scenarios: **burst** (10 messages 1 min apart), **sparse** (6 messages 15 min
apart), **rare** (4 messages 2 h apart), **mixed** (messages and thread
events, two together, one while the agent works), **replay** (the first 60
messages and events of the real channel on 2026-12-01 at their real times).

Strategies: the baseline (before FEN-420: a fresh conversation per message,
the day in the system prompt and the board first, the full board), each
saving alone, all three, the new prompts without reuse, and a long session
that never starts fresh (a reference for "one long session compacted at
500k").

`TestTokenBenchLive` (`--live`) runs a burst against the real Magpie, the
real model on the generated board, the old way and with FEN-420, and
reports the real usage.

## The reuse decision (C*)

reuse ≈ w·m + n·r·C, fresh ≈ r·S + w·D + (n−1)·r·(S+D), so reuse is cheaper while

    C < C* = (r·S + w·D + (n−1)·r·(S+D) − w·m) / (n·r)

with C the conversation's context, S the stable prefix, D a fresh
conversation's first message, m the turn's new message, n model calls per
turn. Tool results and the answer cost the same both ways and cancel; a
fresh conversation's first call reads only S. The runner decides each turn
with the current C (the last call's usage), the cache's age, and running
estimates of S, n and tokens per byte (from its own calls); D and m are the
two prompts it built for this turn. Once the cache has expired (the TTL
less 2 minutes) a turn always starts fresh: rewriting C costs more than
fresh, since C ≥ S + D.

Starting fresh at the first turn past C* is optimal: reuse's cost only
grows with C, and C only grows while the conversation goes on, so a turn
that is cheaper fresh is followed by turns that are too.

Settings (thread service environment): `FENNEC_OWNER_REUSE=off`,
`FENNEC_OWNER_CACHE_TTL` (default `1h`, what Claude Code writes through
Magpie), `FENNEC_OWNER_MAX_CONTEXT` (default 200000, a cap for answer
quality only), `FENNEC_OWNER_PRICES` (`read=0.1,write=1.25,write_1h=2,output=5`,
replaces Magpie's list).

Every run logs its decision and tokens in the thread service log (`owner
agent goes on in its conversation (C … < C* …)`, `owner agent tokens (…)`)
and appends a line to `~/.fen/board/main/projects/<id>/owner-usage.jsonl`.
Its calls carry `X-Magpie-Session: fennec-owner/<project>/<id>`, so
Magpie's log tells its runs apart.

## Results

Measured 2026-12-01 on the cloud computer (`scripts/owner-token-bench.sh`,
then `--live`). Cost = base input tokens per channel message, prompt only
(output is the same either way: about +3.5k with it).

**Real, before FEN-420** (Magpie's log, 178 owner agent runs 05:17 to 08:54
UTC): 2.9 calls per run, cache read 46.4k, cache write 12.2k (all 1-hour
writes), output 1.4k: **26.7k** per run (33.6k with output). The fresh
first call read S = 8.5k (median; 3.6k to 10.3k) and wrote D = 10.0k (4.9k
to 15.2k). Writes are three quarters of the cost.

**Simulated** (cost per message, change against the baseline):

| scenario | baseline | + stable prefix | + compact board | + reuse | all three | long session |
|---|---:|---:|---:|---:|---:|---:|
| burst, 10 × 1 min | 25.1k | 25.1k (0%) | 20.8k (−17%) | 10.1k (−60%) | **9.4k (−63%)** | 9.4k (−63%) |
| sparse, 6 × 15 min | 26.0k | 26.0k (0%) | 21.8k (−16%) | 11.7k (−55%) | **10.7k (−59%)** | 10.7k (−59%) |
| rare, 4 × 2 h | 40.9k | 40.9k (0%) | 36.6k (−10%) | 40.9k (0%) | **36.6k (−10%)** | 43.6k (+7%) |
| mixed, messages + events | 25.0k | 25.0k (0%) | 21.0k (−16%) | 10.2k (−59%) | **9.5k (−62%)** | 9.5k (−62%) |
| replay, real channel day (60) | 27.6k | 27.6k (0%) | 22.4k (−19%) | 11.0k (−60%) | **10.4k (−62%)** | 16.1k (−42%) |

**Live** (real Magpie and model, generated board, 5 messages 20 s apart):
before 49.6k per message (5 fresh runs, 22.4k written each), FEN-420 20.9k
(**−58%**; the first run fresh, then 4 reused turns writing 0.4k to 2.3k
each, reading the whole conversation from the cache). The generated board
is bigger than Fennec's, so both sides are higher than the simulation.

Notes:

- **Stable prefix** saves nothing measurable within a day: the prefix was
  already cached (the first call reads 8.5k). Only the date in the system
  prompt's example changed it, once a UTC day per project (one rewrite of
  S, ≈17k base tokens a day). It can't add cache breakpoints: Magpie
  ignores the client's `cache_control` on chat completions and Claude Code
  places the marks. Claude Code's own system prompt also carries the date.
- **Compact board**: Fennec's real board 1.6k → 0.8k tokens (−49%); a fresh
  first message there 6.7k → 5.9k. On the 225-thread generated board 4.6k
  → 2.6k.
- **Reuse** is where the saving is: a fresh conversation writes its whole
  first message at 2× every time; a reused one writes only the new message
  and reads the rest at 0.05×. On 2026-12-01 93% of the channel's gaps were
  under 5 minutes and 99% under an hour.
- **Long session** without a cost check is worse in the replay (−42% vs
  −62%): its context keeps growing and every call reads it. With caches
  cold (rare) it rewrites the whole conversation (+7%).
- **C\***: with the real runs' S, D, n (and m from the benchmark), C\* =
  **146k** tokens at the medians, 32k to 318k over their spread; with the
  benchmark's FEN-420 prompts 118k (56k to 227k). The request's example
  prices (r 0.1, w 1.25) would give 57k and 46k: Magpie lists the cache read
  at 0.05 and Claude Code writes at the 1-hour price, which move C\* up.
- **5-minute vs 1-hour cache**: for sparse messages (15 min apart) the hour
  wins by far (10.7k vs 22.9k per message with FEN-420: past 5 minutes
  everything is cold). For bursts the 5-minute write's lower price wins
  (7.1k vs 9.4k), and the replayed real day comes out even (10.3k vs
  10.4k). Claude Code chooses the TTL (Magpie's Claude setting, for every
  Claude Code session), so this stays a Magpie setting; the hour suits the
  channel's sparse hours, and costs nothing over the real day.

## GPT-6-Astra vs Opus 5.5 (FEN-485, 2026-12-02)

The owner agent now picks its model by provider (Codex > Claude > others,
`board.ProviderOrder`), so it runs on `codex/gpt-6-astra`. Live run,
`FENNEC_TOKEN_BENCH_LIVE=1 go test ./internal/agents/owner -run '^TestTokenBenchLive$'`
(6 messages 30 s apart on the generated board, FEN-420's savings, real
Magpie, each model pinned):

| model | runs (reused) | calls/msg | prompt/msg | read/msg | write/msg | output/msg | $/msg (API list price) | s/msg |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| codex/gpt-6-astra | 6 (5) | 3.3 | 113.2k | 106.9k | 0 | 0.1k | $0.175 | 12.1 |
| claude/claude-opus-5-5 | 6 (5) | 3.3 | 179.0k | 171.2k | 7.7k | 0.6k | $0.107 | 9.3 |

- **Tokens: −37% prompt, −83% output on Astra.** Through Magpie Opus runs
  inside the real Claude Code, whose own system prompt and tools are part of
  every prompt; Astra gets only ours (plus Codex's ~4k instructions).
- **FEN-420 still works:** 5 of 6 turns went on in the conversation on both.
  Codex caches the prefix by itself: no cache writes (`cache_write_tokens`
  0, new tokens are billed as input), so `implicitCache` sets its write
  price to 1×; C\* came out 49k–63k on Astra (166k on Opus) because its
  fresh conversation is smaller.
- **Cache lifetime:** a Codex conversation's cache was still read after 6
  and 12 minutes idle and 45 minutes idle;
  `codexCacheTTL` keeps reuse within it.
- **Dollars** are what the tokens would cost on the API at Magpie's list
  prices (Astra's input is 2.5× Opus's). Both run on subscriptions, so what
  counts is the allowance: the owner agent moves to the provider with room.
- **Latency:** Astra is ~3 s slower per message here (12.1 s vs 9.3 s; with
  the reply tool, 4–6 s for a plain answer vs 2–3 s on Opus).
