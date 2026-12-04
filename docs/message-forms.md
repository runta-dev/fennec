# Inline message forms

Password entry is disabled in this delivery, including both native clients
and the advertised agent tools. Do not deploy the standalone vault prototype
described below. The approved direction is existing Runta secrets/OpenBao;
see [the integration proposal](message-form-secrets-runta.md) for API findings
and changes awaiting confirmation. The vault sections below are historical
implementation notes, not deployment instructions for this release.

The owner calls `form` with `question` and `form`. The form kind is `form`,
`decision` (approve/decline), or `task` (done/cannot). Optional `number` routes
the response to a thread. Ordered fields have stable IDs, labels, required
flags, and kinds `single`, `multi`, or `text`. Choice fields have
`{id,label}` options and optional Other input. Text formats are `email`, `url`,
and `number`. `stepwise` shows one field at a time.

Thread agents send the same schema on stdin:

```sh
fennec-terminal thread form PROJECT NUMBER AGENT SESSION < question.json
```

```json
{
  "question": "Choose a region.",
  "form": {
    "kind": "form",
    "fields": [{
      "id": "region", "label": "Region", "kind": "single", "required": true,
      "options": [{"id": "sg", "label": "Singapore"}, {"id": "jp", "label": "Tokyo"}],
      "other": true
    }]
  }
}
```

Use decision only when the person must approve a recommendation. Use task when
the person must sign in, configure an account, or install an app. A cannot
response tells the owner to ask what blocks the person. Existing proposal and
Mark done cards retain their stored representation and presentation. Both
clients send their actions through the same `FormSubmission` model; legacy
HTTP endpoints remain available.

## Delivery

`POST /v1/projects/PROJECT/main/forms/MESSAGE` validates the complete response
and atomically persists it with the owner wake. The answer becomes structured
JSON in the owner's next turn. Internal response events are hidden from channel
history. Completed controls collapse into a trailing localized state label.

A form for a native waiting question captures its exact `question_id`. Preserve
the question's item order, labels, option order, and required fields. Permission
questions need a decision form. Delivery uses the same answer path as `thread
answer`, with question/session fencing and an origin marker for retry safety.
Replaced questions close their old controls. Other thread forms use a
deduplicated structured follow-up. Accepted answers remain accepted if immediate
delivery fails; the event pass retries delivery without another user submission.

## Passwords and restricted references

Password fields require a fixed `use` operation that the client shows before
entry. It accepts a public HTTPS URL, method, and exactly one secret placement:
`header` (with optional prefix) or `json_field` (with optional nonsecret body).

```json
{
  "id": "api_key", "label": "API key", "kind": "password", "required": true,
  "use": {
    "url": "https://api.example.com/connect", "method": "POST",
    "header": "Authorization", "prefix": "Bearer "
  }
}
```

The device seals the value before any board RPC using NaCl anonymous boxes and
a public key pinned in the signed client (`formvault.ClientPublicKey`). The
encrypted envelope binds the generated reference, project, question message,
session, field, and entire approved operation. The board forwards only this
envelope to the separate HTTPS vault and stores only an opaque reference in
the response and owner wake. Plaintext ingestion is refused. A compromised
board cannot replace the recipient key or change the bound destination.
The Desktop uses the local bundled terminal helper over stdin; iOS uses the
same Go implementation on the device. Neither sends plaintext over board RPC.
The vault encrypts grants with AES-256-GCM and authenticates their reference
digest. Its durable transaction consumes a grant before making its one allowed
request, including when that request fails. Concurrent calls and crash recovery
cannot repeat the operation. Grants expire after one hour; periodic cleanup
removes expired ciphertext while keeping replay tombstones.

The owner calls `secret_use` with message, field, and reference. A thread uses:

```sh
fennec-terminal thread secret-use PROJECT NUMBER AGENT SESSION <<'JSON'
{"message":42,"field":"api_key","reference":"secret:OPAQUE_REFERENCE"}
JSON
```

The server checks the original project, field, message, and recipient session.
The destination and operation cannot be changed at use time. The vault never
returns the value, response body, response headers, or downstream error text:
the tool receives only the HTTP status. Redirects and private/metadata
destinations are blocked. Do not retry an uncertain use: its reference may
already be consumed. Request a new form when another operation is necessary.

No payment data is supported. Current consumers are fixed HTTPS operations;
there is no raw-secret retrieval, arbitrary shell injection, or file export.

## Deployment boundary

`cmd/fennec-form-vault` must run outside agent computers, with persistent private
storage and a server-only encryption key. Do not run it beside an agent or give
an agent access to its key, data volume, debug endpoint, or administrative
identity. Service output must not include HTTP bodies. Disable core dumps and
debug access in the deployment. Protect the key separately from data backups.
Run one service instance against one durable SQLite volume. Do not deploy
independent replicas or ephemeral copies of the database: replay tombstones
must survive every restart and remain authoritative for every request.

The service requires:

```text
fennec-form-vault --data /var/lib/fennec-form-vault \
  --key-file /run/secrets/form-encryption-key \
  --ingestion-token-file /run/secrets/form-ingestion-token \
  --tls-cert /run/tls/cert.pem --tls-key /run/tls/key.pem \
  --listen 0.0.0.0:7843
```

The key file contains 64 hex characters; configuration files must have no group
or other permissions. Generate the key on the trusted service host. The board
needs only `FENNEC_FORM_VAULT_URL` and `FENNEC_FORM_VAULT_INGESTION_TOKEN`; the
latter permits creation only, never reading or replacing existing grants.
Without this configuration, password form creation fails closed.

Run `fennec-form-vault --key-file PATH --public-key` on the trusted service
host and pin its public output in `formvault.ClientPublicKey` before building
the clients. Never copy the server key to a developer or agent computer.
The public-key pin is currently deliberately empty: no trusted service has
been deployed or selected. Device entry and password form creation therefore
fail closed, even if a board process sets its vault environment variables.

## Acceptance status

An isolated real owner run through Magpie posted a form, received the HTTP
selection on its next wake, created a task for Tokyo, and confirmed that action.
Automated tests cover native question identity, legacy action compatibility,
encryption, restart recovery, one-time use, expiry, private destination refusal,
and secret-free responses. No real credentials are used in tests.

The trusted vault deployment and its production configuration remain release
gates. Native verification, upstream integration, and the MacBook installation
must be completed against the final configured build before delivery.
