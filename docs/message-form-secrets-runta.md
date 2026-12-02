# Message form secrets: Runta integration proposal

Status: design only, password entry disabled. No service or storage deployment
is authorized. Other message forms ship independently (FEN-556, FEN-251).

## Existing implementation reviewed

Runta `origin/integration` at `006eec60`, inspected on 2026-12-02 (UTC+8).
This is a source review, not verification of the deployed API version.

- Public create/set requests accept a `value` over HTTPS. The adapter converts
  it to plaintext bytes for the internal SecretsService. Source:
  `crates/runta-api/src/public_openapi/handlers/secrets.rs`.
- Values use the existing OpenBao value store. Secret metadata exposes an ID,
  name and cache TTL. Public reads do not return the plaintext; the current
  metadata constructor sets `value_preview: None`. Sources:
  `crates/control/runta-secrets/src/value_store.rs`,
  `crates/control/runta-secrets/src/service/auth.rs`.
- Create/set/delete require `ManageSecrets`; get/list require `ReadSecrets`.
  These require an organization administrator and, for scoped API keys, the
  corresponding `secrets:manage` or `secrets:read` permission. Sources:
  `crates/runta-api/src/application/secrets.rs`,
  `crates/runta-request-context/src/lib.rs`.
- Runtime bindings support environment, file and egress injection. Egress
  rules constrain host/path and inject headers or query parameters. Worker
  resolution requires its certificate plus an expiring assignment capability
  bound to tenant/runtime/worker. Sources:
  `crates/control/runta-secrets/src/service/runtime_provision.rs`,
  `crates/control/runta-secrets/src/service/rpc.rs`.

## Proposed device and agent boundary

1. The signed-in native client submits the input directly to Runta's existing
   HTTPS secret creation endpoint using the person's protected authentication.
   It must bypass message/board RPC, previews, analytics and request-body logs.
   Clear the transient input after submission or when the view leaves focus.
2. The client retains only the returned ID and submits a reference bound to
   the originating project/message/field/session. The server must verify the
   reference's ownership and policy; never accept an arbitrary supplied ID.
   Strip all other response properties before creating the structured answer.
3. The owner receives only a restricted reference. Trusted Runta egress injects
   the value for the approved operation. Never expose a raw read API or deliver
   it into agent-readable environment variables or files. Do not give an agent
   a tenant administration key or permission to broaden the binding.
4. Preserve only safe operation status in agent responses. Egress injection
   alone cannot stop a destination from echoing credentials into its response;
   response-body suppression/redaction must be part of the trusted consumer.

## Gaps requiring a decision before implementation

- **Device encryption:** existing HTTPS encrypts transport, but create/set do
  not accept a device-sealed envelope. The API ingress receives plaintext.
  Keeping the earlier end-to-vault encryption requirement needs a sealed-write
  API and public-key discovery inside existing Runta services.
- **Purpose restriction:** existing runtime egress rules are useful, but the
  secret record does not carry an immutable allowed-use policy. A principal
  that can rebind a secret can choose guest file/environment delivery or a
  different destination. Add user-owned policy enforced on all binding and
  resolution paths, or explicitly approve a weaker trusted-controller model.
- **One use:** no atomic one-use grant exists in the reviewed secret API.
  Deleting after an HTTP request races with concurrent use and cached values.
  A grant consumed atomically before dispatch is required, with retries denied
  after uncertain delivery. This can use existing Runta storage; no new store.
- **Expiry:** cache TTL and worker assignment expiry are not secret/grant
  expiry. Add explicit grant expiry checked on each use, including cache hits.
- **Use API:** current egress resolution is a worker-only API, not a public
  status-only, fixed-operation consumer callable with a form reference.
  The trusted consumer needs destination/method/header or JSON-field binding,
  response suppression and redirect policy. Ordinary egress header injection
  does not cover arbitrary password submission bodies.
- **Logging and authorization:** verify deployed ingress/body logging and
  native authentication paths before enabling input. Source inspection alone
  does not prove production non-disclosure. Test cross-tenant IDs, rebinding,
  concurrent consume, expiry, retries, redirects and echoed response bodies.

Proposed Runta changes are limited to existing API/secrets/egress components
and their existing storage: sealed creation (if retained), restricted grant
issuance and validation, atomic consumption/expiry, and a safe operation
consumer. These changes are not implemented or deployed; await the person's
confirmation. Do not deploy the dormant standalone form-vault prototype.
