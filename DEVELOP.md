# Developing Fennec

Build, architecture, signing, and verification notes for contributors.
For product usage and terminal commands, see [README.md](README.md).
For current references versus historical acceptance, see [docs/README.md](docs/README.md).

## Development

Requires Go 1.24 or newer (the `cua/` module that `build-macos.sh` bundles needs
Go 1.26), Node.js for UI checks, and Xcode Command Line Tools for the macOS
client. The macOS app is built on and for Apple silicon (arm64) only.

```sh
make build
make check
make check-ui
make test
./scripts/create-development-identity.sh
FENNEC_DAEMON_BINARY="$PWD/bin/fennec" ./scripts/build-macos.sh
open build/Fennec.app
```

The Fennec Terminal window (`desktop/`, Rust with GPUI) is built only with
`FENNEC_BUILD_DESKTOP=1`, which needs Rust, Zig 0.16 and the `desktop/vendor`
submodules (see `desktop/README.md`). Without it the bundle has no
`fennec-desktop`, `hc` or `fennec-hc*`, and Fennec stays menu-bar only. With
it, Settings shows a **Fennec Desktop** switch (`fennec_desktop`, also
`fen settings fennec-desktop on|off`), off by default (FEN-320). On, the window
opens at launch, on reopening Fennec and from the menu bar's right-click menu
("Open Fennec window"); off, nothing starts it, that menu item and the Agents
tab's "Add my own agent" row are hidden, and turning it off closes a running
window. Release builds always include it (see "Signed macOS releases"), so every
user has the switch.

Local builds are versioned `0.3.<MMDDHHMM>-dev` (Singapore time), shown in the menu
and Settings, and never install a release over themselves. Release packaging sets
`FENNEC_RELEASE=1` and drops the suffix.

`make dev` serves the separate read-only development preview on
http://127.0.0.1:7420. It is not the desktop control client. Ctrl+C stops that
preview server, not remote agent sessions.

### Test environment isolation

Real-machine tests and UX inspections must use an independent test machine and
an independent cloud computer (a dedicated test account or an isolated
Integration runtime), never the user's production account and shared cloud
computer. Set `FENNEC_TEST_MODE=1` or create `~/.config/fennec/test-mode` in QA
environments so the daemon cannot publish `board/routing.json` or claim primary
execution; `scripts/qa/test-slot.sh` enforces this automatically for Jarvis VMs.
See [scripts/qa/README.md](scripts/qa/README.md).


## Architecture

```text
macOS menu-bar UI ─┐
                  ├── local IPC ── resident Go daemon ── shared SSH ── cloud sessions
fen CLI ──────────┘                         │
                                     local connector
                                     approved access
```

The Go daemon owns authentication, cached state, runtime preparation, SSH
connections, and session operations. The Swift/AppKit shell presents a bundled
WKWebView and sends typed requests through `ControlClient`. UI restarts do not
own the daemon's lifetime. The Go terminal service carries PTY data and heartbeats;
Herdr owns the remote agent processes independently of terminal attachments.

`internal/controlplane` defines operations and account boundaries;
`internal/account` manages account state and credentials; `internal/runta`
implements the runtime API; `internal/terminalstream` handles multiplexed terminal
frames. `internal/setup` reconciles cloud binaries, credentials, plugins, and model
routes. See [DESIGN.md](DESIGN.md) for the detailed contracts and remaining roadmap.

## Layout

```text
main.go                         CLI entry
internal/cli/                   Commands and lifecycle
internal/controlplane/          Resident daemon operations
internal/account/               Account state and credential access
internal/terminalstream/        Terminal transport and heartbeats
native/macos/                   Swift shell and bundled UI
internal/agent/                 Local harness discovery
internal/daemon/                Read-only development HTTP preview
internal/gui/assets/            Embedded HTML, CSS, JavaScript
internal/connector/             Local execution contracts
internal/runtime/               Cloud session lifecycle and PTY attachment
internal/handoff/               Readiness policy
skills/cloud-handoff/SKILL.md    Agent-guided preparation workflow
docs/                           Design references
.github/workflows/              CI checks
```


## Design references

[DESIGN.md](DESIGN.md) describes the architecture, trust boundaries, and remaining offline-task requirements. [docs/references.md](docs/references.md) records the Magpie layout reference and the Runta brand source. [docs/codex-desktop-cloud.md](docs/codex-desktop-cloud.md) records the Codex Desktop app-server research and the separate native-client acceptance boundary; it is not a claim that Desktop support has shipped.

Fennec is an independent application. Selected Agent SVGs and compact layout metrics are reused under MIT; see THIRD_PARTY_NOTICES.md. Magpie's Go entry point, `internal/` packages, embedded web surface, and familiar-agent-first experience inform the layout.


## Local SSH connector (development)

`fennec connector` starts a loopback-only, public-key-authenticated SSH exec server.
The resident Go daemon owns its stdin/stdout approval channel; the UI presents approval requests through local IPC. The daemon pairs a runtime-generated key after validating ownership and maintains
a reconnecting reverse transport with device-specific SSH aliases.
Each exec requests one-shot approval with the exact command and peer fingerprint.
Approval grants execution as the current OS user, not a filesystem sandbox.
SFTP and direct TCP forwarding have their own approval requests. Interactive
local shell/PTY and administrator elevation are not provided.
The parent closes stdin to stop the service. Do not claim general SSH compatibility.

The bundle contains the Go executable `fen` in `Contents/MacOS`, with `fennec-daemon` as a compatibility symlink.
Fennec CUA and the Chromium it drives are not bundled: they ship as their own
`fennec-cua-v*` releases, because Chromium was about 170 MB of a 215 MB bundle.
Notices, including `THIRD_PARTY_NOTICES.md`, go to `Contents/Resources/licenses` and are
listed under Settings, Licenses. `scripts/verify-macos-package.sh` checks that the bundle
carries neither `fennec-cua` nor `Contents/Helpers`.
Cross-build that binary for the Mac architecture on the remote dev machine, then
set `FENNEC_DAEMON_BINARY` to its local path when running `make macos`.
`python3 scripts/tests/local-ssh.py` tests deny/allow, stdout, exit status and
parent shutdown using temporary keys and an isolated state directory.

### Signing and credential prompts

Development builds use `Fennec Local Development`; create it once with
`./scripts/create-development-identity.sh`. A fixed self-signed certificate alone
does not prevent Keychain prompts: existing items can also restrict access by
binary cdhash. Credential operations therefore use `fennec-credentials`, a
separately signed helper reused byte-for-byte from `build/credential-helper-cache`
when its source, certificate and architecture are unchanged. It accepts only a
Fennec parent signed by the same certificate, and returns credentials over its
inherited pipe. Credentials never enter logs or WebView state.
The helper's first access to an existing item can require user authorization.
Do not clear the helper cache or re-sign it on ordinary app builds. Changes to
the helper itself may require renewed authorization. Verify credential recovery
after rebuilding the main app; successful signing alone is not acceptance.
Ad-hoc signing remains available with `FENNEC_SIGN_IDENTITY=-`, but can cause
macOS to request Keychain access again after rebuilding. For distribution, set
`FENNEC_RELEASE=1` and `FENNEC_SIGN_IDENTITY` to the same Developer ID Application
identity for every release; release mode refuses an ad-hoc signature. Signing is
not notarization: notarization and installed-update acceptance remain separate.
Set `FENNEC_BUILD_DIR` to validate a build without modifying the running bundle.
Automatic credential restoration runs at most once per process; refreshing the
UI does not retry denied/locked Keychain access. Tokens remain in memory after a
successful read and are cleared on sign-out. System authorization is never bypassed.

Complete macOS packaging requires a freshly built Go executable:

```sh
FENNEC_DAEMON_BINARY=/absolute/path/fennec-daemon-darwin-arm64 \
  FENNEC_BUILD_DIR=/tmp/fennec-validation ./scripts/build-macos.sh
```

The packager refuses to silently reuse a daemon left in an earlier app bundle.
Build the Go artifact from the same checkout, locally on the Mac or by cross-compiling with `GOOS=darwin GOARCH=arm64 go build`. Compile the AppKit shell on the Mac.

## Signed macOS releases

Fennec's release packaging is implemented in `scripts/package-release-macos.sh`.
The **Build Fennec macOS Release** workflow in `runta-dev/errand` runs it using
Errand's existing `apple-release` environment. Apple secrets stay in that
repository; no private key or certificate password is copied into Fennec.

The workflow checks out an exact Fennec commit and verifies that it belongs to
`main` before exposing signing credentials to the packaging step. It produces:

- A Developer ID signed, notarized, and stapled `Fennec.app` inside ZIP and DMG.
  It always contains Fennec Terminal (`FENNEC_BUILD_DESKTOP=1`): the workflow
  installs Rust and Zig 0.16, and packaging fails if `fennec-desktop` is missing.
- `SHA256SUMS`, notarization results, and `provenance.json` recording the Fennec
  source commit and the Errand Actions run.

Both the original app and the app extracted from the final ZIP pass signature
verification, staple validation, and Gatekeeper assessment. CI also builds an
ad-hoc signed arm64 package in Fennec's regular checks; that package is validation
only and must not be distributed as a release.

To build a signed artifact, dispatch `.github/workflows/fennec-release.yml` in
`runta-dev/errand` with `source_sha` set to the full Fennec main commit. `version`
is optional; by default it uses `0.3.MMDDHHmm` in Asia/Singapore. `CFBundleVersion`
uses the CI run number separately. Download the verified artifact from that run.
This workflow does not publish a GitHub Release automatically.

Required values in Errand's `apple-release` environment:

| Type | Name |
| --- | --- |
| Secret | `APPLE_CERTIFICATE_BASE64` |
| Secret | `APPLE_CERTIFICATE_PASSWORD` |
| Secret | `APPLE_NOTARY_KEY_BASE64` |
| Secret | `FENNEC_SOURCE_DEPLOY_KEY` (read-only deploy key for the private Fennec repository) |
| Variable or secret | `APPLE_NOTARY_KEY_ID` |
| Variable or secret | `APPLE_NOTARY_ISSUER_ID` |

Signing uses an ephemeral CI keychain, which is deleted along with temporary
private-key files on completion or failure. The local development helper cache
and login keychain are not modified by this workflow.

The source deploy key cannot push code. The workflow validates that the checked
out SHA is on Fennec main before the Apple signing step runs. The default Errand
`GITHUB_TOKEN` is not used to access the private Fennec repository.

## Install-location and distribution checks

`fen install --check` inspects the running bundle without starting a daemon.
`fen install [--replace] [--destination /absolute/path/Fennec.app]` copies a
verified bundle and retains the previous bundle for still-running clients.
The native first-launch UI uses the same Go installer. Runtime installation uses
stock macOS tools; it does not invoke the developer Go or Swift toolchain.

Run `make test-e2e-installation FENNEC_ACCEPTANCE_APP=/path/Fennec.app` on macOS
for a disposable read-only image, signature/copy/upgrade/permissions probe with
only system directories in child PATH. This does not replace Safari/quarantine,
fresh-user login, Keychain, reboot, or real cloud-session acceptance.

`check-bundle-permissions` gates public application/volume permissions in the
release pipeline. Signing key material remains private outside the app bundle.

## Image paste acceptance

In a Mac terminal, Ctrl-V reads a clipboard image through the bundled
`fennec-clipboard` AppKit helper. The embedded terminal also accepts Command-V;
the browser terminal accepts a PNG paste event. PNG and native TIFF clipboard
representations become a PNG upload, limited to 20 MB and 32 megapixels. Plain
text paste and control bytes inside bracketed text remain unchanged.

The terminal protocol carries images in the existing credited input queue and
delivers a complete private cloud file to Codex as a bracketed path paste.
Partial/invalid uploads never reach the composer. Completed files remain in the
cloud temporary directory after detach, allowing pending drafts and reattached
sessions to use them. No clipboard polling or X11 server is needed. Reattach
existing Codex terminals with the updated client after installing the complete bundle.

Kimi uses a private clipboard adapter scoped to its session. Its `wl-paste` and
`xclip` readers consume the uploaded PNG after a native Ctrl-V, creating Kimi's
`[image #1 (width×height)]` attachment. Delivery is serialized per session and
unconsumed images are removed on cancellation or timeout. Existing Kimi processes
need a new session to acquire the adapter environment; reattaching alone cannot
add it. Old processes receive an actionable paste notice instead of a plain path.

Run the focused Go tests and `make check-ui`:

```sh
go test -race ./internal/clipboardbridge ./internal/runtime ./internal/terminalinput ./internal/terminalstream ./internal/launcher ./internal/browserterminal
```

On a logged-in Mac, run
`swift scripts/tests/clipboard-helper.swift /path/to/Fennec.app/Contents/MacOS/fennec-clipboard`
to verify PNG/TIFF/text behavior while preserving the clipboard. With a configured
Codex executable on the cloud, the following checks the real composer's
attachment marker without submitting a prompt. This last check does not replace
acceptance through the installed Mac client and shared resident connection.

```sh
FENNEC_LIVE_IMAGE_PASTE=1 go test -run TestLiveCodexImagePaste -v ./internal/terminalstream
go build -o /tmp/fennec-image-adapter ./cmd/fennec-terminal
FENNEC_LIVE_IMAGE_PASTE=1 FENNEC_LIVE_CLIPBOARD_ADAPTER=/tmp/fennec-image-adapter go test -run TestLiveKimiImagePaste -v ./internal/terminalstream
```

For installed Mac acceptance, set `FENNEC_LIVE_IMAGE_CLIENT_BINARY` to the installed
`fen` when running the Swift clipboard test above. It checks three attachments
through the resident channel. Repeat with `FENNEC_LIVE_IMAGE_AGENT=kimi` to verify
Kimi, without submitting a message or disturbing existing user sessions.

## Source language and UI messages

Implementation, comments, developer documentation, and project skills are written in
English. Translated UI copy lives in `native/macos/UI/translations.json` under stable
English IDs. Keep IDs unchanged when editing copy; do not derive keys from translated
sentences.

- Use `[[i18n:ui.retry]]`-style tokens for dynamic WebView copy. The localization observer
  resolves them before paint and retains their identities across language changes.
- Static HTML supplies English fallback text and `data-i18n`; accessible attributes use
  `data-i18n-aria-label`, `data-i18n-placeholder`, or `data-i18n-title`.
- Native AppKit copy uses `L10n.text` with the same catalog. Packaging generates
  `locale-data.js` for the WebView and `FennecEnglish.swift` for a compiled native English
  fallback. Generated artifacts belong in the build directory, not source control.
- User identities, session titles, typed input, terminal output, and provider data are
  not translation keys. Explicitly mark app-generated fallback titles instead of
  matching user text against UI copy.
- Preserve meaningful Unicode fixtures. `cmd/check-english` lists narrow, documented
  fixture exceptions; their surrounding code and comments remain English.

`make check` enforces source language, catalog shape, English fallbacks, and static
message references. `make check-ui` runs the existing UI regressions. Go tests cover
locale switching, cloned controls, unchanged user data, and native Foundation bundle
loading/fallback; native bundle tests run on macOS. A bare source HTML file does not
include generated locale data or the native message bridge: preview the built UI with
an isolated bridge fixture, and distinguish that rendering check from live app/service
acceptance.
