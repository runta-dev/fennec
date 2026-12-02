# Native Apple sign-in on iPhone

The native request asks for both email and full name. Email was already requested
in the initial native release. Full name is not a prerequisite for the email scope.
Apple documents that identity tokens include email on later responses, although
the separate credential name/email fields are only supplied at initial consent.
Do not infer an absent token email from an absent credential email.

Native response diagnostics report only claim presence, the private-email boolean,
and audience/issuer/nonce comparisons. Parsing these claims does not authenticate
them: Supabase still verifies the original, unmodified token. No token, email,
subject, nonce value, or name enters logs. If sign-in fails, these facts appear
with the safe error detail. Historical tokens are not retained.

Some native Apple sessions have no email even though Supabase accepts the ID
token. Runta requires a verified email for admission. When the native exchange
returns an empty user email despite a token email, the client asks Runta to recover
the canonical email from the authenticated user's single, verified Apple identity.
Runta does not trust client-supplied email or editable user metadata. On an explicit
refresh-required response, the client refreshes the Supabase session once and
registers the resulting session normally. Conflicts never trigger account merging.
Missing token email still stops before exchange with reauthorization instructions.
Failed recovery shows a localized explanation; no browser opens automatically.
The refresh token stays in memory and is never saved or exposed in diagnostics.

Release validation exports a local IPA before uploading. It checks both the
distribution signature and embedded profile for the Apple entitlement and the
expected application identifier. If an unsigned archive loses the capability
during export, the release script preserves the source entitlements with an
ad-hoc archive signature and exports again. A missing capability blocks upload.

Native authorization failures record the environment, allowlisted NSError domain,
numeric code, and one underlying domain/code in the `AppleSignIn` OSLog category.
The sign-in error details expose the same diagnostic. Descriptions, userInfo,
tokens, email addresses, and nonce values are never included. A failure at this
stage happens before Supabase ID-token verification; check the device signature
and provisioning profile before changing provider credentials.

Exchange failures include an allowlisted stage (`oauth_start`, `id_token`,
`session`, `organizations`, `device_key`, or `keychain`), HTTP status, safe reason
code, and timestamp. Both Supabase OAuth error envelopes and flat error responses
are recognized without exposing their raw descriptions. Tap the sign-in failure
to see details and the selected environment; even an otherwise empty diagnostic
has a safe fallback and timestamp. The UI also records the sanitized diagnostic
in OSLog. Synthetic exchange tests and the debug-only failure preview verify
diagnostics, not successful authentication with a real Apple account.

The login screen uses Apple's logo and localized Sign in with Apple text in a
black or white button, opening AuthenticationServices' native authorization.
The logo path comes unchanged from Apple's `Logo-Sign-in-with-Apple.dmg`
on the Apple Design Resources page; the sample square background is removed.
Button text uses the shared translation
catalog because the system button does not follow the app's language override.
The app requests an identity token bound to a fresh SHA-256 nonce. The shared Go
account manager retains the original nonce only in memory and exchanges the
identity token with the selected environment's Supabase Auth `id_token` grant.
Only that verified Supabase session reaches Runta's existing session registration,
organization selection, and scoped device API-key flow. The device API key is
saved in the existing per-environment Keychain store. Apple and Supabase tokens
are not included in account snapshots or diagnostic messages.

The app entitlement is `com.apple.developer.applesignin = [Default]`, for bundle
ID `com.runta.fennec.ios`. The Apple Developer App ID and the distribution profile
must support Sign in with Apple. The TestFlight workflow uses the existing
release signing setup; it does not need the Apple OAuth signing key on a worker.

## Integration acceptance

1. Install the TestFlight build. Tap the fox logo five times and select
   **Integration**. Confirm the **INT** badge before signing in or deleting an
   account. This choice has its own Keychain entry.
2. Select **Sign in with Apple**, complete Apple's system consent, and confirm
   the app reaches its signed-in screen. Use a disposable account that has no
   existing Runta identity to verify registration. An Apple identity with the
   same verified email as an existing identity may link to that existing user;
   this does not prove new-account registration.
3. Sign out and repeat Apple sign-in. Verify two `login_succeeded` events and the
   same user UUID and organization. Neither callback may fail because Apple
   token storage is unconfigured.
4. In Account, select **Delete account**, confirm, and complete deletion in the
   integration Dashboard sheet. Use only the disposable test account. Confirm
   removal and the server's warning when Apple revocation credentials are
   unavailable. Actual Apple grant revocation remains a separate backlog item.
5. Cancel Apple consent, then retry. Verify cancellation leaves the login choices
   usable. Switch environments and confirm a previous authorization cannot
   complete in the new environment.

Native Apple authorization does not return an Apple refresh token. This flow
therefore does not configure token custody or revocation credentials. The backend
continues to enforce pending-deletion restrictions and existing identity checks.

## Automated checks

Native tokens without a nonempty email claim stop before any ID-token exchange
or login-start request. The app explains how to reset Apple consent. This local
payload check can only reject; Supabase still verifies the unmodified token.
Credential profile email and authorizedScopes are not admission checks. If a
token has email but the verified Supabase session does not, browser fallback
remains available; no mailbox is inferred or backfilled.

- `go test -race ./internal/account ./mobile`: verified-session registration,
  nonce binding, rejected tokens, cancellation, expiry, replay, and pending
  deletion restrictions.
- `make check`: Go vet, formatting, source-language and localization checks.
- Xcode `NativeLoginTests`, `AccountDeletionTests`, `AppleLoginUITests`, and
  `AccountDeletionUITests`: bridge behavior and English/light, Chinese/dark UI.

Simulator UI and mocked provider tests do not prove real Apple account consent.
Record the actual TestFlight account-test times and server events separately.
