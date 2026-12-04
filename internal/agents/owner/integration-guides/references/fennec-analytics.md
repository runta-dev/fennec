# Fennec Analytics

Use Fennec Analytics to query Cloudflare Workers Analytics Engine usage telemetry directly without opening a worker thread.

## Direct owner tools

Call `integration` with `service=fennec-analytics`:
- `action=status`: verifies the read-only Analytics Engine SQL API token.
- `action=events`: returns weighted event counts (`SUM(_sample_interval)`) and breakdown by event, client, OS and channel. Supports `env` (`prod`, `integration`, `test`, `all`), `days`, `from`, `to`, `platform`, `client`, `channel`, `event`, and `limit`.
- `action=users`: returns distinct `install_id` (`blob7`) and distinct signed-in `user_id` (`blob16`) counts with the same filters.
- `action=sql`: runs one read-only `SELECT` or `WITH` query via `sql` or `query` (`FORMAT JSON` is appended automatically).

CLI equivalents: `fennec-terminal analytics status`, `analytics events`, `analytics users`, `analytics sql`, and `analytics check`.

## Credential keep-alive and events

Store the read-only Cloudflare API token (`Account Analytics: Read`) in `~/.fen/analytics/config.json` (mode `0600`) using `fennec-terminal analytics configure --account-id <ACCOUNT_ID>` with the token on stdin. Never place tokens or account IDs in repository files, scripts, logs, or knowledge notes.

Declare a credential keep-alive Monitor with `service=fennec-analytics`, `service_title=Fennec Analytics`, and `events=not_applicable` running `fennec-terminal analytics check --project <PROJECT> --watcher <MONITOR>`. Event delivery is not applicable for this integration.
