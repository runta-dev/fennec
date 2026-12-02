# SSH over HTTPS

The standalone CLI and resident SSH carrier try the Runta SSH gateway first.
TCP connection and SSH authentication share a ten-second deadline. Network
errors and handshake timeouts trigger a WebSocket connection over HTTPS.
Authentication failures and rejected host keys do not trigger a fallback.

Use `FEN_SSH_TRANSPORT=auto` (default), `ssh`, or `https` when starting the
daemon. To change an already running standalone daemon:

```sh
fen daemon stop
FEN_SSH_TRANSPORT=https fen projects
```

The HTTPS endpoint is `wss://runfennec.com/connect/ssh`, with
`fen-ssh-v1` as its WebSocket subprotocol. Integration uses
`/connect/ssh/integration`. Each endpoint has one fixed upstream gateway on
port22. The relay accepts no target parameter, browser Origin, cookies or
Runta bearer tokens. SSH authentication and the host key pinned from the
authenticated Runta API remain inside the end-to-end SSH connection. The
relay cannot read session commands. Self-hosted and custom SSH endpoints
continue to use their own direct connections; forced HTTPS fails explicitly.

The website Worker forwards bounded binary frames through Cloudflare's TCP
socket API. It explicitly selects `binaryType = 'arraybuffer'`: Cloudflare's
standard WebSocket behavior defaults to Blob frames from2026-03-17. A banner-only
probe cannot detect a broken client-to-server direction; use the gated live SSH
key-exchange test as well as real authenticated CLI acceptance.
It closes idle connections after120 seconds; the existing SSH
carrier keepalive keeps active resident connections alive. It limits pending
client data to4MiB and each WebSocket message to64KiB. The daemon retains one
resident SSH transport with its existing channels and ownership checks.

## Why a tunnel

Runta's existing `/v2/runtimes/{runtime_id}/exec/stream` API streams one
execution. Fennec also uses SSH channel multiplexing, forwarding, and its
retained transport worker. An execution stream is not a drop-in replacement
for those capabilities. The fixed-target relay preserves these semantics
without giving the credential-free transport worker a bearer token or
starting a new remote process for every command.

## Grok Bot evidence

In the real private Grok Bot test on2026-12-03 (UTC+8), DNS returned198.18.0.1
for both the SSH gateway and the HTTPS website. Proxy environment variables
were absent; HTTPS succeeded, while TCP22 connected without an SSH banner.
`ssh-keyscan -T 10 ssh.runta.com` returned no keys after ten seconds. This
supports a transparent proxy/protocol compatibility diagnosis. The Bot's
available environment documentation did not describe an outbound port policy;
whether SSH is explicitly prohibited remains unknown. The relay uses the
normal supported HTTPS path; it changes no Bot firewall or proxy policy.

`fen projects` and `fen threads` allow20 seconds for the cloud connection,
then exit5 with status and HTTPS recovery guidance. Initial preparation can
continue in the background; retry after `fen status` reports readiness.
