# Message notification sound

`message.wav` is the original Sand Step candidate selected in FEN-796 (#3185).
It is byte-identical to `docs/design/fen-796-notification-sounds/04-sand-step.wav`.
The generator and manifest in that directory document its mathematical modal
synthesis and checksum. No third-party recording or sampled sound is used.

The file is mono 48 kHz, 16-bit PCM WAV, approximately 0.58 seconds, and starts
immediately. Desktop bundles it as `fennec-message.wav`; iOS bundles it as
`message.wav`. Neither player should skip the first 38 ms as the old MP3 did.
Message notification sound is controlled separately by each client's settings.
