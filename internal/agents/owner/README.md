# Owner agent (`internal/agents/owner`)

Each project's owner agent: it answers the person in the project's channel,
files and steers threads, and acts on thread events and ingestion findings.
Its model calls go through Magpie only (FEN-314). It is a module of its own
(FEN-443); the queue service hosts it but doesn't reach into it.

## The interface with the queue service

```go
// cmd/fennec-terminal, `queue-service run`:
owner.Start(ctx, owner.Deps{Board: store, Ingestions: supervisor})
supervisor := &ingestion.Supervisor{Sink: queuescheduler.BoardSink{Store: store, Body: owner.HealthBody}}
```

- **In:** `Deps.Board` (`board.go`) lists every board read and action the
  owner agent uses, grouped as `ChannelBoard`, `ThreadBoard`, `WatcherBoard`, `KnowledgeBoard` and
  `IngestionBoard`. `board.Store` implements it. `Deps.Ingestions`
  (`IngestionControl`) is live control of the ingestions: status, restart,
  probe.
- **Events** reach it as channel messages on the board: the person's posts,
  thread events (`board.Store.NoteMainEvents`, called by the runner on every
  board change) and ingestion findings (`board.Store.WakeOwner`, from the
  supervisor's sink and the board patrol). The runner wakes on
  `board.MainChanged()`, inotify on the channels (`watch_linux.go`) and a
  1 s fallback poll.
- **Out:** `HealthBody`, the text of an ingestion health wake, which the queue
  service's sink posts.
- Settings come from the environment (`FENNEC_OWNER_REUSE`, `FENNEC_WATCHER_REVIEW*`,
  `FENNEC_OWNER_CACHE_TTL`, `FENNEC_AGENDA*`, `FENNEC_OWNER_MAX_CONTEXT`, `FENNEC_OWNER_PRICES`;
  see `cost.go`).

`boundary_test.go` keeps it that way. This package imports only the board and
the ingestion types from Fennec. Only `cmd/fennec-terminal` imports this
package. A new board call means a new method on `Board`.

## Layout

| file | what |
|---|---|
| `service.go` | `Start`, `Deps`: the entry point |
| `board.go` | `Board`: what it needs from the board |
| `runner.go` | per-project loop, wake triggers, prompts (system prompt, events, follow-ups) |
| `direct.go` | one run: the model/tool loop, interrupts, usage accounting |
| `session.go`, `cost.go` | conversation reuse by cost (FEN-420) |
| `magpie.go` | the Magpie-only model client |
| `model.go` | which model a run takes: `OwnerModels` in `OwnerModelOrder` (Claude > Codex > others, #944; its own order, not the Usages tab's `board.ProviderOrder`), skipping a tight allowance, an unlisted or failing model (FEN-485) |
| `tools.go` | `post`, `thread` |
| `threads.go` | `thread_search`, `thread_list`, `thread_read` |
| `history.go` | `history_list`, `history_read`, `history_grep` |
| `ingestions.go` | `ingestion` tool, findings and review prompts, `HealthBody` |
| `watchers.go` | `watcher` tool: watchers it declares, proposal cards (FEN-441) |
| `watchreview.go` | watcher ledger and the event-driven watcher review (FEN-442) |
| `knowledge.go` | `knowledge` tool: the project knowledge, the shared GLOBAL_TASTE (all projects), TASTE.md, AGENDA.md |
| `agenda.go` | work sessions on AGENDA.md paced by quota, Focus triggers, agenda cards (`agenda` tool) (FEN-471) |
| `usage.go` | the subscriptions' quota (level and Quota line) from the board's Magpie reading, `Board.SubscriptionUsage` (FEN-471, FEN-472) |
| `watch_*.go` | channel file watch |

## Checks

```sh
go test ./internal/agents/owner              # includes the quick token bench
scripts/owner-token-bench.sh                 # full token benchmark (docs/benchmarks/owner-agent-tokens.md)
FENNEC_LIVE_OWNER=1 go test ./internal/agents/owner -run Live -v   # real Magpie
```
