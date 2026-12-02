# Cloud browser messages

The Linux browser uses the TigerVNC server from Runta's cloud-computer
implementation (`assets/runta-vnc-session`). It keeps the same 1280x720,
24-bit RFB display and shared input semantics. Unlike Runta's full XFCE
session, it starts only Openbox and a Chromium application window, with
X authentication and a mode-0600 RFB Unix socket. There is no VNC TCP listener.

The client reuses Errand's noVNC 1.5.0 dependency, shared-session setup,
scaled viewport and fixed remote resolution. Fennec replaces Errand's public
VNC gateway/tickets with the existing authenticated resident byte stream.
The local daemon's loopback WebSocket bridge accepts only its own origin.
Desktop hosts noVNC in a nonpersistent WKWebView. Browser credentials stay
in the Linux profile; the WebView only receives RFB pixels and input.

## Setup

For an existing Debian or Ubuntu machine:

```sh
bash deploy/computer/setup.sh
```

The installer is repeatable. Debian installs Chromium; Ubuntu amd64 uses
Google's signed Chrome apt repository, as Runta does, to avoid the Chromium
Snap dependency. Root launches the browser as the dedicated unprivileged
`fennec-browser` account. Chromium's sandbox stays enabled.

Docker's default seccomp profile blocks Chromium's namespace sandbox.
`fen cloud byoc deploy` supplies `internal/byoc/browser-seccomp.json` for new
containers. Manual deployments must pass this file with `--security-opt
seccomp=...` (see `deploy/byoc/README.md`). This preserves Chromium's sandbox
and the syscall allowlist; it does not use privileged containers or an
unconfined seccomp policy. Both the Ubuntu VM and the Debian container with
this profile pass the live browser login test. Existing containers must be
recreated with their existing home volume and this option to use the browser.

The seccomp profile is reused without modification from Microsoft Playwright,
`utils/docker/seccomp_profile.json` at commit
`6160f8f2f0c64f7c680f8dc8755ce64b3f0b80e9`, under Apache-2.0. Its license is
included beside the profile. It adds the namespace operations needed by
Chromium to Docker's default profile.

`deploy/byoc/Dockerfile` includes the same dependencies for new self-hosted
machines. `deploy/computer/Dockerfile` can extend an existing Fennec image.
Runta-managed image rollout must be verified separately: the production
catalog still pins the `clean` image to `base:20260815T201502Z`. A newer rootfs
build script containing VNC does not prove that this published bundle includes
it. Until an updated managed base is published and checked, use the setup
script on those machines. Runta images can use their existing unprivileged
`runta` account if the dedicated browser user has not been provisioned.

## Agent commands (on the cloud computer)

```sh
fen computer start PROJECT https://example.com/login 'Sign in to continue'
fen computer status ID
fen computer done ID
```

The cloud terminal binary also accepts these commands as
`fennec-terminal computer ...`. Start posts a normal agent message containing
the browser attachment and returns its ID. Status includes current page URLs
and the private profile path. After independently checking the desired page
or application state, the agent calls `done`. The browser processes stop and
the message becomes the standard completed state. Profiles remain private
under the browser user's `.fennec-computer` directory for subsequent work;
they are not uploaded or included in reports.

## Verification

```sh
FENNEC_COMPUTER_LIVE=1 go test -race -v ./internal/computer
go test ./internal/board ./internal/terminalstream ./cmd/fennec-terminal
make check
```

The live test launches the real browser, negotiates RFB over its Unix socket,
receives a framebuffer update, types a synthetic login through RFB keyboard
events, and checks the resulting URL. It closes only processes it started.
Desktop acceptance additionally requires a real message, pointer input,
Cmd+V, expansion, scroll/overlay clipping, and completion in a background
test window. These UI checks are not replaced by the Linux test.

## Rebuilding the browser client

Install `@novnc/novnc@1.5.0` and `esbuild@0.25.12` in a temporary directory.
Set `NODE_PATH` to its `node_modules`, then run its esbuild executable:

```sh
esbuild internal/computer/web/client.js --bundle --minify \
  --outfile=internal/computer/web/bundle.js
```

noVNC's MPL-2.0 license is included as `NOVNC-LICENSE.txt`. Its unmodified
source is available in the npm package `@novnc/novnc@1.5.0`.
