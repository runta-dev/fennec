# Fennec Analytics

Use Fennec Analytics to query Cloudflare Workers Analytics Engine usage telemetry directly without opening a worker thread.

## Direct owner tools

Call `integration` with `service=fennec-analytics`:
- `action=status`: verifies the read-only Analytics Engine SQL API token and reports the configured datasets (`fennec_telemetry`, `fennec_telemetry_integration`, `fennec_telemetry_test`).
- `action=events`: returns weighted event counts (`SUM(_sample_interval)`) and breakdown by event, client, OS and channel. Supports `env` (`prod` → `fennec_telemetry`, `integration` → `fennec_telemetry_integration`, `test` → `fennec_telemetry_test`, `all` → aggregated across `prod` and `integration`), `days`, `from`, `to`, `platform`, `client`, `channel`, `event`, and `limit`.
- `action=users`: returns distinct `install_id` (`blob7`) and distinct signed-in `user_id` (`blob16`) counts with the same filters and `env` dataset selection.
- `action=sql`: runs one read-only `SELECT` or `WITH` query via `sql` or `query` (`FORMAT JSON` is appended automatically). Pass `env` (`prod`, `integration`, `test`) to substitute `{{dataset}}`, or query `fennec_telemetry` / `fennec_telemetry_integration` directly.

CLI equivalents: `fennec-terminal analytics status`, `analytics events --env <prod|integration|test|all>`, `analytics users --env <prod|integration|test|all>`, `analytics sql [--env <prod|integration|test>] --query ...`, and `analytics check`.

## Datasets

Clients automatically tag each event with the active Runta backend environment (`prod` or `integration`), and the Worker routes them to separate Analytics Engine datasets without using a blob column:
- `prod`: `fennec_telemetry` (historical data before environment routing includes both environments)
- `integration`: `fennec_telemetry_integration`
- `test`: `fennec_telemetry_test` (Worker `--env test` QA dataset)

## Credential keep-alive and events

Store the read-only Cloudflare API token (`Account Analytics: Read`) in `~/.fen/analytics/config.json` (mode `0600`) using `fennec-terminal analytics configure --account-id <ACCOUNT_ID>` with the token on stdin. Never place tokens or account IDs in repository files, scripts, logs, or knowledge notes.

Declare a credential keep-alive Monitor with `service=fennec-analytics`, `service_title=Fennec Analytics`, and `events=not_applicable` running `fennec-terminal analytics check --project <PROJECT> --watcher <MONITOR>`. Event delivery is not applicable for this integration.
