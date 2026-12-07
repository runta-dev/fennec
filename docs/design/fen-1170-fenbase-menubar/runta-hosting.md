# What Runta needs to provide for one-click hosted Fenbase (FEN-1170)

Checked 2026-12-07 (UTC+8) against `runta-dev/runta` `integration`
(`4f13fba261`). Runta has `ControlService.CreateRuntime` (generic VMs, images,
secrets) and per-runtime HTTP/HTTPS ingress (`IngressSpec`), but no service
that provisions a Fenbase server, creates its first account and returns a
connection string. Fennec does not compose one itself from raw runtimes: that
would put server images, TLS, account passwords and upgrades on the client.

Runta 现状：有通用云电脑和 HTTP(S) 入口，没有「新建托管 Fenbase 并返回连接串」的接口。

## API

- `POST /v1/fenbase/servers` `{name?, region?, idempotency_key}` →
  `202 {id, state: "provisioning"}`. Idempotent; one server per account by default.
- `GET /v1/fenbase/servers` and `GET /v1/fenbase/servers/{id}` →
  `{id, state: provisioning|ready|failed|deleting, host, port, workspace, region, error?}`.
- `POST /v1/fenbase/servers/{id}/credentials` → issues (or rotates) the
  account's Fenbase user and returns the connection string once:
  `{uri: "fennec://user:pass@host[:port]/workspace"}`. Runta stores only the
  SCRAM verifier; a later call rotates instead of reading back.
- `DELETE /v1/fenbase/servers/{id}`.

## Permissions

- Callable with the signed-in Fennec device token (the token Fennec already uses
  for runtimes and billing), scoped to the caller's own account/organization.
- Billing: counted against the account's plan like a cloud computer, or a stated
  allowance; creation refused with a clear code when the plan does not allow it
  (`plan_required`, `quota_exceeded`).

## Server side (Runta-owned)

- Linux amd64 VM with user/mount/PID/network namespaces and seccomp
  notifications (Fenbase refuses to start without them), the `fenbase` binary
  and native harnesses from a Runta-maintained image.
- Public TLS on a Runta hostname (`*.fenbase.runta.cloud` or similar) for
  WebSocket `/v1`, port 7443 or 443 with the port in the returned URI.
- Persistent workspace volume, object storage and image registry on Runta, as
  the Fenbase design already assumes; backups and upgrades by Runta.
- `config.json` HBA allows the account's user from anywhere over TLS.

## Fennec side (ready on the `fenbase` branch)

`fenbase.hosted.create` in the daemon is a stub that answers
`fenbase_hosting_unavailable`. With the API above it would: create → poll until
`ready` → issue credentials → `fenbaselink.Save` with `origin: "runta"` → start
the link. No connection string is shown to the person.
