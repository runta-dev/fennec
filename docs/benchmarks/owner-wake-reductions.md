# Owner wake input reductions (FEN-525)

Matched live replay reduced mean total input from **114,140 to 78,424 tokens
per wake (31.3%)**. This includes cache reads and cache writes, not just uncached
input. These are provider usage readings through the real Magpie connection.
They are **not** a new 24-hour production average replacing FEN-519's 141,018.

## Matched wake types

Each row replays one frozen real wake three times per implementation, always
fresh, on `claude/claude-opus-5-5`. The combined row weights the five types equally.

| Wake type | Runs before / after | Mean input before | Mean input after | Reduction |
|---|---:|---:|---:|---:|
| Human message | 3 / 3 | 129,616 | 96,297 | 25.7% |
| Thread event | 3 / 3 | 80,722 | 33,719 | 58.2% |
| Work session | 3 / 3 | 156,349 | 123,676 | 20.9% |
| Demand review | 3 / 3 | 163,434 | 104,133 | 36.3% |
| Routine review | 3 / 3 | 40,580 | 34,298 | 15.5% |
| Combined | 15 / 15 | 114,140 | 78,424 | 31.3% |

Three repetitions of one message are a small controlled sample, not fifteen
independent production workloads. Model tool choices still vary. In particular,
work sessions remain above 100k and the reduction is not 30% for every type.
Production wake mix and reused sessions must be examined separately.

## Changes and attribution

- The shared system policy is consolidated in `prompt.go`. Repeated tool/policy
  explanations are shortened; the agenda format, authorization, review behavior,
  original-request preservation, routine protocols and FEN-520 dispatch guidance
  remain. Fixed prefix estimates in the replay fell from 19,040 to 13,399 text
  tokens (29.6%): system 11,636 to 6,544, schemas 7,404 to 6,855. Estimates use
  ASCII/3.7 plus non-ASCII characters; they exclude hidden provider instructions.
- Continued conversations send only changed fixed notes. Snapshots compare the
  complete source, so changes beyond the existing excerpt boundary still trigger
  an update and a full-read pointer. Deletions, empty notes, multiple changes and
  global preferences have regression coverage. The existing excerpt limit is not
  lowered. Isolated single-note edits of the frozen knowledge sent 1,294 / 1,974 /
  1,918 estimated tokens for GLOBAL_TASTE / TASTE / AGENDA, instead of 5,136 for
  all three: 74.8% / 61.6% / 62.7% less. These text estimates are separate from the
  fresh-session live replay above; their savings are not added to its percentage.
- Newly returned tool results are measured by tool name, including errors: calls,
  bytes, estimated tokens, largest output, and coverage. This complements the
  existing repeated-input component totals. Baseline replay observed thread reads
  of 1.7–2.0k estimated tokens; full knowledge reads reached 3.2k. The targeted
  `thread_read view=latest` retains the original request, latest report and every
  subsequent message. Older reports and run chronology remain in `view=full`, the
  default. Neither view truncates report content; both paginate. The sampled
  threads have little old history, so their tool-output savings are modest.
  No `history_read` result occurred in this sample: its limits are unchanged.
- A text-only first pass averaged 107,828 input tokens (5.5% below baseline):
  extra tool rounds offset much of the smaller prefix. Explicit `finish` addresses
  the redundant model request after final actions. The model puts it last in the
  final batch; it is not automatic termination on every post. Errors, refused
  review buttons and uninspected lookup results cancel it and return control to
  the model. All results remain in the transcript. Pending result bytes are
  conservatively included in the reused context estimate. Interruption handling,
  reuse price rules, TTL, model selection and Magpie's warm pool are unchanged.

The 31.3% result includes explicit completion; it must not be attributed solely
to shorter wording. A quiet wake needing no action still takes one model call.

## Reproduction and artifacts

The JSON reports were generated with the same `owner-usage` command as production:

```sh
fennec-terminal owner-usage -project fennec-c98514 -home REPLAY_HOME -window 24h
```

`REPLAY_HOME/.fen/board/main/projects/fennec-c98514/owner-usage.jsonl` contains the
corresponding `*-runs-*.jsonl` artifact. Reports and per-run provider usage:

- `owner-wake-reduction-before-2026-12-02.json`
- `owner-wake-reduction-after-2026-12-02.json`
- `owner-wake-reduction-before-runs-2026-12-02.jsonl`
- `owner-wake-reduction-after-runs-2026-12-02.jsonl`

Live harness (requires a frozen board and real Magpie; consumes model allowance):

```sh
FENNEC_OWNER_REPLAY_HOME=/path/to/frozen-home \
FENNEC_OWNER_REPLAY_PROJECT=project-id \
FENNEC_OWNER_REPLAY_OUTPUT=/path/to/usage.jsonl \
FENNEC_OWNER_REPLAY_SAMPLES=3 \
go test ./internal/agents/owner -run '^TestOwnerWakeTokenReplay$' -count=1 -timeout=30m -v
```

The harness selects the latest archived message of each type, truncates channel
context at that message, and copies project/knowledge/history state into a fresh
temporary home for every run. It uses the production model/tool loop, but no thread
scheduler or ingestion supervisor is running for those copies. Tools cannot
launch real request agents or deliver copied-channel posts externally. It sends
text only, without image payloads. The board is a common frozen snapshot, not a
reconstruction of each historical moment. Replays and knowledge-delta probes are
opt-in and skipped by normal tests. Raw prompts remain private in the session
workspace; repository artifacts contain usage metadata only.

## Validation and provenance

- Existing owner and terminal CLI tests pass, including interruption, thread
  events, Magpie-only routing, knowledge, tools, reuse and token benchmarks.
- `go test -race ./internal/agents/owner ./cmd/fennec-terminal -count=1` passes.
- `make check` passes (vet, formatting, English-source and localization checks).
- `FENNEC_LIVE_OWNER=1 ... TestLiveOwnerOnItsModel` passes against real Magpie:
  post, thread, knowledge, watcher, agenda, quote reply and image behavior,
  including continued conversations after explicit completion.
- `make test-owner-performance` passes all three strict runs. Each uses nine
  samples; median wake-to-request-sent was 1.919 / 1.898 / 1.964 ms, with
  post-to-request-sent 5.767 / 6.385 / 6.398 ms. This is the cloud-local Go
  preparation boundary with a test gateway, not end-to-end model response time.
  Host CPU busy was 11% / 14% / 9%, steal 0%, eight CPUs available.
- Before source: `df3030838d86bcff88ae287a5adedaf44e8e9242`, already containing
  FEN-520 `14ebd92a` and `143e0a5f`. Measured after source: the FEN-525 patch
  initially committed as `5ccbedb4`, then rebased as `e929d51a` onto concurrent
  main changes. Its scheduling/dispatch logic was not changed. Rebase also
  integrates FEN-527's additional needs-you context, which was not present in
  either measured replay variant; do not attribute its added input to FEN-525.
- Token measurement windows: 2026-12-02 09:29–09:36 (UTC+8) before and
  09:44–09:48 (UTC+8) after; individual UTC start/finish timestamps are in JSONL.
  Latency checks ran at 09:51 (UTC+8). The knowledge probe ran afterward against
  the same frozen data and is a text estimate, not a provider call.
- Client: cloud-local Linux 6.12.8 host `runta`, Go 1.27.1 linux/amd64.
  Physical client location and upstream network/provider are unverified.
  No Mac client or Singapore-to-server timing is measured.
- Server: local Magpie at loopback port 3425, version `0.1.4177-runta.7`;
  model `claude/claude-opus-5-5`. Upstream hosting provider/region/zone are unknown.

After deployment, use a deployment-bounded production window and compare
`model_wake/...` groups, reuse proportions and model-call counts. A mixed rolling
24-hour window includes the old binary and FEN-520's changed wake distribution;
it is not a valid independent before/after measurement of this patch.

## Cloud deployment

Deployed `e929d51a56e62fc25711bcde94152f90b1a86721` at approximately
2026-12-02 10:08 (UTC+8), built from a clean Git archive with
`CGO_ENABLED=0 go build -trimpath -ldflags='-s -w'`. Rebased owner/CLI tests and
`make check` passed. The systemd thread service was active and its running
executable matched the built SHA-256:
`d3c0416378188bb8d925919a5d3c0949044dbaa24fc66ba3953041415d8362f8`.
The digest directory contains `source.txt` recording the source commit. No
native client code changed in FEN-525; deployment is the cloud thread runtime.

A concurrent clean deployment subsequently advanced the service to `db31d556`,
a descendant of `e929d51a` with identical owner/terminal CLI sources and a
FEN-527 state-compatibility fix. That newer service was retained. Its first
observed Fennec thread-event wake, at 2026-12-02 10:10 (UTC+8), used 37,966
prompt tokens in one model call, with one post and one finish; new tool-result
coverage was present. This single organic wake is only a deployment smoke check.
Its preparation took 20.23 ms after service replacement, not directly comparable
to the controlled warm fixture.

The exact rebased `e929d51a` archive also passed three strict nine-sample latency
runs after integration: wake-to-request medians 3.769 / 3.094 / 3.491 ms;
post-to-request medians 8.249 / 7.012 / 7.498 ms. They include FEN-527's additional
context read. Host CPU was 6% / 7% / 7% busy, zero steal, eight CPUs; same
cloud-local test-gateway boundary, measured around 10:15 (UTC+8). The original
1.9 ms results above describe the isolated FEN-525 patch before that integration.
