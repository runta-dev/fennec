# Thread execution inventory (FEN-931)

`internal/threadscheduler` is now `internal/threadrunner`, and `Scheduler` is
`Runner`. The owner agent selects threads, agents, start times and retries through
thread tools. The runner fulfills persisted run instructions and observes sessions.
It does not allocate runs by scanning requests.

## Removed policy and compatibility

- `board.StartLeftovers`, its periodic call, legacy queued status handling and
  tests that expected background allocation of runs for old requests or replies.
- Readiness-based reassignment to another agent or from the Mac to the cloud,
  `board.ReassignStart`, and tests expecting those automatic substitutions.
- Thirty-minute review-session expiry and its idle-expiry tests. Explicitly done,
  deleted, stopped and superseded sessions still have execution cleanup.
- Old `queue` / `queue-service` commands, `FENNEC_QUEUE_RUN`, `fennec.queue`, the
  legacy service and lock migration, `queue_width`, `last_queue`, archived
  `queues` response fallback, iOS queue preference/cache migration, and the old
  queue-sync log parser. Current thread commands, handles, labels and archives
  retain their existing formats.

Slots, concurrency queues, priority dispatch and request ordering were already
absent from the runner. Removed the obsolete slots/queue fixture from its start
test. Board list sorting is presentation, and build placement is resource
admission for explicit build commands; neither allocates thread work.

## File inventory

Paths below are relative to `internal/threadrunner`; corresponding files moved
from `internal/threadscheduler`. Tests follow the same boundary as their code.

| File | Retained execution responsibility |
| --- | --- |
| `account_ready.go`, `account_ready_test.go` | Validate the selected agent; fail without changing agent or location. |
| `agent_models.go`, `agent_models_test.go`, `model_check_test.go` | Validate explicitly selected models and expose composer choices. |
| `cloud.go` | List, start, query and end herdr-core sessions on the cloud. |
| `thread_session.go`, `continue_thread_test.go`, `followup_test.go` | Locate or resume the thread's session; preserve run fencing and delivery identity. |
| `start.go`, `start_test.go`, `launch_failure_test.go` | Execute assigned runs under start locks, record failures, and recover interrupted starts of the same run. No fresh run or fallback agent is selected. |
| `runner.go`, `runner_test.go`, `quiet_test.go`, `stall_test.go` | Observe authoritative session state, reconcile assigned runs, report stalls, and avoid idle polling. No request scan allocates work. |
| `reclaim.go`, `reclaim_test.go`, `stop_test.go`, `stop_live_linux_test.go` | Fulfill explicit stop/done/delete and supersession; protect active turns. No review idle expiry. |
| `steer.go`, `steer_test.go`, `followup_prompt_test.go` | Deliver follow-ups to an existing session and record consumed message IDs. |
| `question.go`, `question_test.go` | Mirror agent questions and deliver recorded answers. |
| `image_paste.go`, `image_paste_test.go`, `attach_paste_test.go`, `submit_confirm_test.go` | Upload attachments, paste/submit input, and prevent duplicate delivery after ambiguous receipts. TUI input queues are unrelated to thread scheduling. |
| `kimi_ready.go`, `kimi_ready_test.go`, `kimi_default_test.go` | Detect agent input readiness and launch failures. |
| `skills.go`, `skills_agent.go`, `skills_test.go`, `launch_arguments_test.go`, `launch_prompt_test.go` | Prepare the selected agent's launch arguments, skills and thread prompts. |
| `run_handle.go` | Infer current thread identity from terminal labels for short thread commands. |
| `typed.go`, `typed_test.go` | Mirror user input from session logs into the thread with durable cursors. |
| `trace.go` | Record launch timing and failure diagnostics. |
| `patrol.go`, `patrol_test.go`, `patrol_needs_test.go` | Detect stuck or blocked work and notify the owner. |
| `patrol_ended.go`, `patrol_ended_test.go`, `native_wait_test.go`, `native_wait_live_test.go` | Inspect finished turns and native pending work so background waits are not mistaken for abandoned work. |
| `ingestions.go` | Supervise patrols and deliver health findings to the owner. |
| `watchers.go`, `watchers_test.go` | Execute declared observation sources and wake the owner, without starting thread runs. |
| `triggers.go`, `triggers_test.go` | Supervise monitor processes and parse their events. Restarting a monitor process is source maintenance, not a thread retry. |
| `trigger_attachments.go`, `trigger_attachments_test.go` | Import monitor attachments for owner context. |
| `trigger_messages.go`, `trigger_messages_test.go` | Preserve incoming external messages and their provenance. |
| `service_keeper.go`, `service_keeper_test.go` | Adopt the installed binary when the stable link changes. |
| `service_linux.go`, `service_linux_test.go`, `service_path_test.go`, `service_other.go` | Own one resident service with the existing lock, executable path and safe process-only restart. |
| `testdata/*` | Agent transcript fixtures for retained readiness, input and patrol behavior. |

`reclaim_idle_test.go` was deleted. Other tests of removed behavior in
`board/{start,followup,attachments}_test.go` were deleted; explicit follow-up,
retry, stop, receipt fencing and replication coverage remains.

## Callers and service continuity

`internal/cli/board_replication.go` creates the local runner and implements the
Mac executor's list/start/input/stop channel. Other `board_*` files implement
board RPC, replication and presentation, not an independent scheduler.
`internal/cloudops/route.go` resolves explicit session operations.
`cmd/fennec-terminal/main.go` connects `board.Launcher`, the cloud runner,
patrols and owner agents. These execution and Relay channels remain intact.

Keep the `fennec-threads.service` name, `thread-service run` command and
`~/.local/fennec/thread-service/run.lock`. Systemd replaces the same resident,
while the lock also fences detached starts. `KillMode=process` leaves herdr-core
sessions alive. Assigned runs are durable; a service restart cannot consume a
new request or silently retry an uncertain launch. Owner agents resume from
their existing durable state after replacement.

The `queue_service` telemetry event remains a historical analytics identifier,
not an accepted queue command or scheduler compatibility path. The remaining
FEN-879 prompt-test reference records a wording change, not executable fallback.

Before removing session compatibility, live cloud and MacBook terminal listings
were checked on 2026-12-04 after 22:20 (UTC+8). No thread session created before
17:00 (UTC+8) remained. Older live Mac terminals were ordinary shells and an
independent Inkwell session without Fennec thread labels or a legacy run handle.
Old fixture boards with stale running records were not treated as live sessions.

## Verifying Kimi termination on Linux

The opt-in `TestLiveKimiStopProcessTree` regression starts real Kimi processes
in a separate Herdr runtime and temporary board store. It submits mark done
through the board HTTP handler, and exercises the stop and retry transitions
through the scheduler's real cloud executor. No model prompt is submitted.
Each process has an ordinary background child and a detached child that ignores
HUP and TERM. The test checks that the terminal finishes, all three PIDs disappear,
no process retains the terminal's ownership scope, and the board clears the stop
request before completing the transition. Production threads are not modified.

The test skips unless you provide both binary paths.

```sh
fennec-terminal build-exec --platform linux -- env \
  FENNEC_TEST_MODE=1 \
  FENNEC_STOP_HERDR="$HOME/.local/bin/herdr-core" \
  FENNEC_STOP_KIMI="$HOME/.local/fennec/agents/bin/kimi" \
  go test -race ./internal/threadrunner \
  -run '^TestLiveKimiStopProcessTree$' -count=1 -v
```

Use the before and after PIDs in the log to check terminal state and process
ownership. The saved conversation alone cannot tell you if a process is alive.
