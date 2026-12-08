# Service development skills

FEN-915 removes the Integrations product feature. These repository tools
are for developing runta-dev/fennec. Each directory under .agent/skills contains
SKILL.md and its own executable Bun TypeScript file. Copy any directory outside
this checkout and run it independently; it imports no product packages, invokes
no Fennec/private executable and needs no sibling skill or package install.
Bun and the service credentials documented in that SKILL.md are sufficient.

| Skill | Read | Authorized writes |
| --- | --- | --- |
| discord | Bot guilds/channel messages; personal browser conversations | Bot message with stable nonce |
| gmail | OAuth messages or existing browser inbox | Gmail API send with gmail.send grant |
| google-account | Existing Google account page | Refresh existing browser session only |
| google-docs | Drive document listing; Docs document | Create and batchUpdate |
| notion | REST pages/search or direct MCP OAuth search/fetch | REST request or MCP tool |
| linear | Viewer/teams or supplied GraphQL query | Explicit GraphQL mutation |
| github | Repository issues/PRs or API path | Explicit GitHub API mutation |
| fennec-analytics | Weighted Analytics Engine SQL | Read-only; this project only |
| app-store-connect | TestFlight screenshot/crash feedback; App Store reviews | Read-only; existing TestFlight release key |

FEN-941 adds the standalone `app-store-connect` skill. Its `read`, `poll` and
`listen --scope-file` commands use the existing TestFlight API key, retain
ID-based checkpoints and emit ordinary monitor JSON Lines. See its
[SKILL.md](../.agent/skills/app-store-connect/SKILL.md) for credential boundaries,
version mapping, privacy, replay and startup commands. It installs no monitor.
Its separate [access report](app-store-connect-feedback-read-report.md) records
the GitHub-only credential boundary and the successful manual live replay:
zero screenshot submissions, zero crash submissions, and zero reviews. Errand's
`fennec-feedback.yml` remains manual-only; no monitor or schedule was installed.

The original eight service reads succeeded. Seven were additionally repeated using copies
outside the repository; the repeated Google Docs listing hit shared API quota. Commands
and redacted responses are in [service-skills-read-report.md](service-skills-read-report.md).
Writes require --confirm and prior authorization. Read verification is not a
claim that writes were exercised against real customers. Gmail browser login
does not grant Gmail API sending permission; OAuth token refresh requires the
matching client credentials. No credential values are committed.

## Product removal

Removed Desktop/iOS plug entries, routes/pages, grouped service detail and
connection badges; the preview-only integration deep link is removed too.
Menubar had no equivalent service page. Removed board service inference/groups,
connection/parts/note/event-capability fields, connection follow-up sidecar reads/writes and
login endpoint, scheduler connection polling/patrol wakes, owner login-blocked
and setup bookkeeping, embedded integration guides and their prompt text.
Removed the owner integration read/image tool, external CLI registration/catalog,
project-specific tool schema and Analytics registration/call bridge.

Reverted the migration's .agent/skills discovery additions. Product source does
not reference, package or discover these repository tools. AGENTS.md is the
repository instruction entry; normal coding agents read the relevant SKILL.md.
The owner uses its existing thread delegation to request service reads from a
coding agent. That agent can use these standalone scripts. No product skill
loader or replacement integration tool was added.

## Project collectors and retained shared code

User #4159 classifies all nine account/project-specific collectors as project
tools. Their executable monitoring modes now live in the corresponding skills.
See [project-monitor-migration.md](project-monitor-migration.md) for the nine
proposed commands/cadences, real shadow reads, copied-checkpoint comparisons and
approved cutover procedure. The existing declarations have not been switched;
the owner will propose command-change cards. Old execution dependencies are
temporary compatibility until that approval and successful handover, not a
replacement product service layer.

The nine active declarations are discord-server-monitor, discord-personal-dm,
gmail-inbox, linear-feedback, notion-monitor, google-docs, pr-review-comments,
browser-keepalive-google and fennec-analytics. All nine remained active and their
watch declarations matched the pre-change SHA256 values. No command, cadence,
state directory, checkpoint, pending event or delivery receipt was reset.
Their existing supervisor and message ingestion continue running them as Routines.
Gmail poll failures now return an error to ordinary routine health instead of
depending on the deleted connection-status writer to expose a failed read.
Old connection JSON is ignored; no connection state is emitted by the new board.
Private deployment scripts may still write legacy metadata; it is no longer read
or used by the product. Existing private connection-followup and local-registration
JSON files are inert historical files; this change does not erase credentials or
routine state from disk.

Retained until approved cutover, or because it serves shared functionality:

- Existing Discord/Gmail/Notion/Linear/GitHub CLI adapters and their private
  authentication configuration, polling/Gateway deduplication and checkpoints.
  They are used by live routines and approved outbound replies, not by these
  skills. Removing them now would stop existing commands or break reply receipts.
- Generic browser automation/login screens, ingestion supervision, routine
  health, outbound approvals and receipts. Existing owner discord_reply and outbound tools remain for authorized
  responses. Notion monitoring only notifies the owner in Fennec; the owner
  notion_reply tool was removed (FEN-1249).
- Admin-only Analytics CLI/check and private Google Docs/GitHub monitor scripts;
  the Analytics owner-registration bridge is deleted. The CLI is not distributed
  as a product service integration and the skill does not invoke it.
- Native agent skill support in existing .agents/.claude/config locations,
  terminal integrations and the isolated environment named integration are
  unrelated. There is no .agent/skills source reference in product directories.

Compilation is performed by the shared main delivery build; full tests remain
nightly. Obsolete connection tests were removed and ordinary routine assertions
were preserved. Installation/cloud verification must use the final pushed source.
