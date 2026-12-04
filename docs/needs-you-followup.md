# Following up on requests that need a person

The existing built-in board patrol owns unanswered-request follow-up. It keeps
its persisted `board-patrol` identity and appears under Monitors > Builtins;
there is no new routine. The catalog consolidation in FEN-524 can rename this
entry to Task recovery without migrating its follow-up state or history.

Every five-minute patrol checks waiting requests even when no session is
running or session listing is unavailable. The initial follow-up budget is
20 minutes, matching the existing patrol's tolerated interruption budget.
After a delivered follow-up, the interval doubles (40, 80, 160 minutes, and
so on), capped at one day to retain daily attention without repeated short
interruptions. Waiting starts at the question or completed run, and the later
of the last wake and actual channel mention anchors the next interval. This
is a cost policy, not an empirically optimal human-response time.

The channel lock atomically saves the follow-up state and one combined quiet
wake. A private `needs-followups.json` copy preserves that state when an older
resident connection rewrites the channel without recognizing the new field.
Pending channel input, an active owner turn, or an unhandled wake prevents
another wake from accumulating. State survives service restarts; actual channel
mentions survive the 500-message live-history limit. A new question resets its
waiting episode, and requests that leave Needs you are removed on the next scan.
An answer awaiting delivery must be recovered, never requested again.

Fresh, reused and interrupted owner turns receive every current waiting request,
including elapsed wait, the agent's question and options, recommendation, and
last channel mention. The owner first applies TASTE and existing authorization,
answers or follows up itself, and separates completed work from separable
blocked tails. Only necessary human input goes to the person, and since
FEN-545 each question is its own short decision message (`thread action=ask`):
one or two sentences with the decision and the recommendation, with Approve /
Disagree. Approve sends the prepared answer to the thread (a session answer when
its agent waits on a question there, else a follow-up); Disagree sends nothing
and wakes the owner. A newer ask about the same thread replaces an unanswered
one, an ask counts as the thread's channel mention, and an Approve after the
thread moved on closes the message without sending anything. The Sessions list
shows the ask (else the session question, else the last question in the agent's
report) as the needs-you row's line (`Summary.waiting`). Replies in words are
still routed with the thread answer/follow_up tools.
The scheduled wake explicitly identifies which requests are due, and context
keeps them due while that wake is pending or in flight. The system prompt makes
scheduled reminders an explicit exception to duplicate-finding suppression;
an unanswered due reminder cannot silently finish without action or a recorded
reason based on new evidence. Other wakes
must not repeat questions before their interval without new evidence.

Validation: `go test -race ./internal/board ./internal/threadscheduler
./internal/agents/owner`. Focused tests cover the follow-up boundary, exponential
backoff, concurrent scans, active/pending owner turns, history trimming,
resolution, a patrol with no running sessions, and all owner prompt paths.
