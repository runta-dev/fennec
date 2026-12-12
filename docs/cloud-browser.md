# Cloud browser messages

The Linux browser uses the TigerVNC server from Runta's cloud-computer
implementation (`assets/runta-vnc-session`). It keeps the same 1280x720,
24-bit RFB display and shared input semantics. Unlike Runta's full XFCE
session, it starts only Openbox and a shared maximized normal Chromium window, with
X authentication and a mode-0600 RFB Unix socket. There is no VNC TCP listener.
The complete framebuffer includes the browser's tab strip and editable address
bar. Chromium does not use kiosk or app mode. noVNC scales the full 1280x720
screen to fit the available area without cropping; pointer coordinates remain
in framebuffer space, including the browser toolbar. Existing open sessions
keep their launch mode until closed; an upgrade must not restart a user's
active login merely to change its window chrome.

The full-browser follow-up was verified on Jarvis in an independent background
Desktop window. Its real noVNC WebView displayed a disposable Linux session,
with an isolated board fixture and a loopback-only encrypted test forward.
Inline canvas 447x251.4375 and expanded canvas 1256x706.5 both preserve the
1280x720 framebuffer ratio. A native click at the scaled address-bar position,
private paste of `https://example.org`, and Enter navigated the remote browser
from example.com to example.org. Each native action retained foreground PID174
and pasteboard count152. Browser geometry was outer1279x719, inner1271x628,
screen1280x720: browser chrome is included, not clipped out of a page stream.
Jarvis's inactive desktop session omits WebKit layers from whole-window capture;
the attached screenshots are labeled actual Desktop WebView captures, not
composited whole-window evidence. The Linux live RFB regression also checks
visible browser chrome, address-bar navigation, two field clicks with toolbar
offsets, and successful synthetic keyboard login.

Production verification on 2026-12-02 at approximately 18:18 UTC (FEN-559):
FEN-647 confirmed that deployed `45f8f65f` includes `444bedbe`; the resident
Chrome uses `--start-maximized` and the fixed persistent profile. No additional
deployment or restart was performed. Channel message 2207, session
`2a17cd4c17a84b1931643986d86fcd6b`, was observed through a read-only Desktop
WebView in an independent Jarvis background window. The channel layout was a
fixture containing the actual message; the VNC pixels came from the user's
live production browser, not the earlier disposable acceptance browser.
The captured inline screen includes the complete tab strip and address bar.
State readback confirms `interactive:false`, `viewOnly:true`, `captured:false`,
and a 447x251.4375 canvas. No remote mouse/keyboard input or tab navigation was
sent. After closing only the observer window and its temporary proxy, the
user's session remained active and both service/browser PIDs were unchanged.
Evidence is retained under the FEN-559 workspace `live-toolbar/`; the PNG is
an actual WebView capture, not a composited full-window screenshot.

## Persistent Profile, Shared CDP Browser, and Keep-Alive (FEN-647)

- **Fixed persistent profile:** `fen computer` stores Chromium's user-data-dir at `<browser-home>/.fennec-computer/profile` (`/var/lib/fennec-browser/.fennec-computer/profile` on machines initialized by `deploy/computer/setup.sh`, or `/home/runta/.fennec-computer/profile` on fresh managed VMs). `FENNEC_COMPUTER_PROFILE` overrides this path for isolated tests. Per-process runtime files (`Xauthority`, `vnc.sock`) live in a separate temporary `runtime-*` directory that is cleaned up on exit without touching the profile.
- **Disk-sweep safety:** `/root/.local/bin/cloud-disk-sweep` only cleans rebuildable Cargo/Go caches, old `fennec-terminal` binaries, stale `/tmp` entries, apt caches, journals, and dangling Docker images; it never touches `/var/lib/fennec-browser/.fennec-computer/profile` or `~/.fen`.
- **No SingletonLock conflicts:** `fennec-terminal computer serve` maintains one shared resident Chromium instance on the fixed profile. Additional `fen computer start` calls open and activate new tabs in that browser via CDP instead of spawning competing Chrome processes. `fen computer done` closes only that session's tab (keeping an `about:blank` tab if it was the last tab) so cookies stay warm and flush cleanly on shutdown (`Browser.close` via CDP before `SIGTERM`). After a crash or reboot, stale `SingletonLock`/`SingletonSocket`/`SingletonCookie`/`DevToolsActivePort` files belonging to dead PIDs are cleaned before launch.
- **CDP endpoint for agents and Monitors:** `fennec-terminal computer cdp` ensures the shared resident browser is running and prints its loopback DevTools endpoint JSON (`profile`, `http_url`, `ws_url`, `port`, `running`).
- **Login keep-alive script:** `scripts/browser-keepalive.mjs` connects to `fennec-terminal computer cdp`, opens a background tab (never stealing focus from an interactive login screen), visits the service's lightweight check URL to refresh sliding cookies, closes the temporary tab, and emits a Monitor `fire` JSON line (deduplicated per service per day) only when the session is logged out. It never exports or logs cookies, tokens, headers, or response bodies.
  - Built-in services: `google` (every `6h`), `stripe` (every `4h`), `metronome` (every `4h`), `discord` (every `12h`; skip if `discord-web-dm` is active), `github` (every `12h`).
  - Add a new service to `~/.fen/computer/keepalive-services.json`:
    `node scripts/browser-keepalive.mjs --add <id> --name "<Name>" --check-url "<URL>" --login-url "<URL>" --logged-out "<pattern>" --every "4h"`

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

### Hover/fullscreen regression follow-up

The thread-summary hover previously participated in `overlay_open`, which
both replaced the browser with a plain rectangle and hid its native container.
It did not disconnect VNC. Summary cards now mask only their actual footprint
out of the live native preview, leaving the rest of the same WebView visible.
Fullscreen elevates its opaque container above the native animation layer
(including running spinners) and restores its inline stacking order on exit.
Its header and close control use the app palette, refreshed without replacing
the button or connection when appearance or language changes.

Discord's QR login is a separate unresolved network dependency: on the existing
cloud computer, Chromium reports HTTP 403 during the WebSocket handshake to
`wss://remote-auth-gateway.discord.gg/?v=2`. An HTTP/1.1 upgrade probe also
returns Cloudflare's block page. FEN-554 previously recorded the same result.
The page and VNC are rendering; no QR code was observed, so QR acceptance must
not be marked passed. Keep the existing email/password/2FA login available;
do not bypass TLS verification or hide the upstream rejection. A successful
QR check requires the site's gateway to accept the cloud connection.

### Latency over a busy cloud egress (FEN-708)

A cloud computer's egress is capped at 4 Mbit/s by one FIFO on the Runta
host, and agents' uploads keep it full. Measured with
`scripts/computer-latency` from the MacBook over the real link, a key took
460 ms at the median but 3.3 s at p95, and a click took 2.3 s to show its
repainted page. Render and encode on the cloud take ~27 ms; the rest was
the screen waiting behind agents' uploads in the host queue (~176 ms per
packet, ~2% loss), the resident stream paced at ~54 KB/s of payload because
the traffic broker's capacity probe ran while the link was full, and
TigerVNC holding each repaint until the previous one drained.

Three changes, each aimed at a measured stage:

- **Screen-first egress.** The computer service watches the viewer's bytes
  for key and pointer events. On input it installs nft table
  `ip fennec_screen`, which lets the resident stream (sshd, TCP source port
  22) through and polices every other sender on the default-route interface
  to 150 KB/s. The table is removed 20 s after the last input, when the
  service stops and when it starts. Read-only previews send no input and
  never trigger it. `FENNEC_COMPUTER_OTHER_EGRESS` (bytes/s, 0 off) overrides
  the rate. It needs root and `nft`; the guest kernel has no queueing
  disciplines, and nft's `ip` family `limit … drop` is what works there.
- **Capacity floor.** Ten seconds of the machine's own egress above the probe
  result now raises the broker's budget (up to the 450 KB/s ceiling). It
  never lowers it.
- **JPEG quality 0.** A repainted page arrives in the fewest bytes;
  Xtigervnc 1.13 re-sends those regions losslessly once the screen is still.

Request/response updates instead of continuous updates were measured and
rejected: clicks were no faster and keys waited an extra round trip.

### Input bandwidth and remote cursors

Commit `8f9ce88b` lowers noVNC JPEG quality from 6 to 2 while keeping
compression at 2. New Linux sessions request a 20 fps TigerVNC ceiling.
The current cloud service must not be restarted merely to apply that ceiling:
its startup recovery ends existing sessions, including users' login screens.
Client quality takes effect through the updated Mac daemon without restarting
the cloud browser. Existing-server measurements below do not test the new
server frame-rate cap. Text and flat rectangles can remain lossless under
RFB's encoding choices; a lower JPEG setting is not proof of lower input latency.

The RFB bridge already reads input independently of its framebuffer writer.
`TestInputFlowsWhileFramebufferConsumerIsBlocked` verifies that input arrives
while a 64 MiB framebuffer write is blocked. This does not bypass the Runta
host's shared egress FIFO; FEN-607 tracks that separate infrastructure fix.

GPUI previously registered its current cursor over the entire native root,
overriding the WKWebView/noVNC remote cursor with a stale text cursor.
It now leaves cursor registration to the interactive WebView while it owns
focus, invalidating cursor rectangles on entry and exit. noVNC's existing
rich-cursor images remain authoritative, including hand and text shapes.

Use `--phase latency --latency-count 12` with the synthetic latency page to
alternate JPEG quality 6 and 2. The boundary is native test-key delivery into
WebView `keydown` through a remote input-handler marker appearing in the local
RFB canvas, measured with `performance.now()`. It excludes physical keyboard
delivery and display scanout; it is not a photometric measurement. Use
`--phase cursor --cursor-text X,Y --cursor-link X,Y` with framebuffer coordinates
to save the two remote cursor images and verify they differ. Native background
captures do not prove the appearance of the global system pointer.

MacBook acceptance on 2026-12-03 00:35–00:37 (UTC+8), raw timestamps
2026-12-02 16:35–16:37Z, used independent background Desktop `dbd35e17`
(contains `8f9ce88b`) and the ordinary resident connection. Four complete
alternating pairs before a concurrent daemon restart gave:

| JPEG quality | Samples | Median | Range |
| --- | ---: | ---: | ---: |
| Previous, 6 | 4 | 471 ms | 335–798 ms |
| Reduced, 2 | 4 | 515 ms | 342–596 ms |

These results **do not establish a latency improvement**. The planned 12-sample
run stopped when another installation restarted the Mac daemon; one unmatched
quality-6 sample (511 ms) is excluded. An earlier attempt stopped when the
general clipboard changed during a read-only inspect action and is not pooled
with this run. The completed prefix preserved foreground PID and clipboard
count on every action. Raw samples and interrupted logs are retained in
`ui-regression/latency-partial.json` and the FEN-559 evidence workspace.

Workload: a synthetic input on the existing cloud computer toggles a remote
marker on every key; no credentials or forms are submitted. Compression remains
2, the existing server frame-rate setting is unchanged, and concurrent agent
traffic is uncontrolled. FEN-607 previously identified this MacBook as Singapore
and this Runta guest as OVH Virginia with a 4 Mbit/s shared host FIFO; the
client's current ISP/location and server zone were not independently rechecked.
This is not a controlled saturated-link benchmark. The host queue and tunnel
TCP_NODELAY changes in Runta PR 2186 remain a separate deployment dependency;
do not claim that lowering JPEG quality fixes their head-of-line delays.

The real GitHub login page in a disposable profile passed the cursor probe:
the email input returned the 13×23 I-beam image and the Sign in button the
22×21 hand image. No sign-in was submitted. Escape restored the GPUI responder;
the test preserved foreground application and general clipboard. Captures
include the actual native window plus the PNG cursor images received from RFB.

The final compositing checks covered English/Chinese and light/dark in the
same independent MacBook window: hover retained the live connection and native
parent, the summary mask was present, fullscreen was unmasked at z=2, and exit
restored readonly state at z=0. Three variants completed in one pass; the
Chinese/light variant was rerun alone after a clipboard-count change stopped
the first attempt. All completed probes preserved foreground and clipboard.
The owned test window was then stopped. Disposable browser
`abbf4ebc2879fdd271c6f8f0718c4961` is done and its project deleted (GET404);
Discord message1950/browser `06bc8806ffa0662cccb8a56de588542a` remains active.

### Fresh Integration machine evidence (FEN-597)

FEN-597's report of 2026-12-02 21:22 (UTC+8) records a fresh managed
machine created through the client's Integration environment (`api.runta.xyz`),
with sandbox billing. `QA-597` was runtime
`01a236ad-68a9-7600-9dac-b2abfdd61ee8`. The reported creation-to-ready time
was 60.9 seconds; the sandbox balance remained $50.00 and spend $0.00.
These are FEN-597's measurements, not a repeated FEN-559 measurement. The
client was Jarvis's isolated `fennecqa` session; client location/network and
the runtime region/zone were not recorded, and the report did not resolve
an immutable deployed image digest.

Without running `setup.sh`, that fresh Ubuntu 24.04 cloud-computer base
contained `Xtigervnc`, `vncserver`, `xauth`, `google-chrome`, `certutil` and
the unprivileged `runta` user. `openbox` and the dedicated `fennec-browser`
user were absent; the existing `runta` fallback worked. The report records
`fennec-terminal computer start starter https://example.com` opening browser
session `5cc7749281e926a858d7de4904b84333` and loading that URL. After
`computer done`, the Desktop message collapsed to the completed state.
FEN-597 switched back to the primary machine, deleted QA-597, and verified
that `cloud.computers.list` contained only the primary `Fennec` machine.

Evidence is retained in project thread `FEN-597.md` and its session directory
`/root/.fen/d44cdbd2c739b1d01e2a23d8d062bae7/shots/` (notably
`12-computers-after-create.png`, `15-desktop-vnc-live.png` and
`19-desktop-message.png`). The screenshot named `15-desktop-vnc-live.png`
actually shows a loading indicator, not a rendered webpage. The report also
identifies the cross-user localhost bridge collision tracked in FEN-610.
Thus this evidence covers provisioning, fresh-image dependencies, browser
launch, completion delivery, sandbox cost and deletion; it does **not** prove
a successful interactive Desktop login on that fresh runtime. Keep that
boundary separate from FEN-559's passing existing-machine Desktop login.

The owner's latest instruction supersedes the earlier paid-machine plan:
any remaining fresh-machine Desktop login check must use this same Integration
sandbox path at $0, then immediately delete and verify the test runtime.
Do not create another production runtime for this acceptance.

### Fresh Desktop login supplement (FEN-559)

On 2026-12-02, the same Integration sandbox provisioning path was exercised
with `runta.Client.CreateIsolated`, the method used by the Computers UI.
The authenticated catalog marked `clean` as its default cloud-computer image;
creation inherited that default, exactly as FEN-597 did. No image digest was
exposed. `QA-559-sandbox` (`01a23733-7ce0-7730-8f8f-0a24bb2bad5c`) was created
at 22:40:53 (UTC+8). The fresh machine already had TigerVNC, Chrome, certutil
and xauth; `setup.sh` was not run.

MacBook's installed development build `0.3.12022217-dev` (`37e83391`) was
copied into an isolated test home and opened as an independent background
Desktop window. Its own daemon selected only this test runtime. Rendering and
input used the normal resident connection and discovered localhost bridge;
SSH was used only to upload the synthetic test site and read its result,
with no VNC port forwarding or replacement WebView endpoint. The test site's
`clicked`, `typed`, `pasted` and `signed_in` flags all became true; browser
status reached `/welcome`. The native driver passed inline read-only checks,
fullscreen click/type/private Cmd+V, mouseleave/reentry/backspace, Escape and
the close button. The channel composer stayed unchanged, the WebView retained
its parent, and every probe preserved foreground PID and general clipboard
change count. A real whole-window screenshot shows the signed-in page inside
the message bubble. This is a synthetic website login, not a Discord account
login. `computer done` returned `state: done`; this supplement did not capture
a reliable post-completion native frame, so the existing-machine and FEN-597
completion evidence remains the source for that UI check.

Cleanup was requested at 22:59:45 (UTC+8); by 23:03:08, authenticated GET
returned HTTP 404 and the runtime list no longer contained the test ID. The
isolated Desktop/daemon were stopped and the temporary local credentials and
SSH private key removed. The temporary registered SSH key was also deleted.
There was no additional production runtime or payment operation. Integration
uses the Metronome sandbox rate card in Runta source `4a38b018`,
`deploy/config/environments/integration/billing.toml`. Its API nevertheless
reported a **sandbox credit** balance change from $55.21 to $55.04. Record
the $0.17 test-credit debit explicitly; do not claim that this run's balance
was unchanged or reuse FEN-597's $0.00-spend readback as its measurement.

Raw receipts, native probe logs and images are in the FEN-559 session's
`sandbox-acceptance/` directory. Login happened around 22:57–22:58 (UTC+8),
using the fixture and driver at `37e83391`; the remote service was the terminal
prepared by that installed build. This is one fresh-runtime trial. Client
location/network and Runta region/zone were not independently verified.
Setup included isolation and transfer delays, so no creation-to-ready speed
claim is made for this supplement. The five-fix recording remains an
18.44-second background capture, not a displayed-frame-rate benchmark.

### Earlier production dependency check

On 2026-12-02, an authenticated production catalog read selected `clean` for a
temporary managed runtime with 2 vCPU, 4 GiB RAM and 32 GiB disk. Its fresh Ubuntu
24.04 installation already contained `Xtigervnc`, `google-chrome-stable`,
`certutil` and `xauth`; `computer.Start` successfully launched a private browser
as `runta` without running setup. The API does not expose the underlying bundle
digest, so this validates the deployed `clean` selector, not a particular image
digest. A background Desktop attempt through a test-only loopback SSH bridge
did not obtain a rendered login result before the cleanup deadline. That
attempt did not verify Desktop login; the later Integration supplement above
closes this gap through the ordinary managed connection path.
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

The seccomp profile is Microsoft Playwright's
`utils/docker/seccomp_profile.json` at commit
`6160f8f2f0c64f7c680f8dc8755ce64b3f0b80e9`, under Apache-2.0. Its license is
included beside the profile. It adds the namespace operations needed by
Chromium to Docker's default profile of 2021. Appended to it are the syscalls
newer than `io_uring_register` that Docker's current default profile
(`moby/profiles`, `seccomp/default.json`, Apache-2.0) allows unconditionally,
and that profile's two `clone3` rules. runc 1.3.3, the version in Ubuntu
24.04's security updates, refuses to start a container without `openat2`
("unsafe procfs detected"), and glibc creates threads with `clone3` and falls
back to `clone` only when it fails with ENOSYS, so both are needed.

`deploy/byoc/Dockerfile` includes the same dependencies for new self-hosted
machines. `deploy/computer/Dockerfile` can extend an existing Fennec image.
Runta-managed image rollout must be verified separately: the production
configuration in Runta commit `006eec600be56dfef6c62c397512a9eb761f48f9`
pins the `clean` image to `base:20260815T201502Z`. This is source configuration,
not a readback of the deployed catalog. Fennec currently omits `image` from
managed creation requests and inherits the server default (`clean` in that
configuration). A newer rootfs
build script containing VNC does not prove that this published bundle includes
it. The fresh-machine checks above establish that the tested deployed bases
already include the required browser/VNC dependencies, without setup. Keep
`setup.sh` for existing machines that lack them; no separate Fennec base is
needed for the tested managed configuration. Runta images can use their existing unprivileged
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

### Autonomous browser and desktop automation (FEN-712)

Agents can drive the same shared persistent browser and Xtigervnc desktop
without stealing the human's active VNC tab or losing logged-in cookies:

```sh
fennec-terminal computer tabs
fennec-terminal computer open [--background|--foreground] [--idle-ms 150] URL
fennec-terminal computer nav [--tab ID] [--idle-ms 150] [--selector SEL] URL
fennec-terminal computer wait [--tab ID] [--selector SEL] [--text STR] [--url SUBSTR]
fennec-terminal computer snapshot [--tab ID]            # compact interactive DOM with @e1 refs
fennec-terminal computer click [--tab ID] SEL_OR_REF    # auto-wait, scroll, background-safe
fennec-terminal computer fill [--tab ID] SEL_OR_REF VAL # React/Vue-compatible value + events
fennec-terminal computer select [--tab ID] SEL_OR_REF VAL
fennec-terminal computer press [--tab ID] KEY
fennec-terminal computer eval [--tab ID] EXPR
fennec-terminal computer screenshot [--tab ID] [--format jpeg|webp|png] [--quality 75] [--out PATH]
fennec-terminal computer upload [--tab ID] SEL_OR_REF FILE...   # auto-stages across user boundary
fennec-terminal computer download [--tab ID] [--out PATH] SEL_OR_REF
fennec-terminal computer close-tab TARGET_ID
fennec-terminal computer desktop screenshot|click|key|type ...  # pure-Go RFB over vnc.sock
```

Key reliability and performance fixes from the FEN-712 cloud-local audit
(measured 2026-12-03 UTC on this Linux cloud computer, isolated temporary
profile, local HTTP test app, no WAN):

- **Background-tab automation without focus stealing:** Chrome is launched with
  `--disable-background-timer-throttling`, `--disable-renderer-backgrounding`,
  and `--disable-backgrounding-occluded-windows`; background clicks use
  DOM-safe dispatch (`visibilityState === 'hidden'`), background screenshots
  avoid the 3 s X11 compositor stall (0/3 timeout -> 5/5 at 50 ms p95), and
  `internal/discord/cdp.go` opens tabs with `background: true`.
- **Cross-user file uploads and managed downloads:** Uploads from `/root/.fen`
  (mode 0700) are automatically staged into `<browser-home>/.fennec-computer/transfers/uploads/`
  owned by the browser account (fixing 0/1 `ERR_ACCESS_DENIED` -> 1/1 in 109 ms).
  Downloads use `Browser.setDownloadBehavior` with `Browser.downloadProgress`
  events and copy completed files to `--out` (671 ms untracked -> 24 ms).
- **Event-driven readiness and resilient actions:** `WaitReady` tracks live
  CDP `Network` in-flight requests plus DOM/selector/text/URL checks instead of
  fixed sleeps (SPA readiness 0/10 -> 10/10 at 263 ms p95 for 250 ms hydration;
  dynamic form fill 0/10 -> 10/10 at 181 ms p95 for 150 ms async button).
- **Compact snapshots and compressed screenshots:** `snapshot` returns `@e1`
  refs in 2 ms p95; default JPEG q75 screenshots cut rich-page payload size
  4.5x (270.5 KB PNG -> 59.7 KB JPEG).
- **Nightly performance guard:** `scripts/perf-guard/computer_use_linux.go`
  guards 8 `computer_use.*` p95 budgets in `scripts/perf-guard/nightly.sh` on
  an isolated profile without touching the user's production browser.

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
with the FEN-559 thread report. That independent-window implementation is now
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

Use the FEN-597 Integration sandbox path (`api.runta.xyz`, $0), never another
paid production runtime. Preserve other agents' test users and acquire an
isolated test slot before using a shared Mac QA account. Read the authenticated
`/v2/images` catalog, select and record the cloud-computer base ID and resolved bundle
(or explicitly record that the API does not expose it),
then create a uniquely named test runtime with that explicit image. Verify
dependencies without running the existing-machine setup script. If the base
lacks dependencies, publish a derived base before changing Fennec's default.
Open the browser through Desktop, complete the synthetic login, delete the
test runtime, and confirm its deletion. Never use the existing runtime's
installed packages as evidence for the fresh image.

## Screen lifetime (FEN-719)

Submitting or retiring a screen's form/decision also completes its computer
message. The service watches that project's `computers.json` using kernel file
notifications, with a one-second stat fallback. Completion closes both ends of
every viewer bridge for that screen, even while a framebuffer write is blocked.
New connections to completed screens return HTTP 410, including explicit resume
attempts. Other screen IDs and the shared Chromium session remain alive.

A screen pauses after five minutes without keyboard or pointer input. RFB
handshakes, framebuffer requests and reconnects do not renew this deadline.
The viewer keeps its last canvas, stops retrying, and resumes only when opened
again (or clicked while already expanded). `/view-status` exposes only the
screen state through the same local capability as `/vnc`; completed viewers
stop polling as well. Desktop disposes the WebView by stopping its viewer and
navigating to a blank page. iOS currently has no computer-message/VNC renderer
or transport, so it does not open these streams.

Regression coverage includes real WebSocket and Unix socket closure, form
completion, worker completion, replacement, idle expiry, explicit resume, and
an unaffected concurrent screen. `TestLivePrivateScreen` uses an isolated
Chromium profile and a local login fixture, then completes its attached form
and verifies that the live viewer disconnects while Chromium stays running.

## Repaint latency (FEN-1295)

The viewer uses Tight JPEG quality 0 and compression 1. Negotiated computer
sockets allow a larger bounded in-flight window; the traffic broker can raise
its ceiling only after sustained egress evidence. In isolated Mac-to-cloud
measurements, idle repaint p50/p95 improved from 737/892 to 466/581 ms and
three-upload saturation from 913/1198 to 774/852 ms, 50 samples each. The
compression change increases idle refresh traffic; it is not a total-bandwidth
saving. See [methods, input checks and rollout limits](benchmarks/2026-12-10-cloud-repaint.md).

## Rebuilding the browser client

Install `@novnc/novnc@1.5.0` and `esbuild@0.25.12` in a temporary directory.
Set `NODE_PATH` to its `node_modules`, then run its esbuild executable:

```sh
esbuild internal/computer/web/client.js --bundle --minify \
  --outfile=internal/computer/web/bundle.js
```

noVNC's MPL-2.0 license is included as `NOVNC-LICENSE.txt`. Its unmodified
source is available in the npm package `@novnc/novnc@1.5.0`.
