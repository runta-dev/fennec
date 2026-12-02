# Cloud browser messages

The Linux browser uses the TigerVNC server from Runta's cloud-computer
implementation (`assets/runta-vnc-session`). It keeps the same 1280x720,
24-bit RFB display and shared input semantics. Unlike Runta's full XFCE
session, it starts only Openbox and a fullscreen Chromium application window, with
X authentication and a mode-0600 RFB Unix socket. There is no VNC TCP listener.

The client reuses Errand's noVNC 1.5.0 dependency, shared-session setup,
scaled viewport, fixed remote resolution, read-only preview/fullscreen interaction
pattern, and visual-frame readiness check. Fennec replaces Errand's public
VNC gateway/tickets with the existing authenticated resident byte stream.
The local daemon binds a system-assigned loopback port and atomically publishes
its URL in `~/.config/fennec/ipc/computer.endpoint` (mode 0600). The URL includes
a fresh random capability for every daemon start. All HTML, script and WebSocket
requests require that capability and the matching Host/Origin; knowing another
user's port does not authorize access. Desktop reads only its user's IPC file,
refreshes it off the UI thread while browser surfaces exist, and reloads existing
surfaces when the daemon replaces the endpoint. There is no fixed-port fallback.
The daemon removes its own endpoint on shutdown without deleting a replacement.
Desktop hosts noVNC in a nonpersistent WKWebView. Browser credentials stay
in the Linux profile; the WebView only receives RFB pixels and input.

The rounded inline image is a live, read-only preview below the message text,
inside the same bubble. Clicking it expands its existing native container into
a fullscreen overlay within the Desktop window without reparenting the WebView.
Only that view accepts remote input. Esc, the close control, or a click outside
the browser returns to the channel. Leaving the browser releases pointer capture
and pressed keys; clicking inside restores browser focus. No system-wide event
tap, pointer lock, or separate window is used. The overlay uses the shared
dialog timing curves, including Reduce Motion, for its native layer fades.

Mouseleave releases remote input but keeps the WebView's native responder so
Escape still works. Closing restores the actual GPUI view, not AppKit's
accessibility container. The close control uses the shared close SVG and palette.
The fullscreen geometry remains stable until the exit fade finishes; closing
does not destroy noVNC or mount a new preview. Native placement uses final paint
clipping, and an unready view has a same-size rounded placeholder.

The native regression driver is `scripts/computer-acceptance/desktop/main.go`.
Build it for Darwin and run against an independent background Desktop instance
with `--shot`, `--browser`, `--project`, and `--output`. The default phase checks
natural native focus, typing, private Cmd+V, mouseleave/reentry, Escape and the
close button. `--phase scroll` checks clipping and preview restoration. Append
a message with the synthetic-site helper's `--append-project` option and repeat
the scroll phase to verify board refresh. Every action asserts unchanged
foreground application and general clipboard. The driver also asserts stable
WebView parent identity. A `frame-start` trace measures main-runloop timer gaps,
not displayed frame rate; background throttling prevents a smoothness claim.

`--phase unfocused` verifies that fullscreen keys do not fall through to the
channel composer before clicking the remote canvas. Native GPUI keyDown/keyUp
fallback ignores keys while the cloud WebView owns the native responder.
The regular focus phase also reads back the synthetic channel input to detect
remote typing leaks. `--phase channel` first checks the restored native GPUI
responder, then explicitly focuses the test composer and sends native text keys;
it verifies the resulting text without submitting a message. This controlled
focus setup is not a physical background mouse/IME usability test. Do not use
the private WebView clipboard shim to test GPUI paste: GPUI can cache its original
pasteboard. The private Cmd+V check remains scoped to the cloud WebView.

## Setup

On 2026-12-02, an authenticated production catalog read selected `clean` for a
temporary managed runtime with 2 vCPU, 4 GiB RAM and 32 GiB disk. Its fresh Ubuntu
24.04 installation already contained `Xtigervnc`, `google-chrome-stable`,
`certutil` and `xauth`; `computer.Start` successfully launched a private browser
as `runta` without running setup. The API does not expose the underlying bundle
digest, so this validates the deployed `clean` selector, not a particular image
digest. A background Desktop attempt through a test-only loopback SSH bridge
did not obtain a rendered login result before the cleanup deadline. Fresh-machine
Desktop login and the ordinary managed connection path remain unverified.
The runtime was created at 20:29:56 and deletion was confirmed by an API 404 at
20:47:59 (UTC+8), within the owner's one-machine, US$1, 30-minute authorization.
No second runtime was created. This is separate from the successful existing-
machine Desktop synthetic login and native focus/scroll regression checks.

For an existing Debian or Ubuntu machine:

```sh
bash deploy/computer/setup.sh
```

The installer is repeatable. Debian installs Chromium; Ubuntu amd64 uses
Google's signed Chrome apt repository, as Runta does, to avoid the Chromium
Snap dependency. Root launches the browser as the dedicated unprivileged
`fennec-browser` account. Chromium's sandbox stays enabled.

On managed machines, each browser launch synchronizes the already system-trusted
Runta egress CA into that user's two NSS databases, following Runta's
`assets/runta-sync-nss-ca`. `libnss3-tools` is installed by setup. The CA must
pass the system trust check before import; TLS verification is never disabled.
This fixes Discord's `NET::ERR_CERT_AUTHORITY_INVALID` under the dedicated
browser account. A socket handshake alone no longer clears the loading state:
the client waits for a rendered framebuffer, as Errand does.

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
node --test internal/computer/web/client.test.cjs
```

The live test launches the real browser, negotiates RFB over its Unix socket,
receives a framebuffer update, types a synthetic login through RFB keyboard
events, and checks the resulting URL. It closes only processes it started.
Desktop acceptance additionally requires a real message, pointer input,
Cmd+V, fullscreen entry/exit, scroll/overlay clipping, and completion in a background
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
`enter`, `paste` (`text`), `escape`, `scroll` (`delta`, positive downward),
`mouseleave`, `expand`, and `collapse`.
The isolated-worker `endpoint` action accepts only a loopback test URL.
These hooks are disabled
outside explicit background screenshot mode. They send native events to the
test window, never global input. Scroll and mouseleave dispatch DOM events
inside the real WebView; they validate noVNC forwarding and release, not a
physical trackpad gesture. Paste uses an isolated process-local named
pasteboard and the native Cmd+V path. It leaves the user's general pasteboard
unchanged. The result records foreground PID and clipboard change count
before/after, responder, window number, and native clipping geometry.

`record-start` and `record-stop` save timestamped own-window PNG frames and
separate WebView snapshots under `<SHOT>.recording` for at most 60 seconds.
Encode using the timestamp sidecars, preserving missing-frame intervals.
On an inactive macOS login session, own-window capture may omit WebKit's
composited surface. Keep the two recordings separate and label this limitation;
never assemble a replacement image and present it as a native screenshot.

1. Verify the preview reports `interactive:false, viewOnly:true`. Typing or
   pasting there must not reach the remote page. Click the preview and verify
   fullscreen entry preserves the native window number.
2. In fullscreen, click **Check click**, type the username, paste the access
   code, and submit. Check all four `/state` flags and `computer status ID`
   reporting `/welcome`. Take evidence after each action.
3. Write `scroll-up:N` to the request file to move the test channel. Check
   partial clipping, fully culled inline content, and the fullscreen view
   remaining usable. Check remote page scrolling separately. Exercise Esc,
   outside-click and close-button exits; confirm the responder returns to
   GPUI and remote input becomes read-only. Repeat in English and Chinese.
4. Call `fen computer done ID`; wait for the actual board update. Verify the
   completed badge and `{"surface":false}` from a fresh native probe.

`computer-shot:ID` writes a real WKWebView PNG to `/tmp/browser.png.web.png`.
The ordinary GPUI PNG captures layout but omits native subviews: retain both
images with geometry metadata rather than interpreting its blank native slot
as an empty browser. The native probe also attempts an own-window capture at
`/tmp/browser.png.native-window.png`; availability depends on the window server.
Never capture another user's display or activate a foreground window to obtain
evidence. Background checks establish interaction and state, not physical input.

Cmd+V is handled by the native WebView and forwarded to the noVNC paste
handler. GPUI calls only the WebView's narrow shortcut handler, never forwards
`performKeyEquivalent:` back into the responder chain. This avoids recursive
key routing. Unsupported shortcuts remain with AppKit.
Active browser surfaces survive inline list culling; only their inline
containers are hidden, so the fullscreen overlay stays connected during scrolling.

Earlier acceptance on 2026-12-02 used the existing Ubuntu cloud computer and a separate
MacBook Desktop window with real board data. Native click, typing and Cmd+V
set all three synthetic-site flags. The expanded window submitted the login;
`computer status` reported `/welcome`. Scrolling moved the inline container
from a 215-point clip to its full 298-point height, then to a zero-height
offscreen clip. The expanded window remained present during that scroll check.
After `computer done`, a real board refresh left only the standard Done badge
and the native probe reported `surface:false`. Every input probe preserved
the foreground PID and system pasteboard change count. Evidence is retained
with the FEN-559 queue report. That independent-window implementation is now
superseded by the read-only preview/fullscreen overlay. Its evidence does not
replace acceptance of the new interaction or a fresh managed runtime test.

The replacement interaction was verified on 2026-12-02 with `ed6de512`;
`4566eb12` adds reproducible background wheel/mouseleave probes. Jarvis used
a real cloud browser with a fixture channel and a loopback-only test tunnel.
MacBook used the real board and production resident transport. Both verified
read-only inline state, same-window fullscreen entry, native click/type/Cmd+V,
successful synthetic login to `/welcome`, and Escape returning focus to GPUI.
Jarvis also verified the close button, outside click, mouseleave release, and
DOM wheel forwarding (the cloud page's scrollY changed from 0 to 120).
On MacBook, completing the live fullscreen session via `computer done` removed
the surface after the real board update and left the existing Done badge.
Each probe preserved its before/after foreground PID and general pasteboard
count. Capture is app-local automation, not a physical-input usability study.

MacBook own-window captures include the real composited browser: rounded
Discord preview, fullscreen synthetic form, and completion. Jarvis's inactive
login session omits WebKit from its own-window capture; its WebView recording
is labeled separately. Evidence and timestamped source frames are retained
in the FEN-559 workspace's `final-modal` directory. An initial recording failed
because Linux OOM killed the disposable Chromium renderer; after reloading,
the complete login passed. Do not present that failed recording as success.
The separate Discord TLS failure was fixed by synchronizing the already
system-trusted Runta egress CA into the browser user's NSS stores. The real
Discord login page now renders; no personal Discord authentication was done.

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
