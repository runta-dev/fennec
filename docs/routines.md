# Monitors

Monitors (formerly Routines) are ongoing responsibilities delegated to Fennec. They can act on a
schedule, an event condition, or a continuously running script. A check and an
action are different: a successful check does not imply that work was needed.

The desktop project sidebar and the iOS project menu use the same localized name.
Lists show an icon, title, and one line describing the ongoing purpose. Timing,
results, and management belong in the detail view. The default detail shows the
purpose, when it runs, and recent results. Source and logs remain read-only in
the collapsed implementation section. Earlier results remain available.

The main list contains project monitors. A quiet Builtins row at the bottom
opens the system monitors on a separate page, with navigation back to Monitors.
Both clients use the list API's `builtin` flag; older servers are supported by
checking declaration faces when the flag is absent. Names, icons and descriptions
do not determine membership, so builtins can be renamed or reorganized freely.

The owner agent decides when to create monitors. Lists have no manual creation
entry, including in the empty state. Change in channel prepares a message about
an existing monitor. Nothing is sent until the person sends it. Creation notices and change
proposals are ordinary Markdown messages with the existing approval controls.
Stopping is available only in a declared monitor's detail, with confirmation;
its success is shown only after the server confirms it. Built-in responsibilities
keep their existing management capabilities.

The design reference is Grok Bot 1.4.0's installed renderer, in particular
`chunk-bot-manage-automations-baw5h1Sy.js`, alongside the measured icon treatment
recorded in FEN-445. Its routines expose ongoing work, recent runs, and management
through a drilldown and conversation. Fennec keeps event and script capabilities
and follows its own established preference for management actions in details.

## Compatibility

The four built-in responsibilities are Work progress, Goal alignment, Task
recovery and Monitor upkeep. Their persisted identifiers remain `agenda`,
`agenda-align`, `board-patrol` and `watcher-review`. Names and one-line purposes
follow the app language; each has a distinct thin line icon. Navigation continues
to use the `builtin` metadata rather than these names.

Task recovery sends private findings only to the project owner agent. Its weight
is always full: ignored owner wakes never slow or pause recovery. Ledger reads
normalize legacy quiet, rare and paused entries; the next ledger write persists
the restored state without deleting feedback or action history. Other monitors
keep their existing weight policy. Stalled tasks repeat once per five-minute
stage, with duplicate checks in that stage suppressed. A pending command lasting
an hour triggers inspection even when recent output would hide a silent-task
finding. Only the owner decides whether the person needs to be contacted.

Work progress includes the old demand discovery pass. Its existing event/daily
scan cadence, candidate scores, rejection weights and activity digest remain,
but new evidence is persisted in `DemandBook.Work` and delivered in one agenda
wake. Delivery survives a restart and respects the work-session minimum gap and
pending-wake check. FEN-520's independent ten-minute dispatch refill still runs;
it does not wait for the discovery scan. Weekly/progress confirmation now belongs
to Goal alignment with its existing unanswered-request backoff. Monitor upkeep
does not run another broad planning pass for ordinary task completion or repeated
questions; monitor-related signals and release verification remain, and the
four-hour cheap pass skips the model without actionable signals.

Discovery includes single mentions of project goals, release dependencies and
launch prerequisites in human channel/request messages, with original evidence.
The model also checks context beyond the inexpensive keyword scan. It must record
confirmed needs under the relevant agenda milestone, including dependencies and
next actions, before marking these intent candidates handled. The tool refuses
handled when no related agenda entry exists; resolved, quoted or unsupported
ideas can be dropped with reasons. Direction and permission boundaries remain.

`demand-review` is omitted from the current list but its direct detail URL and
stored ledger remain valid. Work progress's event pagination includes old demand
events without rewriting them. New agenda actions update the common ledger;
displayed counts also respect acted sessions retained in the dedicated agenda
book, avoiding the historical false zero. Actions are not a success metric.

No storage migration or identifier rename is needed. Existing `watcher`,
`ingestion`, and `trigger` API fields, script environment variables, declarations,
statistics, settings, and historical messages retain their meaning. UI labels
change; original user and agent messages are not rewritten.

New clients request `GET /ingestions?include_retired=1`. This adds retired
declarations and their stored status to the presentation without scheduling them.
The unqualified endpoint keeps its active-only behavior for older clients.
Individual detail reads can also retrieve retired monitors and their history.
The iOS board transport accepts query delimiters inside its existing quoted,
restricted path grammar, enabling archived lists and older result pages.

## Acceptance

- Open Monitors from the desktop sidebar or iOS project menu.
- Verify the list has only existing monitor rows and no creation button.
- Verify project monitors and builtins appear on separate pages; open Builtins
  from the bottom row and return without losing access to either group's details.
- Open an existing monitor and inspect its purpose, timing, and latest results.
- Choose Change in channel and approve or reject the resulting proposal.
- Stop a declared monitor from its detail; reopen it and inspect its prior runs.
- Expand View implementation: source and logs are selectable but not editable.
- Repeat with both app languages; labels follow the app, original messages keep
  their original language.
