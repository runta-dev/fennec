# App Store Connect feedback access (FEN-941)

Status as of 2026-12-05 00:25 (UTC+8): implementation prepared; live replay is
blocked on execution access to the existing private key. No feedback count or
role-access result has been obtained. Unavailable is not zero, and no HTTP 403
has been observed.

## Credential provenance

The existing TestFlight workflow is in `runta-dev/errand`, branch
`feat/fennec-testflight-ci`, file `.github/workflows/fennec-testflight.yml`.
It uses environment `apple-release`, variable `APPLE_ASC_KEY_ID` (key identifier
`T42495B372`), variable `APPLE_ASC_ISSUER_ID`, and secret `APPLE_ASC_KEY_BASE64`.
The key identifier and secret's presence were read through GitHub's environment
metadata APIs; the private key was not read, exported, copied or printed.

Project knowledge `worker-jarvis.md` records that this ASC key lives in GitHub
Actions, with no Jarvis or This Mac copy. Targeted cloud/Jarvis configuration
inspection did not locate an accessible copy. Jarvis runs macOS arm64 and has
Bun at `/opt/homebrew/bin/bun`. It can dispatch the release workflow; that does
not make the workflow's private key available to local scripts.

## Replay boundary

The request prohibits waiting for CI. Consequently no Actions job was dispatched
to access the GitHub-only key. No alternate credential, browser session, new key,
or test/build pipeline was used. Reading the three Apple collections, their
counts, and recent feedback summaries remains pending; the existing key's role
has not been tested against these APIs.

The skill includes `replay-workflow.example.yml`, a concrete optional workflow
for **errand**, where the existing environment already resides. It is inert in
Fennec's skill directory. If explicitly authorized, install it in errand's
`.github/workflows/`, dispatch it with the published Fennec commit, and retrieve
its metadata-only output. It runs only a read, performs no tests or app builds,
does not export the key, and has no automatic or scheduled trigger. This requires
an explicit exception to the request's no-CI-wait instruction. It is not a
continuous monitor or a way of provisioning a cloud credential.

## Ready commands

With the existing release credential available in the execution environment:

```sh
bun run .agent/skills/app-store-connect/app-store-connect.ts read --scope-file .agent/skills/app-store-connect/scope.example.json --summary
bun run .agent/skills/app-store-connect/app-store-connect.ts listen --scope-file /private/app-store-connect.json --state /private/app-store-connect/state.json
```

Scope app ID: `6836194568`. The owner can use `poll` at a five-minute cadence or
continuous `listen`. A monitor has not been installed. First-run replay emits
historical IDs; `--baseline` seeds them quietly. Full API data and checkpoint
files can contain private feedback and must not be pasted into reports.

The implementation was reviewed against Apple's published endpoint schemas.
No tests, compilation, or CI validation were run, as requested.
