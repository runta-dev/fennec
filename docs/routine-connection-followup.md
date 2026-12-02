# Service setup follow-up

FEN-563 extends the existing Task recovery builtin (`board-patrol`). The
five-minute local scan includes active external-service routines with `reauth`,
`disconnected`, or `error` connection states, even without running sessions.
It does not add another builtin or change the service's own polling cadence.

The first observed failure schedules one quiet owner wake with all due services.
Unanswered episodes repeat after 24 hours, then 48 hours, then every seven days.
This follows the requested daily-to-weekly attention budget; the existing cheap
patrol bounds initial detection latency without adding a timer or inference call.
Connected, stopped, removed and non-external routines are excluded. A recovered
episode is cleared on the next scan, so a later failure starts fresh. Changes
among failing states or connection-note edits do not reset the backoff.

State and wake creation share the channel lock. Concurrent patrols cannot stack
duplicate wakes, and active/in-flight owner work postpones scheduling. State
persists across restarts and has a private compatibility backup for older
channel writers. Intervals are anchored to scheduled owner wakes, not proof
that a person saw a message.

Fresh, reused and interrupted owner turns re-read current connections when
handling a setup wake. The owner verifies status again before posting, skips
recovered services, repairs ordinary errors first, starts the supported login
flow, then combines necessary human actions into one ordinary channel message.
It explains the affected capability and provides a current authorization link
or an available embedded login, keeps the login alive, and verifies recovery.
First-time setup uses the same path. Tokens and passwords never go through chat.

Only `reauth` displays a localized Needs re-login label in Desktop and iOS
routine lists and details. Other connection states remain available to the
owner but have no status label. Login and setup actions belong in the channel;
routine status labels have no login buttons or click actions.
