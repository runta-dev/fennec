# Discord Web sending and delivery receipts

`fennec-terminal discord web-send` uses the existing logged-in cloud browser.
It types into Discord's composer and observes the client's own message POST
through CDP. It does not extract a personal token or construct an authenticated
Discord API request.

## Background input

FEN-721 reproduced the failure in the Fennec bot DM on 2026-12-03.
The page had the correct channel path, a valid session, a focused composer and
the complete draft. The old Enter dispatch produced no send request during the
12-second confirmation window. Adding a character event alone did not fix it.
Enabling `Emulation.setFocusEmulationEnabled` in the temporary background tab
allowed the same draft to send: HTTP 200, message `1577953316384669749`.
The existing foreground tab is not activated or navigated.

The sender now enables focus emulation before input. Enter uses `keyDown` with
carriage-return text followed by `keyUp`; Shift+Enter needs that character event
to insert a newline. Before submission, the sender verifies the channel path,
composer focus and the complete draft. An unrelated existing draft is preserved
and sending stops. A matching draft is selected and replaced, never appended to.
Reply actions also wait for Discord's lazily loaded message menu instead of
assuming a hover button exists after a fixed 400-millisecond delay.

Composer serialization reads Slate text leaves and line boundaries. Discord's
Unicode emoji appear as inline images whose accessible text is a shortcode;
`innerText` therefore cannot verify the original draft. For those inline nodes,
the serializer reads only the nearest Slate element's Unicode surrogate through
its React fiber. It never reads client authentication state. Unsupported inline
elements or changed editor internals fail closed before submission, preserving
the draft. This dependency is covered by browser fixtures and live emoji tests.

## Route choice

| Route | Delivery confirmation | Dependencies |
| --- | --- | --- |
| Page `fetch` with the personal session token | Can inspect the HTTP response and message ID | Requires access to the client's authentication state and duplicating request construction, nonce handling, errors and any verification flow |
| Discord composer plus CDP network observation (selected) | Inspects the same POST response and message ID | Requires correct background focus, keyboard events and composer selectors; Discord constructs the request |

The incident demonstrates an input delivery failure, not an API restriction.
DOM input with network confirmation fixes the observed failure without adding
personal-token extraction. No direct-token send was performed during this
investigation. Neither route is evidence of exemption from account enforcement;
there is no measured comparison of their account-risk rates. Keep the existing
send pacing and stop on authentication or verification challenges.

## Confirmation and retry semantics

Success requires a 2xx response from the observed message POST, a valid returned
message ID, and matching channel, full content, reply target and nonce. An
optimistic DOM message or a prefix match is not a receipt. Rendering can lag
without making a successful send time out.

- `sent`: the server acknowledged the exact message; the result includes its link.
- `not_sent`: submission did not occur (the editor still contains the draft and
  no send request was observed), or Discord returned a definitive 4xx rejection.
- `delivery_unknown`: the request may have reached Discord but no conclusive
  receipt is available, including transport loss, 408 and 5xx responses. This is
  not treated as failure to deliver, and the operation must not be retried blindly.

Before Enter, a durable submission guard is saved in
`~/.fen/discord/web-send-receipts/`. Each private, mode-0600 receipt records the
before/after composer contents and focus, response status, nonce and message ID.
Do not publish receipts containing private message text. Authorization headers,
cookies and tokens are not retained. Console logs contain status and the receipt
path, not message text or authentication material.

An identical channel/reply/content operation returns its successful receipt for
ten minutes. `--request-id <stable-operation-id>` retains deduplication across
that operation's retries without the ten-minute expiry. Reusing an explicit ID
with different content or a different channel is rejected. Unknown outcomes do
not expire and block another submission with the same key. Check the actual
conversation before authorizing a new operation after an unknown outcome.
Definitively unsent operations can be retried. New intentional repetitions need
a new explicit operation ID or must be outside the automatic success window.

Sending and `discord-personal-dm` polling acquire the same shared-browser lock
with a cancellable wait. Ordinary contention does not fail either operation;
the caller's cancellation/deadline still bounds waiting. Each operation closes
only its own temporary tab and releases the lock.

## Regression coverage

`go test -race ./internal/discord` covers server acceptance without a DOM update,
lost responses and blocked retries, rejection, missing key delivery, full-response
matching, multiline input, existing drafts, unrelated drafts, wrong channels,
receipt permissions, token redaction, lock contention and cancellation. Live
tests require explicit authorization and must target a test conversation only.
