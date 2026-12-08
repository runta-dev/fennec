# Hosted Fenbase on Runta (FEN-1170 / FEN-1232)

Updated 2026-12-08 (UTC+8).

## Current implementation (using existing Runta capabilities)

The original FEN-1170 note assumed hosted Fenbase required a new Runta control-plane API and public TLS ingress before one-click creation could work. FEN-1232 revises that conclusion: Fennec already provisions Runta cloud computers (`POST /v2/runtimes`) and connects to them through the Runta SSH gateway (`ssh.runta.com` / `ssh.runta.xyz`), which enables `direct-tcpip` (`AllowTcpForwarding local`).

Fennec now implements one-click hosted Fenbase end to end on top of existing Runta APIs:

1. **Create cloud computer**: `runta.Client.CreateIsolated` (`POST /v2/runtimes`, `FENNEC_PURPOSE=isolated-v1`) + `WaitReady` (`status == "running" && !degraded && ssh_enabled`).
2. **Connect via SSH gateway**: `runta.Client.Connect` reuses `~/.config/fennec/cloud/runtime_key`, `/v2/ssh-keys`, `/v2/runtimes/{id}/ssh-keys`, and `/v2/ssh-host-key` (pinned host key).
3. **Bootstrap Fenbase & restricted `fenbase` SSH user**: ensures the Linux `fenbase` binary is installed at `$HOME/.local/fennec/bin/fenbase`, runs `fenbase init --data "$HOME/.local/fennec/fenbase" --user <user>` (password via stdin, never argv), starts `fenbase serve --data "$HOME/.local/fennec/fenbase" --insecure-loopback` on `127.0.0.1:7443`, creates a dedicated `fenbase` Linux system user (`/usr/sbin/nologin`) with a per-runtime ed25519 key (`~/.config/fennec/fenbase/ssh/<runtime-id>.key`) restricted via `authorized_keys` (`restrict,port-forwarding,permitopen="127.0.0.1:7443",permitopen="[::1]:7443"`) and a dedicated hardened loopback `sshd` on `127.0.0.1:2222` (`AllowUsers fenbase`, `ForceCommand /usr/sbin/nologin`, `PermitOpen 127.0.0.1:7443 [::1]:7443`, `PermitTTY no`, `AllowAgentForwarding no`, `X11Forwarding no`, `PermitTunnel no`), and creates the initial workspace via `workspace.create`.
4. **Return SSH-gateway URI & log in**: returns `fennec://<user>:<pass>@127.0.0.1:7443/<workspace>?ssh=fenbase@<runtime-id>.<ssh-gateway>` once, saves it as the current context (`origin: "runta"`), and reloads the daemon.

Both the daemon (`fenbase.hosted.create`, with `fenbase.status.hosting: "available"`) and CLI (`fen context create`) use this flow. All clients (`fen`, Desktop, Menubar) connect through `internal/fenbaselink` over SSH `direct-tcpip`.

## Remaining Runta platform gaps (not blocking one-click creation)

The SSH-gateway path works today without changing Runta's backend, but these platform improvements would make hosted Fenbase faster, more reliable, and accessible to non-SSH clients:

1. **Pre-installed `fenbase` binary / dedicated image**: Runta's default cloud computer image does not include `fenbase` yet, so the client currently has to upload a local `fenbase-linux-<arch>` binary over SSH when creating a server. Shipping `fenbase` (and its native harnesses) in the Runta image removes the upload step and lets macOS/mobile clients create servers without bundling a Linux binary.
2. **Managed process supervision & auto-start on VM resume**: Today `fenbase serve` is launched via `nohup` over SSH. If the Runta VM restarts or is paused/resumed across a host reboot, a Runta-managed systemd service (or image-baked unit) is needed so `fenbase` comes back automatically without client intervention.
3. **Auto-wake on SSH gateway connect**: If a hosted Fenbase VM is stopped/paused when a client reconnects via `?ssh=<runtime-id>@ssh.runta.com`, the client currently needs the VM to be running. Automatic wake-on-connect (or a dedicated Fenbase endpoint) would eliminate cold reconnect failures.
4. **Single-hop restricted SSH keys at the Runta gateway**: Today `runta-ssh-gateway` only accepts `<runtime-id>` as the outer SSH username and logs into the VM's platform `sshd` as `root`, so Fennec enforces the restricted `fenbase` user boundary on Hop 2 (`127.0.0.1:2222`). Supporting per-key forwarding/no-shell policies or `<guest-user>@<runtime-id>` routing directly in `runta-ssh-gateway` would allow single-hop restricted access without holding a root-capable `runtime_key`.
5. **Direct TLS / WebSocket ingress for non-SSH clients (iOS / Web / sharing)**: Clients that already have Fennec's Runta SSH key work over `?ssh=`, but sharing a connection string with a teammate or connecting from iOS/browser without SSH key provisioning still needs either Runta-managed TLS ingress (`wss://*.fenbase.runta.cloud/v1`) or a Runta device-token-authenticated tunnel.
6. **Server-side credential rotation & lifecycle API**: Listing/deleting hosted Fenbase instances separately from general cloud computers, rotating SCRAM passwords without SSH access, and automated workspace backups to object storage remain future Runta-side capabilities.
