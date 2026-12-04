---
name: metronome
description: Maintain or restore the Metronome dashboard browser session using the existing keepalive routine; does not grant billing or payment mutation access.
---

# Metronome

The existing shared helper in `scripts/browser-keepalive.mjs` supports `metronome`. From this repository run `sh .agent/skills/metronome/scripts/check.sh`; it opens a temporary background tab through `fennec-terminal computer cdp`, checks the signed-in dashboard, closes that tab and emits a deduplicated routine event only on logout. It never exports cookies or browser tokens. This is browser-session health, not an API integration or permission to alter billing.

The helper's four-hour cadence is a starting point. Preserve an existing routine's interval and identity. Check the authorized account and session privately; a successful check does not prove API, payment or customer-data access. Use the supported interactive browser login when authorization is needed. Keep the existing browser profile, private registry, checkpoints and event keys; do not clear cookies or recreate the routine. Distinguish transport failure, lock contention and a real logout before asking the person to sign in.

Reuse the shared helper and normal routine logs. Do not start a second keepalive if an existing routine already covers the account. Never include account details, credentials or billing data in the skill. Read access does not authorize external messages, payments, plan changes or API-key rotation.
