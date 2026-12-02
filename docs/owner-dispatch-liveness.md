# Owner dispatch liveness

Dispatch pacing uses the best readable account among the project's configured
agents, including single-agent mode. It does not use the owner model's allowance
as a cap. Owner model selection independently skips providers whose readable
accounts are all tight and retains its existing failure fallback.

The agenda scheduler checks each project once a minute. Unfinished, unthreaded
leaf items in Now or Next are candidates; an unexpanded Next milestone counts
as one. Completed subtrees, linked items and bare upkeep headings do not count.
Thread search and dependency checking remain the owner's responsibility before
creation: this cheap signal indicates candidates, not guaranteed executable work.

Plenty targets three independent working threads; normal or unknown targets one;
tight targets zero proactive threads. These are refill targets, not hard limits on
user requests. Three makes the existing "several in parallel" policy measurable
without assuming all agenda items can run independently. Review does not occupy
working capacity. Decisions and credentials block their dependent work only.

After spare capacity and candidates coexist for ten minutes, the scheduler wakes
the owner even without new events. Ten minutes reuses the existing work-session
minimum gap; the one-minute check gives a normal detection bound of eleven
minutes. Existing change settling does not delay the capacity check. The owner
must dispatch independent work, break down Next milestones, promote already
approved work when Now is exhausted, and replenish Next within the existing Goal.
Permissions and approval for direction changes still apply.

The idle clock survives service restarts and owner wakes. It resets only when
there are no candidates, quota is tight, or the target is filled. A pending agenda
wake is not duplicated; after it is consumed, unused capacity triggers another
wake subject to the existing minimum gap. This detects failure to dispatch rather
than hiding it by resetting the clock whenever a wake is sent. It cannot guarantee
model success, agent availability, or the absence of real dependencies.

## Observable state

Read `agenda.dispatch` in each project's
`~/.fen/board/main/projects/<project>/watcher-ledger.json`:

- `checked`: last cheap check (also detects a stopped scheduler).
- `quota`, `capacity`, `running`, `candidates`: current dispatch inputs.
- `idle_since`, `idle_seconds`: continuous underfilled time while candidates exist.

`agenda.sessions[].why` records `unused dispatch capacity` for a refill wake, and
the normal service log records the same reason. These fields are persisted once
per check; calculating them makes no model call. The prompt carries the inputs
and elapsed idle time. Operators should inspect both `checked` freshness and
`idle_seconds`; a stale check is not proof that a project is healthy.

## Regression coverage

`TestWorkSessionDispatchesWithoutChanges` uses a tight Claude account, a plentiful
Codex account, zero working threads, a review thread and an unexpanded Next
milestone. It asserts a plentiful wake at ten simulated minutes without an event,
restart persistence, pending-wake deduplication, retries and eventual metric reset.
Other cases cover project pool restrictions, single-agent mode, signed-out
providers, tight quota with zero working threads, partial/full capacity, English
and Chinese agenda sections, linked children and completed subtrees.

Run `go test -race ./internal/agents/owner ./internal/board`.
