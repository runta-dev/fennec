# Subscription reset capability

FEN-547. Verified 2026-12-02 at 12:10 (UTC+8). No reset was consumed.

## Codex Pro and Business

The official Codex backend client implements both reading reset credits and
consuming a specific credit. These are ChatGPT account endpoints, not API-key
billing credits or an inferred number of resets per plan:

- `GET /backend-api/wham/usage` includes
  `rate_limit_reset_credits.available_count` when the account reports it.
- `GET /backend-api/wham/rate-limit-reset-credits` returns the count and individual
  credit IDs, statuses, and expiry times.
- `POST /backend-api/wham/rate-limit-reset-credits/consume` accepts `credit_id`
  and `redeem_request_id`. The latter is an idempotency key. Outcomes include
  `reset`, `nothing_to_reset`, `no_credit`, and `already_redeemed`.

These calls use the account's ChatGPT OAuth bearer token and account ID, with
the official client's headers. The official app-server implementation rejects
API-key authentication for this operation. Grants and their expiration are
account-specific; neither the plan name nor the allowance percentage establishes
a credit count. No dry-run was found in the inspected client implementation.

Primary source files, retrieved from OpenAI's repository:

- https://github.com/openai/codex/blob/main/codex-rs/backend-client/src/client/rate_limit_resets.rs
- https://github.com/openai/codex/blob/main/codex-rs/app-server/src/request_processors/account_processor/rate_limit_resets.rs
- https://github.com/openai/codex/blob/main/codex-rs/app-server/tests/suite/v2/rate_limit_reset_credits.rs

The configured cloud Magpie (`0.1.4177-runta.7`) returned Pro: **1** and
Business: **3** in a read-only quota request. These are observations at the time
of research, not fixtures or promised future counts.

## Claude Code Ultra and Team

The installed official Claude Code CLI (`2.1.332`) contains `/limit-reset`,
`/api/oauth/usage?cedar_ember=1&skip_spend=1`, and `/reset_rate_limits` strings.
This establishes that the CLI contains a reset feature; it does not establish
eligibility or the number of grants on either configured account.

Historical Magpie code used `cedar_ember.eligible`, `grants[].resets_left`,
`ends_at`, `paused`, `usable_now`, and `next_grant_id`. It consumed a named
grant with `POST /api/organizations/{org}/reset_rate_limits` and the account's
Claude OAuth credentials. That integration was removed in Magpie commit
`9bf6d43527a74caba8599dcc44aa0d5ce757afa3` on 2026-10-01 in favor of using
Claude Code itself. This was a Magpie integration decision, **not evidence
that Anthropic removed resets**. Do not reinstate the historical endpoint on
the strength of old source alone.

The current official commands documentation describes `/usage` and
`/usage-credits`, but does not document a machine-readable reset-credit API or
an unattended `/limit-reset` contract. Usage credits are billed extra usage,
not a finite count of reset grants:

- https://code.claude.com/docs/en/commands
- https://code.claude.com/docs/en/interactive-mode

A read-only `claude -p /usage` using the cloud's native Claude configuration
returned allowance windows and activity statistics, with no reset count.
Magpie's current quota report returned no `resets` object for either Ultra or
Team. Fennec therefore displays neither a count nor a reset button for them.
This is an integration/verification limit, not a claim that those plans have
zero resets. No undocumented Claude consumption call was made.

## Fennec integration

Fennec continues to read Magpie rather than duplicating vendor credentials or
provider clients. It preserves known Codex counts, including an explicit zero;
missing, malformed, unsupported, or unreadable data stays absent. A button is
available only with a positive count, an account identity, and a specific credit
ID. The action sits on the weekly renewal line and uses the shared message-button
style. English and Chinese copy follow the app language.

`POST /v1/usage/reset` requires explicit confirmation and an exact account/credit
pair. It rechecks that pair, serializes reset work, then calls Magpie's existing
private web control endpoint `POST /api/usage/codex-reset`. Fennec's existing
`magpieweb.Cloud` authenticates that process with an ephemeral cloud-only cookie;
vendor tokens never reach the desktop. Magpie resolves OAuth and rechecks the
named credit before consuming it, without substituting the next credit. Its
separate `/v1/magpie/quotas/codex-reset` gateway endpoint also exists, but requires
a full-access gateway key even on loopback; Fennec does not create or bypass one.

An error or lost response is not automatically retried. The user is told to
check usage before retrying. A successful or uncertain operation requests a
targeted Magpie quota refresh and invalidates Fennec's two-minute cache after
any earlier read finishes. Owner pacing and FEN-530 dispatch read that same
`Store.SubscriptionUsage` cache. Desktop reads started before the reset cannot
overwrite its result. Reset changes also wake usage watchers.

The iOS app currently has cloud billing/resource usage, but no subscription
Usages view or corresponding weekly rows. No unrelated iOS screen was added.

## Verification

- Go tests cover known versus absent counts, unsupported providers, confirmation,
  exact account/credit validation, stale-credit replay, quota-cache refresh, and
  uncertain outcomes without retry.
- The private-panel transport test checks authentication, endpoint, method,
  exact credit identity, and a single outbound request using a mock server.
- GPUI tests exercise real button clicks for reveal, cancellation, confirmed
  mock success, and mock transport failure, including the updated count/allowance
  and absence of a Claude reset button.
- Source-language/localization checks and the macOS release build passed.
- All consuming flows use mocks. Real-account verification is read-only.
