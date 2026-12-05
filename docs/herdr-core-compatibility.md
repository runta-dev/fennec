# Herdr Core compatibility

FEN-1036, reviewed 2026-12-06 (UTC+8). This is a source review, not a new
runtime certification. FEN-929 inventories the integration; FEN-930 unified
the installation pin; FEN-933 adapted input deadlines to newer cores.

## Reviewed releases

The upstream `herdrdev/herdr-core` source snapshots are available in the
`desktop/vendor/herdr-core` checkout:

| Tag | Commit |
| --- | --- |
| v0.1.18 | `3965a46caae095a3ead01de237fa13955e52b8c6` |
| v0.1.19 | `06793ede1bedb1fed8d22d3cae476d3eb239edf0` |
| v0.1.20 | `de97ea5ba5d6877a5e082316b4a1a5b4918e861f` |
| v0.1.21 | `1b0393f80c35b1dae34f37934d33d0144a8fc8d7` |

Review the tag-to-tag differences in `schema/hc.openrpc.json`,
`crates/herdr-core/src/{api.rs,api/types.rs,cli.rs,attach.rs,wire.rs,rpc.rs}`
and `CHANGELOG.md`. The relevant findings are:

- JSON-RPC generation remains 1. Existing method names and required input
  fields remain available. Hello adds `restart_environment` to its feature
  list; login-session and logout-linger metadata are additive response fields.
  Upstream `schema/README.md` explicitly guarantees additive API changes within
  a generation and requires a new generation for a breaking change.
- Fennec's terminal run/list/read/send/keys/put/kill/label/keep/attach calls,
  document get/set and event subscription remain supported. Terminal addresses,
  labels, conditional/forced input and the structured rejection responses
  remain compatible. The framed wire implementation is unchanged, including
  data, credit, close, resize, focus, facts and automatic input.
- Existing CLI invocations remain available: `connect`, `run --bg --no-parent
  --outlive-parent`, `attach --observe`, `ls --json`, and server status/start/
  restart. Server restart gains an optional environment argument; omitting it
  retains the previous calling convention. Holders keep terminals through a
  restart. FEN-930 already checked a live 0.1.18-to-0.1.21 upgrade separately.
- Since 0.1.20, `terminal.send` waits for a person's unfinished draft, by default
  up to 60 seconds after the last key. Old 20-second Fennec query deadlines can
  expire before delivery. FEN-933 gives sends 90 seconds and adjusts enclosing
  operation budgets. Continued typing or custom `draft_wait` settings can still
  outlast these budgets; uncertain sends must not be blindly repeated.
- Since 0.1.19, deliberately detached children can outlive terminal closure on
  Unix. This is not a wire break, but callers must not assume closing a terminal
  kills a deliberately detached service. 0.1.21 also fixes observation resizing,
  wait exit reporting, status restoration and missing `machines` in list output.

## Client/core combinations

| Fennec client | Cloud Core | Result |
| --- | --- | --- |
| Released 0.5.40 / 0.5.41 | 0.1.18 | Matches their exact cloud pin. |
| Released 0.5.40 / 0.5.41 | 0.1.19–0.1.21 | Preparation rejects the different version with exit 69, even though the protocol is compatible. 0.1.20+ also needs FEN-933's input budgets. |
| Released 0.5.42 / main before this change | 0.1.21 | Matches the unified pin; includes FEN-933. Older cores are upgraded. |
| This change, with a 0.1.18–0.1.21 installation pin | A newer 0.1.18–0.1.21 core | Reuses the reviewed core without download, downgrade or version-triggered restart. |
| Current main (pin 0.1.21) | 0.1.18–0.1.20 | Retains the existing upgrade-to-pin behavior. |
| This change | A newer stable release, running generation 1 with all required methods/features | Reuses it after a read-only hello handshake; no downgrade or version-triggered restart. |
| This change | A different generation, missing capabilities, prerelease, or version that cannot be verified | Leaves it untouched; asks for a Fennec update, without five automatic preparation attempts. |

Older published clients cannot receive this logic retroactively. Any build
with the old exact-equality script has the same mismatch limitation, regardless
of whether another stable or development Mac upgraded the shared cloud. Update
every affected Mac; downgrading the shared cloud is not the remedy.

## Preparation policy

`desktop/distribution/core-version` remains the installation target. The
independent reviewed set in `internal/setup/herdr.go` permits newer compatible
releases without an extra handshake. For versions outside that set,
`ReconcileHerdr` performs a bounded, read-only `hello` requesting generation 1
and checks the response's generation, version, required methods and features.
Only the exact version verified by that response is allowed in a second script
pass. Version changes between the probe and reconciliation are rejected.
The probe requires an already running server; it does not start an unknown
executable to discover its compatibility. A newer executable with a different
older running core cannot be verified this way and stays untouched.

This intentionally does not infer compatibility for every `0.1.x` release
from its version number. A future 0.1.22 is accepted only through the upstream
protocol guarantee and capability check; it has not been runtime-tested here.
The pinned release itself remains trusted. A future pin bump must review the
used capabilities and extend the set as appropriate; a future generation is
not automatically accepted. Failure to verify is not proof of a protocol break.

Both the installed executable and the running core's reported version are
checked before reconciliation can stop a core or clean state. A rejected core
uses dedicated exit 78; only that exit from the `herdr` preparation step maps
to `fennec_update_required`. Other exit codes, including unsupported architecture
exit 69, keep their existing retry classification. The normal preparation
status surface shows an update instruction and a check-for-updates action.
Connection backoff, wake handling and SSH caching from FEN-1026 are unchanged.

Regression fixtures cover newer reviewed versions, unreviewed versions,
prereleases, a running core newer than its executable, scoped permanent-error
classification, preservation of the update status, hello generation/capability
validation, and a version changing after a successful probe. Tests and builds were
not run for this request, as instructed.
