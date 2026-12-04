# Fennec Analytics

Use Fennec Analytics to query Cloudflare Workers Analytics Engine usage telemetry directly without opening a worker thread. This is an admin-only project-local integration: it is shipped as a standalone CLI (`cmd/fennec-analytics`, installed at `~/.local/bin/fennec-analytics`), never bundled into `fennec-terminal` or distributed to end users.

## Direct owner tools

On projects where `fennec-analytics` is registered in `~/.fen/board/main/projects/<PROJECT>/local-integrations.json`, call `integration` with `service=fennec-analytics`:
- `action=status`: verifies the read-only Analytics Engine SQL API token and reports the configured datasets (`fennec_telemetry`, `fennec_telemetry_integration`, `fennec_telemetry_test`).
- `action=events`: returns weighted event counts (`SUM(_sample_interval)`) and breakdown by event, client, OS and channel. Supports `env` (`prod` → `fennec_telemetry`, `integration` → `fennec_telemetry_integration`, `test` → `fennec_telemetry_test`, `all` → aggregated across `prod` and `integration`), `days`, `from`, `to`, `platform`, `client`, `channel`, `event`, and `limit`.
- `action=users`: returns distinct `install_id` (`blob7`) and distinct signed-in `user_id` (`blob16`) counts with the same filters and `env` dataset selection.
- `action=sql`: runs one read-only `SELECT` or `WITH` query via `sql` or `query` (`FORMAT JSON` is appended automatically). Pass `env` (`prod`, `integration`, `test`) to substitute `{{dataset}}`, or query `fennec_telemetry` / `fennec_telemetry_integration` directly.

Standalone CLI equivalents: `fennec-analytics status`, `fennec-analytics events --env <prod|integration|test|all>`, `fennec-analytics users --env <prod|integration|test|all>`, `fennec-analytics sql [--env <prod|integration|test>] --query ...`, and `fennec-analytics check`.

## Datasets

Clients automatically tag each event with the active Runta backend environment (`prod` or `integration`), and the Worker routes them to separate Analytics Engine datasets without using a blob column:
- `prod`: `fennec_telemetry` (historical data before environment routing includes both environments)
- `integration`: `fennec_telemetry_integration`
- `test`: `fennec_telemetry_test` (Worker `--env test` QA dataset)

## Credential keep-alive and events

Build and install the standalone binary on the admin cloud computer (`go build -o ~/.local/bin/fennec-analytics ./cmd/fennec-analytics`).

Store the read-only Cloudflare API token (`Account Analytics: Read`) in `~/.fen/analytics/config.json` (mode `0600`) using `fennec-analytics configure --account-id <ACCOUNT_ID>` with the token on stdin. Never place tokens or account IDs in repository files, scripts, logs, or knowledge notes.

Run `fennec-analytics setup --project <PROJECT>` (or `--update` to update an existing monitor) to register `~/.fen/board/main/projects/<PROJECT>/local-integrations.json` and declare the credential keep-alive Monitor with `service=fennec-analytics`, `service_title=Fennec Analytics`, and `events=not_applicable` running `fennec-analytics check --project <PROJECT> --watcher <MONITOR>`. Event delivery is not applicable for this integration.
