# FEN-796 notification sound candidates

Status: superseded by FEN-1152, which made the owner-supplied
`fennec-task-done.mp3` the default (`internal/desktopactivity/assets/task-done.wav`;
see that directory's README). Earlier, feedback #3185 selected first-round
`04-sand-step.wav`, superseding the rejection (#3155), and it shipped as
`internal/desktopactivity/assets/message.wav` until FEN-1152. Round 2
is not selected. Message notification sound is enabled by default and can
be disabled in each client's settings. The old preview links were reported
to render as raw text and fail to open (#3152); use ordinary attachments.

Six original, deterministic sound sketches. The selection record above identifies
the one promoted to the production message sound; the rest remain design assets.

## Audition and reproduce

Open `index.html` directly. All six WAVs are embedded, so the page works offline.
It provides one playback button and a WAV download per candidate, a common volume
control, and stops the previous sound when another is selected. Playback requires
a user gesture. Start at a comfortable device volume.

From the repository root:

```sh
go run ./docs/design/fen-796-notification-sounds/generate.go ./docs/design/fen-796-notification-sounds
```

The generator uses only the Go standard library. Its output is mono, 48 kHz,
16-bit PCM WAV. All samples are synthesized mathematically; no recordings,
external sound libraries, samples, model services, or third-party compositions
are used. The source and generated assets are original project work and introduce
no third-party audio licensing dependency. `manifest.json` records each method,
duration, decoded PCM peak/RMS levels and file SHA-256.

| File | Name | Character | Duration |
| --- | --- | --- | --- |
| `01-ear-perk.wav` | Ear Perk | Bright wooden two-note hop | 0.52 s |
| `02-amber-bell.wav` | Amber Bell | Rounded bell, soft longer decay | 0.78 s |
| `03-fox-call.wav` | Fox Call | Brief rising synthetic call | 0.46 s |
| `04-sand-step.wav` | Sand Step | Dry, lower ceramic taps | 0.58 s |
| `05-dune-glow.wav` | Dune Glow | Warm, gently opening triad | 0.68 s |
| `06-tail-flick.wav` | Tail Flick | Compact single pluck | 0.40 s |

Each starts at zero and ends with a tapered decay. RMS is targeted at -23 dBFS
over the full clip, with a 0.35 full-scale peak ceiling. This is a level-matched
comparison, not a claim of identical perceived loudness. Device speakers,
headphones and volume settings affect the final impression. No long reverb,
stereo dependency or sharp high-frequency noise is used.

## Existing playback inventory

Inspected source base: `c75924b7` (2026-12-03). Historical: since FEN-1152,
`done.mp3` is deleted and `desktop-sounds.json` custom paths are ignored.

- Shared default: `internal/desktopactivity/assets/done.mp3`.
- Desktop: `desktop/src/sound.rs` embeds that file in `DEFAULT_SOUND`.
  `scripts/build-macos.sh` also copies it to the app bundle as
  `Contents/Resources/fennec-done.mp3`. Bundled playback uses a sound-only
  `UNUserNotificationCenter` request; direct `AVAudioPlayer` is the fallback
  for unbundled, denied-permission, or external-custom-path cases.
  Settings are read from `desktop-sounds.json`; `message` / `done` paths can
  override the asset. `desktop/src/app/main_channel.rs` gates incoming sounds.
- iOS: `ios/project.yml` includes the same shared `done.mp3` as a bundle
  resource. `ios/Fennec/Workspaces/NotificationSound.swift` prewarms and plays it
  through `AVAudioPlayer` with an ambient, mix-with-others audio session.
  `ios/Fennec/Workspaces/RoutinesView.swift` calls `playIfNeeded`.
- Both direct players skip approximately 38 ms of leading silence in the old
  MP3. Do not carry that skip over to these WAVs, which begin immediately.
- FEN-550 established `notify=true` gating; later delivery behavior includes
  FEN-688/FEN-718. Preserve those behaviors when integrating the chosen sound.

## Validation

- Regenerated all WAVs, the manifest and HTML into a separate directory and
  compared them byte-for-byte: identical.
- Independently decoded all six WAVs with FFmpeg: 0.40-0.78 s, mean levels
  -23.0 to -23.1 dBFS and peaks -9.1 to -12.4 dBFS, with no clipping.
- In isolated headless Chrome, decoded all embedded WAVs and verified each
  playback advances and ends, switching stops the previous sound, the stop
  toggle works, and the 390 px layout has no horizontal overflow.
- `go vet ./docs/design/fen-796-notification-sounds` and the repository
  `go run ./cmd/check-english` source/localization check passed.
- These are browser and signal checks, not a subjective listening evaluation
  or validation of the native Desktop/iOS preview containers.

## Selection boundary

Feedback #3185 selected Sand Step for Desktop and iOS. Both expose the localized
Message notification sound setting, enabled by default; existing Desktop opt-outs
are preserved. The iOS switch independently gates the existing notification
category preference. Preserve notify gating and existing Focus/mute behavior.
The browser audition checks above do not claim native-device acceptance.
