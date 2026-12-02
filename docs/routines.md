# Routines

Routines are ongoing responsibilities delegated to Fennec. They can act on a
schedule, an event condition, or a continuously running script. A check and an
action are different: a successful check does not imply that work was needed.

The desktop project sidebar and the iOS project menu use the same localized name.
Lists show an icon, title, and one line describing the ongoing purpose. Timing,
results, and management belong in the detail view. The default detail shows the
purpose, when it runs, and recent results. Source and logs remain read-only in
the collapsed implementation section. Earlier results remain available.

The main list contains project routines. A quiet Builtins row at the bottom
opens the system routines on a separate page, with navigation back to Routines.
Both clients use the list API's `builtin` flag; older servers are supported by
checking declaration faces when the flag is absent. Names, icons and descriptions
do not determine membership, so builtins can be renamed or reorganized freely.

The owner agent decides when to create routines. Lists have no manual creation
entry, including in the empty state. Change in channel prepares a message about
an existing routine. Nothing is sent until the person sends it. Creation notices and change
proposals are ordinary Markdown messages with the existing approval controls.
Stopping is available only in a declared routine's detail, with confirmation;
its success is shown only after the server confirms it. Built-in responsibilities
keep their existing management capabilities.

The design reference is Grok Bot 1.4.0's installed renderer, in particular
`chunk-bot-manage-automations-baw5h1Sy.js`, alongside the measured icon treatment
recorded in FEN-445. Its routines expose ongoing work, recent runs, and management
through a drilldown and conversation. Fennec keeps event and script capabilities
and follows its own established preference for management actions in details.

## Compatibility

No storage migration or identifier rename is needed. Existing `watcher`,
`ingestion`, and `trigger` API fields, script environment variables, declarations,
statistics, settings, and historical messages retain their meaning. UI labels
change; original user and agent messages are not rewritten.

New clients request `GET /ingestions?include_retired=1`. This adds retired
declarations and their stored status to the presentation without scheduling them.
The unqualified endpoint keeps its active-only behavior for older clients.
Individual detail reads can also retrieve retired routines and their history.
The iOS board transport accepts query delimiters inside its existing quoted,
restricted path grammar, enabling archived lists and older result pages.

## Acceptance

- Open Routines from the desktop sidebar or iOS project menu.
- Verify the list has only existing routine rows and no creation button.
- Verify project routines and builtins appear on separate pages; open Builtins
  from the bottom row and return without losing access to either group's details.
- Open an existing routine and inspect its purpose, timing, and latest results.
- Choose Change in channel and approve or reject the resulting proposal.
- Stop a declared routine from its detail; reopen it and inspect its prior runs.
- Expand View implementation: source and logs are selectable but not editable.
- Repeat with both app languages; labels follow the app, original messages keep
  their original language.
