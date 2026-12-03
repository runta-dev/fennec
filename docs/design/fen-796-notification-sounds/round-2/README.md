# Round 2: compact messaging pops

Status: not selected. Feedback #3185 chose first-round `04-sand-step.wav`
instead. Retained only as a reproducible design record.

FEN-796, user feedback #3155: all six first-round candidates were rejected.
The requested direction is the friendly, simple feel of a messaging notification,
with WhatsApp cited as a style reference. These new candidates use original
parameters and mathematical synthesis only. No WhatsApp recording, transcription,
extracted waveform, sampled sound, or external audio source was used.

Each voice is a sine with a restrained second harmonic, a 7 ms raised-cosine
attack, a short exponential pitch settling, and a cosine-squared release.
There are no resonating bell modes, wooden-bar modes, plucked-string models,
chords, echo or reverb. Differences come from pitch, brightness, pulse count
and pulse spacing. The manifest records all synthesis parameters and hashes.

| File | Name | Character | Duration |
| --- | --- | --- | --- |
| `r2-01-soft-pop.wav` | Soft Pop | Low, warm single pop | 0.22 s |
| `r2-02-clear-pop.wav` | Clear Pop | Brighter single pop | 0.24 s |
| `r2-03-soft-double.wav` | Soft Double | Two close-pitched warm bubbles | 0.26 s |
| `r2-04-even-double.wav` | Even Double | Two same-pitch dots | 0.29 s |
| `r2-05-up-double.wav` | Up Double | Low-high pair | 0.31 s |
| `r2-06-tiny-triple.wav` | Tiny Triple | Three dots, rising then settling | 0.36 s |

Reproduce from the repository root:

```sh
go run ./docs/design/fen-796-notification-sounds/round-2/generate.go ./docs/design/fen-796-notification-sounds/round-2
```

WAV format: 48 kHz, mono, 16-bit PCM. Full-clip RMS target: -23 dBFS;
peak ceiling: 0.32 full scale. Every clip begins and ends on a zero sample.
Level matching is not a claim of identical perceived loudness.

Validation: regeneration into a separate directory produced byte-identical WAVs
and manifest. Independent FFmpeg decoding confirmed all six durations, mono
48 kHz PCM, -23.0 dBFS mean levels and -10.3 to -12.2 dBFS peaks without clipping.
The generator's package passed `go vet`. These are signal/format checks;
subjective listening and native device acceptance remain with selection.

Deliver these six WAVs as normal channel attachments with `audio/wav` MIME.
Do not use the earlier preview protocol: the user reported those links did
not open. The first-round page and files are historical rejected work.
User selection will return through a form to FEN-796. Do not replace either
Desktop or iOS defaults until a candidate is selected.
