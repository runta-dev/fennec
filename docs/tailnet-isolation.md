# Tenant isolation and worker revocation

FEN-839 separates control-plane network policy from application device lists.
Hiding a peer in Fennec does not prevent a root agent from using Tailscale directly.
The existing interactive Tailscale login does not install a tenant policy.
Until a trusted administrator applies the policy and assigns worker tags,
Fennec cannot promise that arbitrary user-selected tailnets isolate users.

## Policy generation

Build `cmd/tailnet-policy` on the administrator's computer. Provide an
authoritative inventory, with Fennec account IDs and verified Tailscale user
identities, never a device list supplied by a guest agent:

```json
{
  "administrators": ["network-admin@example.com"],
  "tenants": [
    {"id": "account-a", "users": ["a@example.com"], "ssh_users": ["worker"]},
    {"id": "account-b", "users": ["b@example.com"], "ssh_users": ["worker"]}
  ]
}
```

Run `tailnet-policy --inventory inventory.json > candidate-policy.json`.
The command only generates a complete candidate policy; it does not log in,
apply policy, enroll nodes, or change production. The default grant is
`autogroup:member` to `autogroup:self`: a new user can reach only devices owned
by the same Tailscale identity, even before any worker is assigned. Tagged nodes
are excluded from that default. Each registered account gets its own group and distinct
cloud/worker tags derived from its stable account ID. Only explicit policy
administrators own those tags. Users cannot belong to multiple tenants or
overlap with administrators. No cross-tenant or support grant is generated;
administrators' devices also receive only the default self access. Tailscale SSH requires explicit OS usernames; omitting
`ssh_users` creates no SSH authorization. Within a tenant all network ports
are allowed so existing applications work; narrow those ports only after
measuring the required flows.

The output contains bidirectional denial assertions for foreign users, cloud
nodes, worker nodes and policy administrators. Validate the exact candidate
against the actual control plane and assigned nodes. Do not append it beside
an existing wildcard ACL/grant: grants are additive. Do not replace a live
policy without reviewing unrelated networking and SSH requirements.

Deployment and worker enrollment must be ordered as follows:

1. Authenticate the Fennec account through the trusted enrollment process and bind
   its verified Tailscale identity to exactly one inventory entry.
2. Generate, validate and apply the full reviewed policy before advertising
   isolated onboarding. Existing interactive sign-in can then enroll user-owned
   cloud devices with self-only access by default. Do not share one Tailscale
   principal between different Fennec tenants: self means Tailscale ownership,
   not a Fennec account ID.
3. For tagged managed nodes, assign only that account's cloud or worker tag. Use a short-lived, single-use
   enrollment key. Never put a tailnet administrator token in a user's cloud.
4. Verify the enrolled node ID, assigned tags and peer allowlist. Reassignment
   requires revoking the previous network and SSH authorizations first.

The production policy diff and approved assignment process remain separate
rollout work. This change does not silently apply a policy to arbitrary tailnets
chosen in interactive login. Tailnet administrators retain administrative
inventory/control access even when their devices have no network grants.

## Removing a worker

Fennec now removes its ordinary SSH public key from the worker before forgetting
the local connection. It resolves the saved stable node ID from fresh Tailscale
status, requires a known SSH host key, uses the original cloud identity and opens
a fresh SSH connection. POSIX and Windows commands match the exact key type and
body, preserve other keys, serialize Fennec revocations, reject linked paths and
detect intervening file changes before replacement. Windows uses the same
administrator-vs-user authorized_keys location as bootstrap and preserves its ACL.

After rewriting the file, a second fresh connection must explicitly reject the
cloud SSH identity. A network timeout is not evidence of revocation. Failure,
offline status, missing identity, host-key mismatch or uncertain confirmation
keeps the local record for investigation; the UI must not report removal as
successful. Existing authenticated SSH sessions are not terminated.

Tailscale SSH access comes from the tailnet's SSH policy, not authorized_keys.
When the peer advertises Tailscale SSH on the selected port 22, removal is blocked
with an explicit instruction to revoke that policy authorization. This code does
not hold administrator credentials and cannot revoke that grant itself. A lost
reply after remote key removal can require administrator reconciliation: automatic
retry cannot authenticate with a key that has already been removed. Custom SSH
authorization backends also require review if the cloud identity remains accepted.

## Independent validation

`scripts/check-tailnet-isolation.sh` is run through `fennec-terminal build-exec`.
The manually dispatched **Tailnet isolation QA** workflow uses the existing Linux
self-hosted runner and does not add a per-push compilation gate or paid runner.
It runs race regressions for tailnet, relay and preview code, then a real-client
network test against pinned Headscale and Tailscale versions.

The test creates a private Docker network with no published host ports or external
routing. Nodes run userspace Tailscale without host networking, host routes or
NET_ADMIN. Each tenant has separate cloud, personal-device and tagged-worker
containers; an administrator's two unassigned personal nodes test the default
self-only grant and cross-tenant denial without any explicit tenant registration.
Personal-device containers run Linux: they are not macOS acceptance evidence.
The test checks exact peer lists, own-tenant application payloads, IPv4/IPv6
cross-tenant denial, Tailscale SSH success/denial, and real Fennec Add/Remove over
ordinary SSH including fresh-session rejection after key revocation. All nodes,
keys and networks are disposable and task-owned.

`FENNEC_TAILNET_QA_INVENTORY` can bind the fixture to dedicated Integration test
identities. It does not sign a Mac app into those accounts or create a Runta
runtime. Headscale validation is not Tailscale SaaS policy certification. The
installed-app manifest requires a dedicated FEN-839 QA account and explicitly
selected disposable worker; missing prerequisites return 75, never a false pass.

Still required before claiming production isolation: administrator-approved SaaS
policy validation; real QA Mac/cloud relay and preview smoke tests; verified
identity/worker assignment; and the approved production migration with rollback. No production
ACL, external user's device or third-party host belongs in this test suite.
