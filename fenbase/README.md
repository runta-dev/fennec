# Fenbase server

Go server and reference client for centrally hosted agent sessions. See
[DESIGN.md](DESIGN.md) and [measured results](benchmarks/README.md).

## Start

The server runs on Runta Linux amd64 with user/mount/PID/network namespaces
and seccomp notifications enabled. Native harnesses are installed separately;
shell launchers must be resolved to their actual executable/runtime entry point.
macOS supports the client/worker, not central harness confinement.

Build entry points: `go build ./fenbase/cmd/fenbase` and
`go build ./fenbase/cmd/bench`. In the Fennec checkout use build admission for
builds and experiments (`fennec-terminal build-exec --platform linux -- ...`).

```sh
fenbase init --data /srv/fenbase --user alice < /secure/account-password
fenbase user-add --data /srv/fenbase --user bob < /secure/bob-password
fenbase serve --data /srv/fenbase
```

Password files are operator-provided, mode 0600, and never committed. Passwords
must be 12–1024 bytes. `user-add` takes the instance lock: stop the server first.
The data directory must be private (0700). Configure `config.json` before serving:

```json
{
  "listen": "0.0.0.0:7443",
  "tls_cert": "/secure/fenbase.crt",
  "tls_key": "/secure/fenbase.key",
  "mcp_url": "https://fenbase.internal:7443/mcp/",
  "hba": [
    {"cidr":"10.0.0.0/8","user":"*","workspace":"*","method":"scram-sha-256"}
  ],
  "harnesses": {}
}
```

Use a hostname matching the certificate. The center must reach `mcp_url`; its
address is explicitly allowed inside each sandbox. Local fixtures can use
`--insecure-loopback` with a loopback listener. Deployment traffic uses TLS.
All hosted components, including workspace volumes, image registry, object
storage and execution VMs, reside on Runta. This binary does not provision the
registry/object-storage service or install Desktop UI.

## Connect, grant and run

URI: `fennec://user:pass@host[:port]/workspace`; default port **7443**. A password
can be omitted and read from stdin. Prefer `FENBASE_URI` to putting it in argv.
Percent-encode reserved password characters; bracket IPv6 addresses.

```sh
export FENBASE_URI='fennec://alice@fenbase.internal/'
fenbase connect --op workspace.create --json '{"name":"demo"}' < /secure/account-password
export FENBASE_URI='fennec://alice@fenbase.internal/demo'
fenbase connect --op workspace.grant --json '{"user":"bob"}' < /secure/account-password
fenbase connect --op session.create --json '{"harness":"codex"}' < /secure/account-password
fenbase connect --op session.start --session SESSION_ID < /secure/account-password
fenbase connect --op session.input --session SESSION_ID --json '{"text":"Read the workspace"}' < /secure/account-password
fenbase connect --op session.attach --session SESSION_ID --json '{"after":0}' < /secure/account-password
```

Use the returned session UUID. `session.attach` streams until interrupted;
`session.detach` disconnects an observer, `session.stop` stops the native host.
The Go `Client` supports multiple attached sessions on one connection. This
protocol is not the native Codex app-server protocol; point native Codex TUI at
an explicitly authorized native bridge, not `/v1`.

On a controlled execution machine:

```sh
export FENBASE_URI='fennec://alice@fenbase.internal/demo'
fenbase worker --work /srv/fenbase-jobs --name linux-worker < /secure/account-password
```

The worker executes arbitrary commands explicitly requested by granted workspace
members. Use a dedicated execution account/machine. It receives a bounded file
snapshot, runs in a temporary job directory, returns changes, and removes that
temporary directory. Model credentials are never sent to it. A connected worker
has no SSH listener requirement. Desktop enrollment remains separate work.

## Harness setup

`config.json.harnesses` maps the ten IDs returned by `fenbase harnesses` to:

| Field | Meaning |
| --- | --- |
| `command` | Absolute pinned executable plus arguments; no shell wrapper. |
| `read_only` | Exact runtime installation paths needed by that executable. Never mount a production home or credential directory. |
| `environment` | Private child environment; `env:NAME` reads a server environment variable without persisting its value in configuration. |
| `files` | Relative private-home configuration files; substitutes `{home}`, `{workspace}`, `{mcp_url}`, `{mcp_token}`. |
| `network_allow` | Exact model `hostname:port` destinations; everything else is blocked. |
| `remote_tools_only` | Must be true; the kernel sandbox still enforces no local subprocess tools. |
| `session_model`, `thought_level` | ZCode native model selection when needed. |

Fenbase supplies session-scoped HTTP MCP configuration and disables native
executors where supported. ACP terminal callbacks use the execution worker.
The verified provider setup for every installed harness is in
`cmd/bench/mock.go` and `cmd/bench/setup.go`. For a complete local configuration
with **dummy authentication only**, keep this fixture running:

```sh
go run ./fenbase/cmd/bench --profiles /tmp/fenbase-harnesses.json
```

Insert that JSON object as `config.json.harnesses`, then start the server in
another terminal. This resolves the installed binaries and writes native mock
provider settings for all ten harnesses. The model endpoint lives only until
the fixture exits; regenerate profiles when restarting it. No device login,
production API key or personal credential is consulted. For an actual provider,
replace the endpoint/configuration with that provider's supported settings and
use environment references for its credentials; do not reuse mock tokens.

## Runta leases

Cloud provisioning is disabled by default (`max_runtimes:0`). Configure an
explicit budget and an existing operator-authorized service credential:

```json
{"cloud":{"endpoint":"https://RUNTA_API_HOST","token_env":"FENBASE_RUNTA_TOKEN","max_runtimes":2,"warm_runtimes":1}}
```

`compute.acquire {provider:"runta",seconds:900}` reserves durable allocation
intent, creates an isolated runtime, pins SSH identity and uploads the executor.
It returns the lease when usable; `compute.renew` / `compute.release` take its
`lease` UUID. `compute.execute {command:[...]}` routes to a connected worker or
a ready cloud lease. SSH credentials stay on the server, not in RPC responses.
The caller receives a managed execution capability rather than unrestricted SSH
credentials. Warm capacity is budgeted and replenished by a background worker.
No real paid machine was created in this change; the 100 ms cloud target is not
yet measured. An unknown creation consumes budget until reconciliation finds
its unique runtime name; inspect `compute.list` rather than retrying creation.

V1 limits: Linux amd64 central hosting, per-session host processes, bounded
snapshot transfer (8 MiB/file/result; 8 MiB aggregate cloud input), explicit
stop/start instead of idle eviction, no automatic backup/restore or metadata
compaction, and no fully atomic multi-file commits. Native resume behavior varies:
Codex/ACP/ZCode IDs are retained, Pi has a session file; Claude live hosting works
but restart currently creates a fresh native conversation. Trajectories remain
available in every case. Native TUI support and capacity boundaries are in the
design and benchmark report.
