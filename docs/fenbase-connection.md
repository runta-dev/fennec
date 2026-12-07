# Connecting Fennec to Fenbase

The fen CLI, Fennec Desktop and the menu bar share one client connection layer,
`internal/fenbaselink`, on top of package `fenbase` (URI grammar, SCRAM,
`control/1` session protocol). It adds connection-string resolution and
storage, a connection that reconnects with capped backoff (1–10 s), and
session following that re-attaches from the last applied durable sequence
after a disconnect or a sequence gap. Mutations are never retried: an
uncertain outcome names the operation ID to query with `session.operation`.

Connection string: `fennec://user:pass@host[:port]/workspace`, default port 7443.

## Where it comes from

| Client | Source |
| --- | --- |
| CLI | `--uri`, then `FENBASE_URI`, then the settings file |
| Daemon (Desktop, menu bar) | the settings file |

Settings file: `~/.config/fennec/fenbase.json` (mode 0600), or the absolute
path in `FENBASE_CONFIG`. `fen fenbase connect` and the Desktop/menu bar
Connect action write it after verifying the credentials; a wrong password never
replaces a working connection. `fen fenbase connect` tells a running daemon to
reload, so all three switch together.

```sh
fen fenbase connect --password-stdin fennec://alice@fenbase.example/demo < password-file
fen fenbase status
fen fenbase call --op sessions.list
fen attach --fenbase <session-id>
fen fenbase disconnect
```

## Daemon control methods

`fenbase.status` → `{configured, status: {state, target, user, workspace, source, origin, error, since}, hosting}`
(`target` never includes the password), `fenbase.connect {uri, insecure_loopback?}`,
`fenbase.disconnect`, `fenbase.reload`, `fenbase.call {op, session?, params?}`
(not `session.attach` or `auth.*`), and `fenbase.hosted.create`, which answers
`fenbase_hosting_unavailable` until Runta offers hosted Fenbase
(see `docs/design/fen-1170-fenbase-menubar/runta-hosting.md`).

Desktop: Settings › Fenbase. Menu bar: design awaiting approval in
`docs/design/fen-1170-fenbase-menubar/`. iOS is not connected yet.
