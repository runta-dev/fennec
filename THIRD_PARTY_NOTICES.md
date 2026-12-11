# Third-party notices

Fennec.app carries this file and the licence texts below in `Contents/Resources/licenses/`; Settings, Licenses opens them.

## Magpie

Source: https://github.com/yetone/magpie
Revision: 1615e5a149acbaed6e9395ddb9775f96d95e4728
License: MIT, reproduced in `docs/licenses/magpie-MIT.txt` and the app bundle.

The cloud gateway runtime uses Runta's private downstream at
`https://github.com/runta-dev/magpie`, based on upstream through
`003ea565e1e3097cc60c3c581a3c295c1b640778` (immediately after `v0.1.5916`). Runtime release
`0.1.5916-runta.9` preserves Codex WebSocket incremental-history fixes and is
updated by Fennec instead of Magpie's upstream self-updater. Its binaries,
upstream MIT license, third-party notices and build provenance are distributed
in Fennec's `magpie-v0.1.5916-runta.9` dependency release. The installer pins
each architecture's SHA-256 in `internal/setup/toolchain.go`.

Copied unchanged from `internal/gui/assets/icons/`:
- `claudecode-color.svg`
- `codex-color.svg`

Compact panel colors and layout metrics are adapted from `internal/gui/assets/app.css`: 46px toolbar, 40px agent rows, 18px agent icons, 12.5px navigation and restrained separators. Fennec retains Runta orange and its own product behavior. Agent brand marks identify the corresponding products; no affiliation is implied.

Additional Agent SVGs copied from Magpie at revision
`218b38c5962137e8384d078b7e5457fdfc33dc2c`:
`pi.svg`, `kimi-color.svg`, `kimi-color-dark.svg`, `claude-color.svg`, `opencode.svg`, `devin.svg`,
`xai.svg`, `geminicli-color.svg`, `cursor.svg`, `copilot-color.svg`, `antigravity-color.svg`.
`zai.svg` (Z.ai's mark) is copied unchanged from Magpie's `internal/gui/assets/icons/`; the desktop's Usages tab uses the same file as `desktop/assets/agents/zai.svg`, and `devin.svg` (above) as `desktop/assets/agents/devin.svg`.
Detection behavior references `internal/agent/agent.go` (Detected/binAt),
`kimi.go`, `devin.go` and `grok.go`; Fennec uses its own metadata-only detector.
Auto-updater background staging, non-`.app` payload staging, and quiet header pill interaction in `internal/updater/` and `native/macos/UI/updater.js` are adapted from Magpie's updater design under the MIT license.

## herdr-app (native desktop window)

Source: https://github.com/herdrdev/herdr-app
Revision: 317e673 (v0.1.16)
License: Apache-2.0, in `desktop/LICENSE`, with herdr-app's own notices in
`desktop/THIRD-PARTY-NOTICES` and `desktop/licenses/`.

`desktop/` is Fennec's native desktop window. herdr-app's terminal core
(libghostty-vt bindings, GPUI terminal view, herdr-core client), its vendored
GPUI with Herdr's patches, and its bundled fonts are kept unchanged;
`desktop/UPSTREAM.md` lists them. `desktop/src/settings.rs` contains
herdr-app code modified for Fennec. Ghostty is pinned as the submodule
`desktop/vendor/ghostty` (MIT).

herdr-core (https://github.com/herdrdev/herdr-core, v0.1.21, Apache-2.0) is
built unchanged from the submodule `desktop/vendor/herdr-core` and bundled as
`Contents/MacOS/hc` for the desktop window's local shells; its license ships
as `herdr-core-Apache-2.0.txt`.

## xterm.js terminal renderer

- `@xterm/xterm` 5.5.0, MIT; license: `native/macos/UI/vendor/xterm-LICENSE`.
- `@xterm/addon-fit` 0.10.0, MIT; license: `native/macos/UI/vendor/addon-fit-LICENSE`.
- Distributed locally in the app; no CDN scripts are loaded.

## OpenAI Codex

Source: https://github.com/openai/codex
Revision: c0cc9fc
License: Apache License 2.0, reproduced in `docs/licenses/codex-Apache-2.0.txt`.
Copyright 2025 OpenAI.

Copied unchanged into `internal/guardian/prompts/`:
- `policy_template.md` and `policy.md` from `codex-rs/prompts/templates/guardian/`

The auto-review output contract, review request layout, rejection, timeout and
failure messages in `internal/guardian` reproduce text from
`codex-rs/ext/guardian-reviewer`, `codex-rs/guardian-context` and
`codex-rs/prompts/src/model_messages/guardian.rs`. Permission-mode semantics,
protected metadata names, the dangerous-command rule and the sandbox-denial
heuristic in `internal/sandbox` are reimplemented in Go from `codex-rs`.
The Responses API request shape, guardian headers and ChatGPT token refresh in
`internal/guardian/responses.go` follow `codex-rs/core/src/client.rs`,
`codex-rs/codex-api` and `codex-rs/login`.

## klauspost/compress

- `github.com/klauspost/compress` v1.18.2 (zstd), BSD 3-Clause; license:
  `docs/licenses/klauspost-compress-LICENSE.txt`.
- Compiled into the Go daemon and cloud terminal service to compress
  ChatGPT app-server traffic on the resident channel.
## Chromium (fennec-cua's agent browser)

- Source: open-source Chromium snapshot builds from the public `chromium-browser-snapshots` bucket, pinned in `cua/internal/chromium/pin.go` (macOS arm64 r1743750, commit `2c8bee4ceb39a8f0ebf674b3327138b5e0ebea57`, 160.0.8159.0; Fennec ships for Apple silicon only), verified by SHA-256 before use. Shipped with Fennec CUA (`fennec-cua-v*` releases); not bundled in Fennec.app. Not Google Chrome and not Chrome for Testing.
- License: BSD-3-Clause (Copyright The Chromium Authors), plus the licences of the third-party components Chromium includes. Snapshot builds ship only a sample `chrome://credits`. `cua/internal/credits` therefore generates the notices an official macOS build carries, from the pinned commit and the dependencies its `DEPS` pins, applying the rules of Chromium's `tools/licenses/licenses.py` in Go. The result has 473 components, with SHA-256 `085e2ec9c87be3a957497969189e3c8e44534ba622bf833b31617aec32e7d711` (pinned in `pin.go`). `cua/cmd/cua-package` stages Chromium's `LICENSE` and the notices as `licenses/Chromium-LICENSE.txt`, `licenses/Chromium-credits.html` and `licenses/Chromium-credits.txt`, and copies them into `Chromium.app/Contents/Resources`. It also puts the page in place of the sample `chrome://credits` resource.
- Modified only by `cua-package`: the `chrome://credits` resource in `resources.pak` is replaced with the generated notices; the cookie key's Keychain item name in the framework changes from "Chromium Safe Storage" to "Fennec Safe Storage"; and the app is re-signed with Fennec's signing identity. A staging made with `-allow-missing-credits` (development only) carries no notices and must not be distributed.
- The DevTools protocol client in `cua/internal/cdp` is Fennec's own code; no chromedp or cdproto code is included.

## Operating system icons

- Linux (Worker computers list, `native/macos/UI/tailnet.js`): Simple Icons
  `linux` SVG path, CC0-1.0, simple-icons 16.38.1, retrieved from
  https://cdn.jsdelivr.net/npm/simple-icons@16.38.1/icons/linux.svg.

The penguin is Tux, originally drawn by Larry Ewing with The GIMP, who grants
permission to use and modify it with this acknowledgement. Linux is a
registered trademark of Linus Torvalds. The icon identifies the
operating system; no affiliation or endorsement is implied.

## Website terminal playback

The homepage links to terminal tools using their identifying artwork:

- tmux: Simple Icons tmux SVG, CC0-1.0, retrieved from
  https://raw.githubusercontent.com/simple-icons/simple-icons/develop/icons/tmux.svg.
- cmux: the published product icon from https://cmux.com/logo.png.
- Herdr: the published product icon from https://herdr.dev/live/icons/herdr.png.

Product names and marks belong to their respective owners. Icons identify the
linked tools; no affiliation or endorsement is implied.

- `@xterm/addon-canvas` 0.7.0, MIT; license:
  `website/public/licenses/xterm-addon-canvas-MIT.txt`.
- Used with the existing xterm.js 5.5.0 build to draw block and box glyphs on a
  Canvas 2D character grid. Distributed with the website; no CDN runtime scripts.

## WebP image encoding

Pasted images use `github.com/gen2brain/webp` v0.6.4 (MIT), based on
Google's libwebp (BSD), with optional shared-library loading through
`github.com/ebitengine/purego` v0.10.1 (Apache-2.0).
License texts: `docs/licenses/webp-MIT.txt`, `docs/licenses/libwebp-BSD.txt`,
and `docs/licenses/purego-Apache-2.0.txt`.

On macOS the daemon encodes with `github.com/chai2010/webp` v1.4.0
(BSD-3-Clause), which compiles libwebp 1.4.0 (BSD) into the binary.
License texts: `docs/licenses/chai2010-webp-BSD.txt` and
`docs/licenses/libwebp-BSD.txt`.

## SVG project icons

`fen` and `fennec-terminal` render the SVG icon an agent draws for a project
(`queue icon`, FEN-267) with `github.com/srwiley/oksvg`
v0.0.0-20221011165216-be6e8873101c (BSD-3-Clause; Fennec keeps a patched copy
in `third_party/github.com/srwiley/oksvg`, see its `FENNEC.md`),
`github.com/srwiley/rasterx` v0.0.0-20220730225603-2ab79fcdd4ef
(BSD-3-Clause) and `golang.org/x/image` v0.47.0 (BSD-3-Clause).
License texts: `docs/licenses/oksvg-BSD.txt`, `docs/licenses/rasterx-BSD.txt`
and `docs/licenses/golang-x-image-BSD.txt`.

## Code syntax highlighting

Desktop Markdown code blocks use syntect 5.3.0
(https://github.com/trishume/syntect), MIT. The license is reproduced in
`docs/licenses/syntect-MIT.txt` and included in the app bundle.

## Mermaid diagrams

Fennec draws ```mermaid fences in Markdown as diagrams (FEN-264).

- Fennec Terminal (desktop window): mermaid-rs-renderer 0.3.1
  (https://github.com/1jehuang/mermaid-rs-renderer), MIT, a Rust crate built
  into `fennec-desktop` (`desktop/Cargo.toml`).
- Fennec for iPhone: mermaid 12.4.0 (https://github.com/mermaid-js/mermaid),
  MIT, `dist/mermaid.min.js` copied unchanged into `ios/Vendor/mermaid/` with
  its license in `ios/Vendor/mermaid/LICENSE`.

## Your Year with Agents brand assets

`internal/wrapped/render/assets/` bundles official vendor marks for nominative
product identification in `fen year` (no affiliation or endorsement is
implied; marks remain property of their respective owners):

- Pi (`pi.svg`): Primary logo SVG from Pi's official press kit
  (https://pi.dev/press-kit, https://pi.dev/logo.svg; repository
  https://github.com/earendil-works/pi, MIT License, Copyright 2026 Earendil Inc.),
  with outer `viewBox` padding trimmed from `0 0 800 800` to `120 120 560 560`
  (original paths and colors unchanged).
- Kimi Code (`kimi.png`): Official 128x128 brand icon from Moonshot's Kimi Code
  repository
  (https://raw.githubusercontent.com/MoonshotAI/kimi-code/main/apps/vscode/webview-ui/public/kimi-logo.png,
  MIT License, Copyright 2026 Moonshot).
- Antigravity (`antigravity.svg`): Official full-color icon SVG from Google
  Antigravity Press Assets
  (https://antigravity.google/press/,
  https://antigravity.google/assets/image/brand/antigravity-icon__full-color.svg).
