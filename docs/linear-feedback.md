# Linear feedback Monitor

Linear uses the existing Monitors runtime, connection states and login reminders.
The adapter uses Linear's GraphQL API. It migrates the intake behavior in
`runta-dev/foxden/server/src/linear.ts`, with configurable project routing instead
of the old hard-coded RT/Foxden filter.

## Connect

First inspect the resident cloud browser for an existing Linear login. Reuse it;
do not ask the person to log in again if their workspace is already open. When a
login is needed, start it yourself with `fen computer start PROJECT
https://linear.app/login MESSAGE`, leaving the interactive screen in the channel.

In Linear, Personal > Security & access > Personal API keys provides the
supported key-creation flow; workspace API settings may require an administrator.
Use a dedicated Fennec key with Read, Create/update issues and Create comments.
Keep credentials out of chat, logs, process arguments, source code and monitor
scripts. Store the key directly in `~/.fen/linear/config.json` (0600, directory
0700), as `{"api_key":"..."}`. Existing Foxden keys are not copied automatically.

Run `fennec-terminal linear status` to verify identity, and `linear targets` to
list teams, projects and labels. The initial target listing is limited to the
first 100 of each type; use the UUID of the chosen target for large workspaces.

## Route feedback

```sh
fennec-terminal linear setup --project PROJECT --monitor linear-feedback \
  --team TEAM_UUID --title-contains Fennec
```

Optional `--label LABEL` and `--linear-project UUID` restrict the same team;
multiple filters are combined with AND. The title filter applies to an issue and
all of its comments. One Monitor belongs to one Fennec project. Setup pins a
private executable at `~/.fen/linear/bin/fennec-terminal`, outside the general CLI
installer and pruning directory. Installing an older desktop CLI cannot replace
the Monitor implementation. Upgrade this copy when deploying Linear changes.
Monitor changes use Fennec's existing update flow.

The Monitor checks once a minute, a bounded delay suitable for feedback without
holding an open connection or requiring a public webhook. First successful
connection creates a baseline without replaying old issues/comments. Account or
filter changes create a new baseline. Every subsequent check paginates issues
and comments independently, with a two-minute overlap and deduplication.
Comments authored by the connected account are excluded, including approved
Fennec replies and comments written directly in Linear. Issues remain eligible.
Failed reads or output writes never advance the checkpoint. Corrupt state fails closed.

Events use `internal/monitorutil`, shared with Notion, and the FEN-711 top-level
attachment protocol. Original text and source links are preserved and marked as
untrusted external data. Uploaded files are fetched only from
`https://uploads.linear.app`, without redirects, into the Monitor state directory.
The queue imports their original bytes and thumbnails. Files larger than the channel's 8 MiB limit,
unavailable files and other attachment hosts retain a source link and an explicit
skipped reason. Linked issue attachments are paginated separately.

Missing/rejected credentials mark the Monitor as requiring re-login; transient
API errors mark it as an error. Successful checks restore connected state through
the existing shared connection helper, including FEN-689 login follow-up.

## Reply or create an issue

The owner's shared `outbound` tool uses `service: "linear"` and the same approval
gate as email and the CLI. Drafts are local only and show the full destination,
identity and content in a native decision card. The issue title is limited to
200 characters; the shared gate rejects bodies too large to preview in full.
The tool's summary, or the CLI JSON's optional `summary`, is in the person's
language. Fields use `action: "comment"` or `action: "issue"`.

```sh
printf '%s\n' '{"action":"comment","issue_id":"ISSUE_UUID","body":"Exact reply"}' \
  | fennec-terminal linear draft --project PROJECT

# After the person approves the returned channel card:
fennec-terminal linear send --project PROJECT --draft ob-DRAFT_ID
```

For a new issue, pass `action: "issue"`, `team_id`, `title`, and `body`; optional
`project_id` and `label_ids` are also shown in the preview. Sending verifies the
same project, exact preview, submitted human approval and connected identity.
There is no approval flag. Repeating a completed send returns its receipt without
another mutation. An interrupted/uncertain send remains blocked for manual
reconciliation in Linear, rather than risking duplicate comments or issues.

## Validation

```sh
go test -race ./internal/linear ./internal/monitorutil
go test ./internal/agents/owner -run TestOutbound
make check
```

Real-account outbound verification must use the actual person's approval card.
Never submit a synthetic approval on their behalf. Use an isolated test account
or an explicitly approved test issue, and do not alter device routing or runtime
identity to run integration tests.
