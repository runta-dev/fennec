# Service setup follow-up

FEN-563 extends the existing Task recovery builtin (`board-patrol`). The
five-minute local scan includes active external-service monitors with `reauth`,
`disconnected`, or `error` connection states, even without running sessions.
The existing three-second request loop also watches connection-file stamps,
including legacy `integrations.json` references to active monitors. API updates
through `UpdateWatcher` check immediately. It does not add another builtin or
change the service's own polling cadence. A legacy pending personal login and a
healthy bot connection are independent: neither clears the other's requirement.
Process health and startup errors never infer an authentication state.

The first observed failure schedules one quiet owner wake with all due services.
Delivered reminders repeat after 24 hours, then 48 hours, then every seven days.
The owner records delivery using `post.setup` with the monitor identifiers covered
by the visible login message. Without that receipt, a consumed wake retries after
the existing 20-minute needs-you interval; unrelated posts do not count. Duplicate
receipts for the same wake do not advance backoff, and replies from before a newer
wake cannot acknowledge it. This follows the daily-to-weekly attention budget
without mistaking an internal wake for a delivered reminder.
Connected, stopped, removed and non-external monitors are excluded. A recovered
episode is cleared on the next scan, so a later failure starts fresh. Changes
to `reauth` from another failing state require immediate human attention and
reset the episode; note edits and ordinary health changes do not reset backoff.

State and wake creation share the channel lock. Concurrent patrols cannot stack
duplicate wakes; newly affected services merge into an unhandled wake. Active
owner work does not postpone scheduling: the wake queues for that owner. State
persists across restarts and has a private compatibility backup for older
channel writers. `connection-followups-v2.json` is authoritative for receipt and
transition metadata that older writers cannot preserve in channel JSON or the
original backup. Intervals are anchored to recorded channel delivery, not proof
that the person read the message.

Fresh, reused and interrupted owner turns re-read current connections when
handling a setup wake. The owner verifies status again before posting, skips
recovered services, repairs ordinary errors first, starts the supported login
flow, then combines necessary human actions into one ordinary channel message.
It explains the affected capability and provides a current authorization link
or an available embedded login, keeps the login alive, and verifies recovery.
First-time setup uses the same path. A prior deferral to another thread is not
completion: the owner must check the available flow again and send an actionable
login message, or explicitly explain the blocker. The message is separate from
unrelated review summaries. Tokens and passwords never go through chat.

Only `reauth` displays a localized Needs re-login label in Desktop and iOS
monitor lists and details. Other connection states remain available to the
owner but have no status label. Login and setup actions belong in the channel;
tapping the status label opens the login flow in the channel.
