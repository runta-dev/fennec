# Keyboard navigation completion (FEN-758)

[Before/after screenshots](comparison.html) compare the baseline with implementation `f55eb068`, development build `0.3.12031914-dev`. Desktop captures use isolated background preview windows; menu captures use disposable Jarvis vm1. All screenshots contain fixture data. Validation passed 584 Desktop tests (5 existing ignored), including all 10 keyboard tests, and the native WebKit key-dispatch checks below.

Desktop Tab traversal records each focus stop's painted bounds and its enclosing tracked scroll regions. Only ancestors that clip the newly focused stop move. The reveal uses the existing `motion::FOLLOW` duration and `motion::DRAWER` curve. Reduce motion applies the offset immediately. A new focus target or manual scroll cancels an unfinished reveal. Cached paint replay retains focus geometry and scroll ancestry.

The menu panel explicitly enables WebKit's button/link Tab traversal. Keyboard focus uses a one-pixel neutral outline at 55% text opacity, with the control's existing corners and no shadow. Pointer input clears the keyboard modality. Escape closes a nested menu or dialog first; otherwise the native bridge dismisses the panel.

## Regression checks

- Desktop: `cargo test -p fennec-desktop --bin fennec-desktop keyboard_tests` in `desktop/`. Events use the shipped keymap, including key release for activation; animation tests deliver real GPUI frame callbacks. Long channel and Sessions fixtures cover both directions and independent scroll regions.
- Panel: build `cmd/ui-preview` and `scripts/tests/panel-keyboard.swift` with Go and `swiftc`. Start the preview with `-ui native/macos/UI -listen 127.0.0.1:17581`, then run `FENNEC_TEST_MODE=1 panel-keyboard 'http://127.0.0.1:17581/?theme=dark&lang=zh-CN' output --active` **inside an isolated macOS test VM only**. This sends `NSEvent` down/up pairs through an actual `NSWindow`/`WKWebView`, checks navigation, activation, nested Escape, native dismissal messages and pointer/keyboard focus styles, and writes snapshots. It uses a nonpersistent WebKit store and preview fixtures, without a daemon, credentials or account changes.
- Use `--before` against the baseline UI to capture comparison snapshots without requiring the corrected focus style or dismissal bridge.

The VM runner pumps AppKit events as well as the run loop. Without AppKit event delivery, WebKit can move `activeElement` while `document.hasFocus()` remains false, hiding the real focus outline and invalidating a visual check.
