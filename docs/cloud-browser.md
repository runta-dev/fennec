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
configuration in Runta commit `006eec600be56dfef6c62c397512a9eb761f48f9`
pins the `clean` image to `base:20260815T201502Z`. This is source configuration,
not a readback of the deployed catalog. Fennec currently omits `image` from
managed creation requests and inherits the server default (`clean` in that
configuration). A newer rootfs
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

### Background Desktop acceptance

Start the temporary synthetic login site and real board project on the cloud:

```sh
go run ./scripts/computer-acceptance --output /tmp/computer-acceptance \
  --terminal "$HOME/.local/fennec/bin/fennec-terminal"
```

Keep it running during acceptance. `session.json` contains the project and
browser IDs. The test account is `demo` with access code `desktop-paste-ok`.
The local `/state` endpoint records only whether click, typing, paste and
login succeeded. SIGTERM closes the browser and removes the temporary project.

Launch a separate signed Desktop copy with `FENNEC_DESKTOP_SHOT=/tmp/browser.png`
and `FENNEC_DESKTOP_SHOT_BACKGROUND=1`. Do not enable fixture preview mode:
completion must arrive through the real board poll. Write `main:PROJECT` to
`/tmp/browser.png.request` to select the temporary project.

For a native input probe, write JSON to `/tmp/browser.png.computer.json`, then
write `computer-probe:ID` to `/tmp/browser.png.request`. Supported actions are
`inspect`, `click` (WebView point coordinates `x`, `y`), `type` (`text`), `tab`,
`enter`, `paste` (`text`), `expand`, and `collapse`. These hooks are disabled
outside explicit background screenshot mode. They send native events to the
test window, never global input. Paste uses an isolated process-local named
pasteboard and the native Cmd+V path. It leaves the user's general pasteboard
unchanged. The result records foreground PID and clipboard change count
before/after, responder, window number, and native clipping geometry.

1. Click **Check click**, type the username, and paste the access code. Check
   the three `/state` flags and take a screenshot after each action.
2. Expand, operate the separate window, and submit the login. Confirm
   `signed_in` and `fen computer status ID` reporting `/welcome`.
3. Write `scroll-up:N` to the request file to move the test channel. Check
   partial clipping, fully culled inline content, and the expanded window
   remaining usable. Return with `scroll-up:0` and collapse the window.
4. Call `fen computer done ID`; wait for the actual board update. Verify the
   completed badge and `{"surface":false}` from a fresh native probe.

`computer-shot:ID` writes a real WKWebView PNG to `/tmp/browser.png.web.png`.
The ordinary GPUI PNG captures layout but omits native subviews: retain both
images with geometry metadata rather than interpreting its blank native slot
as an empty browser. Background checks establish interaction and state, not
foreground animation smoothness.

Cmd+V is handled by the native WebView and forwarded to the noVNC paste
handler. GPUI lets a focused native child handle key equivalents first.
Active browser surfaces survive inline list culling; only their inline
containers are hidden, so an expanded window stays connected during scrolling.

Acceptance on 2026-12-02 used the existing Ubuntu cloud computer and a separate
MacBook Desktop window with real board data. Native click, typing and Cmd+V
set all three synthetic-site flags. The expanded window submitted the login;
`computer status` reported `/welcome`. Scrolling moved the inline container
from a 215-point clip to its full 298-point height, then to a zero-height
offscreen clip. The expanded window remained present during that scroll check.
After `computer done`, a real board refresh left only the standard Done badge
and the native probe reported `surface:false`. Every input probe preserved
the foreground PID and system pasteboard change count. Evidence is retained
with the FEN-559 queue report; the background checks do not claim physical
foreground input or a fresh managed runtime test.

### Fresh managed machine acceptance

This remains a separate paid provisioning check. After the account owner
authorizes a bounded temporary runtime, read the authenticated `/v2/images`
catalog, select and record the cloud-computer base ID and resolved bundle,
then create a uniquely named test runtime with that explicit image. Verify
dependencies without running the existing-machine setup script. If the base
lacks dependencies, publish a derived base before changing Fennec's default.
Open the browser through Desktop, complete the synthetic login, delete the
test runtime, and confirm its deletion. Never use the existing runtime's
installed packages as evidence for the fresh image.

## Rebuilding the browser client

Install `@novnc/novnc@1.5.0` and `esbuild@0.25.12` in a temporary directory.
Set `NODE_PATH` to its `node_modules`, then run its esbuild executable:

```sh
esbuild internal/computer/web/client.js --bundle --minify \
  --outfile=internal/computer/web/bundle.js
```

noVNC's MPL-2.0 license is included as `NOVNC-LICENSE.txt`. Its unmodified
source is available in the npm package `@novnc/novnc@1.5.0`.
