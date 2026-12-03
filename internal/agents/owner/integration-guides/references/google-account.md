# Google Account

## Implementation and authentication

The packaged `browser-keepalive` helper is implemented in `scripts/browser-keepalive.mjs`; check its installation on the cloud computer. Example: `browser-keepalive --service google`. It uses the persistent shared browser profile and the signed-in account page, not an exported browser token. A worker prepares the interactive cloud browser when the person must sign in, and verifies the intended account before completing the login screen.

Configure the intended browser/profile privately. Never ship a profile, cookies, mailbox address or account chooser state. Do not assume account index zero remains the intended person after another account is added.

## Cadence and deduplication

The existing deployment checks every six hours as a low-cost session keepalive, not as a feedback inbox. That interval is suitable only when actual message Monitors detect their own auth failures promptly. Shorten it if measured session expiry demands it; do not repeatedly open expensive browser checks without evidence. Expiry event keys use `browser-keepalive-<SERVICE>-<DAY>` to avoid repeated wake spam.

## Connection and recovery

Use service `google-account`; an authenticated account page establishes browser-session health only. Gmail delivery and Drive/Docs OAuth must report their own capabilities. If shown together, represent `Browser`, `Gmail`, and `Docs OAuth` as independently checked parts. Do not mark them all connected from the keepalive response.

Transient navigation failure, profile-lock contention and a login redirect are different outcomes. Reuse the shared browser coordination, bound retries and preserve the profile. Report reauth when the account really needs sign-in, with an actionable same-message login entry through the owner's setup flow. Do not clear cookies or sign out a shared profile to repair one Monitor without authorization and impact review.

This is health monitoring, not message intake, and has no reply path. Gmail uses the Email recipe; document operations use Google Docs. A healthy Google browser cannot refresh an unrelated revoked API OAuth grant.
