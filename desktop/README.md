# Fennec desktop window (native)

The desktop window described in [docs/desktop-app.md](../docs/desktop-app.md),
native on GPUI. with a session list and usage status bar. Terminals are
[herdr-app](https://github.com/herdrdev/herdr-app)'s, kept unchanged (see
[UPSTREAM.md](UPSTREAM.md), Apache-2.0).

## Build

Needs Rust (stable, edition 2024), Zig 0.16 (builds libghostty-vt) and the
Ghostty submodule:

```sh
git submodule update --init --depth 1 desktop/vendor/ghostty
cd desktop && cargo build --release
```

Run the desktop suite with `cargo test --locked`. GPUI's test support is a
development-only dependency. The unchanged upstream terminal tests use Fennec's
default key bindings without personal overrides and a test-only extract of
Herdr's Edit-menu adapter; those menu tests do not validate the native shell's
production menus.

Linux also needs `pkg-config clang libclang-dev libxcb1-dev libxkbcommon-dev
libxkbcommon-x11-dev libwayland-dev libvulkan-dev mesa-vulkan-drivers
libfontconfig-dev libfreetype-dev` (herdr-app's CI list).

## Where it connects

- **Terminals:** herdr-core through `hc connect`. On a Mac, Fennec sets
  `FENNEC_HC` to a program that runs `fen hc connect`, which runs `hc connect`
  on the cloud computer over the daemon's resident connection (control method
  `hc.open`). On the cloud computer itself, the local `hc`.
- **Subscriptions** use the daemon’s `usage.get` and `usage.reset` methods.

Sessions are the core's terminals labeled `fennec.session`. Local shell tabs
run on this Mac's herdr-core (`FENNEC_LOCAL_HC`; Fennec.app bundles herdr-core,
`vendor/herdr-core` at v0.1.21, as `Contents/MacOS/hc` with `HC_SESSION=fennec`),
labeled `fennec.shell-of=<session>`.

## Keyboard preferences

`~/.config/fennec/desktop-keys.json` accepts Herdr's `global` and `terminal`
key-to-action maps. The map is read when the native window starts; it does not
change Herdr's configuration. Supported actions include new/close/previous/next
and numbered tabs, previous/next and numbered session groups (`space.*`),
clipboard, terminal search, New session (Command-N) and session search
(Command-K). Command-comma opens Settings. Terminal font size, padding and
window layout remain in `desktop-settings.json`.
