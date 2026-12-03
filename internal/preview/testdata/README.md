# Audio fixture

`ear-perk.ogg` is the original FEN-796 Ear Perk sound, converted from
`docs/design/fen-796-notification-sounds/01-ear-perk.wav` with:

```sh
ffmpeg -i 01-ear-perk.wav -c:a libvorbis -q:a 2 ear-perk.ogg
```

No external samples are used. The fixture checks local Vorbis-to-PCM playback
conversion, preservation of the source attachment, and reuse of the cached WAV.
FFmpeg is only needed to regenerate this fixture; playback uses the Go decoder.
