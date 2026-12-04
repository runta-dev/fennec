# App Store Connect feedback access (FEN-941)

Live replay completed successfully on 2026-12-05 at 00:29:52 (UTC+8), using
the existing TestFlight key. All three collection reads succeeded without an
authorization error. The app currently returns no feedback or reviews.

| Collection | Records returned |
| --- | ---: |
| TestFlight screenshot feedback | 0 |
| TestFlight crash feedback | 0 |
| App Store customer reviews | 0 |
| Total | 0 |

There are no recent entries to summarize (`latest: []`). These are actual API
results, not missing-access placeholders; they describe currently API-accessible
records, not a claim about all feedback ever submitted.

## Credential provenance

The existing TestFlight workflow is in `runta-dev/errand`, branch
`feat/fennec-testflight-ci`, file `.github/workflows/fennec-testflight.yml`.
It uses environment `apple-release`, variable `APPLE_ASC_KEY_ID` (key identifier
`T42495B372`), variable `APPLE_ASC_ISSUER_ID`, and secret `APPLE_ASC_KEY_BASE64`.
The replay used these same environment values. The private key was consumed
only inside the authorized Actions runner to sign short-lived API JWTs. It was
not printed, exported, copied to the cloud/Jarvis, or replaced with another key.

Project knowledge `worker-jarvis.md` records that this ASC key lives in GitHub
Actions, with no Jarvis or This Mac copy. Targeted cloud/Jarvis configuration
inspection did not locate an accessible copy. Jarvis runs macOS arm64 and has
Bun at `/opt/homebrew/bin/bun`. It can dispatch the release workflow; that does
not make the workflow's private key available to local scripts.

## Replay provenance and boundaries

The owner explicitly authorized installing and running the read-only workflow,
clarifying that “do not wait for CI” prohibits test/build delivery gates, not
the real data read required by this request. No alternate credential, browser
session, new key, tests, or app build was used.

- Repository: `runta-dev/errand`, main commit
  `d45fe6d1e8af16cd2537fdad872aa8b387c88184`.
- Installed workflow: `.github/workflows/fennec-feedback.yml`, only
  `workflow_dispatch`; no push, pull-request, or schedule trigger.
- Successful run: `47376559486`, started 2026-12-05 00:29:42 (UTC+8), completed
  00:29:56 (UTC+8). Feedback output was emitted at 00:29:52 (UTC+8).
- Fennec source: `c7235f8cd8cdc9e3e238471a026fbb84177d9e47`, checked to belong
  to Fennec main before the read.
- Runtime: Ubuntu Actions runner, Bun 1.2.23; app ID `6836194568`.
- Command: `bun run app-store-connect.ts read --scope-file scope.example.json --summary`.

The three successful GET collections were
`/v1/apps/6836194568/betaFeedbackScreenshotSubmissions`,
`/v1/apps/6836194568/betaFeedbackCrashSubmissions`, and
`/v1/apps/6836194568/customerReviews`. No missing role or permission was observed
for these reads. The key's role name was not separately queried. Empty collections
did not exercise version enrichment, attachment fields, or nonempty event delivery;
this run does not claim those paths were validated against real records.

The retained workflow and adjacent `replay-workflow.example.yml` perform only a
metadata read and have no automatic trigger. Repeat manually with:

```sh
gh workflow run fennec-feedback.yml --repo runta-dev/errand --ref main -f source_sha=c7235f8cd8cdc9e3e238471a026fbb84177d9e47
```

This is not a continuous monitor or a way of provisioning a cloud credential.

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
No tests, compilation, or CI validation were run; the only Actions execution was
the authorized live API read described above.
