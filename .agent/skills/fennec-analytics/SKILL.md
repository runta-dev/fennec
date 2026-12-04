---
name: fennec-analytics
description: Query Fennec product telemetry with the project-local analytics CLI; only for runta-dev/fennec, never other projects or customer installations.
---

# Fennec Analytics

This skill serves only the runta-dev/fennec project. Do not install or distribute the admin CLI to customers, expose it in another project's tools, or copy its credentials.

Use the existing cloud-local `fennec-analytics` executable. Source lives in `cmd/fennec-analytics` and `internal/analytics`. Run `fennec-analytics` without arguments for the command list and use `<command> --help` for options; commands include `status`, `events`, `users`, `sql`, `check`, `configure`, `setup` and `call`. Inspect existing configuration before changing it. Secrets stay in protected `~/.fen/analytics/config.json` or the existing Wrangler OAuth configuration, never in this skill or reports.

## Read telemetry

Check status before querying. Select the environment explicitly: prod, integration, test or all. Production uses `fennec_telemetry`; integration and test use their corresponding suffixed datasets. Use the CLI's days/from/to/platform/client/channel/event/limit filters to bound queries. Count sampled events with `SUM(_sample_interval)`. Install identity is `blob7`; signed-in account identity is nonempty `blob16`. Distinct installs and signed-in accounts are different metrics. SQL supports a single read-only SELECT or WITH statement. Avoid publishing identifiable raw events.

## Existing routine and owner reads

The project-local analytics routine invokes `fennec-analytics check --project <PROJECT> --watcher <ROUTINE>` every thirty minutes. Keep its name, cadence, private configuration and state unchanged. It checks access, not inbound messages. Credentials may use a dedicated read-only Cloudflare API token with Account Analytics: Read or existing auto-refreshing Wrangler OAuth. A missing login requires the supported authorization flow, never a token in chat.

The owner's scoped read adapter retains its project-local CLI registration for compatibility. Other projects must not acquire this registration. The worker uses this CLI directly; the Integrations page and bundled knowledge are no longer required.
