# FEN-684: eject the installer disk image after installation

The Install and Open handoff now starts cleanup from the installed application.
The helper waits for the original installer process to exit, then detaches only
the disk image containing that installer. Finder closes that volume's windows
when it is detached. An occupied image is left mounted without an error dialog;
cleanup never forces an unmount. Ordinary launches of a manually copied app do
not start cleanup.

## Build

- Application source: `3b9d66539e2670f0f128c0f6ef42dfc5b72eeaa6`.
- Version: `0.3.12030826-dev`.
- Built on Jarvis with the existing development identity; deep, strict signature
  verification passed at 2026-12-03 08:27 (UTC+8).
- The application was staged for testing only. Neither the user's MacBook nor
  the active Jarvis host application was replaced or restarted.

## Automated coverage

- `go test -race ./internal/installation ./internal/cli`: passed on the cloud.
- `go test ./internal/localization`, `go vet ./internal/installation`, source
  language checks, and locale generation: passed.
- Image selection covers installed/dragged apps, extracted downloads, similar
  volume names, path traversal, malformed responses, and names with spaces or
  quotes.
- Cleanup tests cover waiting for the installer, a busy volume, disappearing or
  replaced mounts, unavailable image information, and cancellation.
- The macOS regression test mounts two real images, verifies that an occupied
  source stays mounted, then releases it and verifies that cleanup removes only
  that source. Passed on the clean Jarvis `vm1` in 28.86 seconds.

## Isolated installation acceptance

The test used an ephemeral clone of `fennec-base` on Jarvis, acquired at
2026-12-03 08:43 (UTC+8): macOS 27.2.1, arm64, user `admin`, with only Safari and
Utilities initially present in `/Applications`. No Fennec account was signed in.

The installation image contains the signed development app and the same Finder
layout/background used by release packaging. A second image named
`Other QA Image` remains mounted throughout the comparison.

- [Before installation](before-install.png), 2026-12-03 09:29 (UTC+8): Finder's
  sidebar contains both `Fennec` and `Other QA Image`; the installer volume
  window and Install and Open confirmation are visible.
- [After installation](after-install.png), 2026-12-03 09:38 (UTC+8): the installed
  app displays its sign-in panel; the installer volume window and `Fennec`
  sidebar entry are gone; `Other QA Image` remains mounted.
- Process readback confirmed the running UI at
  `/Applications/Fennec.app/Contents/MacOS/Fennec --installed-application /Applications/Fennec.app`.
  `fen start` succeeded, and `fen install --check` returned `required:false` and
  `read_only:false` for `/Applications/Fennec.app`.

- Manual drag-and-drop also passed: after stopping the test app/backend and
  moving the automatically installed bundle aside, the source image was mounted
  again and its app icon was dragged onto Applications in Finder. The resulting
  bundle passed deep, strict signature verification and launched normally;
  `fen start` succeeded and installation inspection returned `required:false`.
  Both the Fennec source image and `Other QA Image` stayed mounted.

The user-facing cleanup was exercised only by clicking Install and Open. No
manual detach command was used to produce the after-install screenshot.
