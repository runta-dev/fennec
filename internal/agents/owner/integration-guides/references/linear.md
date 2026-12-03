# Linear

## Implementation and configuration

Shipped adapter: `internal/linear`; commands: `linear status`, `targets`, `issue`, `issues`, `setup`, `poll`, `draft`, `send`. Private configuration defaults to `~/.fen/linear/config.json` (mode 0600). The implemented credential is a personal API key, not browser-session polling or OAuth. Provision only approved scopes and store directly in protected configuration. Browser workspace-admin settings and personal security settings are different; lack of workspace admin need not prevent an authorized personal key.

Enumerate targets, then constrain intake by `--team <TEAM_ID>` and appropriate `--label <LABEL>`, `--linear-project <PROJECT_ID>` or `--title-contains <PRODUCT>`. Do not import every issue from a workspace simply because access exists. Example: `fennec-terminal linear poll --team <TEAM_ID> --title-contains <PRODUCT>`; scheduler environment supplies project and Monitor identity.

## Cadence and deduplication

One-minute polling is a starting point for cheap, narrow issue/comment queries when feedback should arrive promptly. Verify query volume, pagination and rate limits before using it for large workspaces. State lives under the Monitor state directory unless `--state` overrides it. Baseline historical items without waking; event keys are `linear:<kind>:<message_id>`. Preserve timestamps, overlap and seen state through retries. Own comments are skipped, including manually written comments from the connected account, to prevent echo loops.

## Connection and replies

Use service `linear`. One key normally means one connection; use separate Monitors or independently named parts only for genuinely independent identities. `status`/`poll`/`setup` update connected, reauth for authentication failures, or error for other failed checks. A successful browser login alone does not validate API access to the selected team.

Owner `integration` with service `linear` reads an issue by identifier/UUID and searches recent issues without opening a worker. Owner `outbound` with service `linear` uses the shared draft registry; `linear draft` and `send` are worker entry points. Preserve the exact draft, approval contract and send claim. An uncertain send requires reconciliation, not a fresh draft that could duplicate delivery. Never synthesize approval even if an older event suggests replies can be direct; inspect the currently wired outbound behavior.

Known pitfall: a concurrent deployment can replace the shared CLI with an older binary lacking Linear. Check capability and process executable before treating `expected launch or attach` as an auth error. If a deployment deliberately pins a compatible binary, record its version and upgrade ownership so fixes do not remain stranded. Key scopes for commenting do not imply permission to delete test issues; plan test cleanup before creating external records.
