# Isolated message sound acceptance

The shared batch lane builds this local IPC fixture with
`go build -o "$FENNEC_SOUND_PROBE_BIN" ./acceptance/sound-probe` and signs it with
the lane's existing development identity. The acceptance script consumes that
binary; it never compiles. Jarvis also has the previously signed fixture at
`~/.cache/fen796-validation/sound-probe-v2`.

The fixture exposes synthetic project `fen796`, settings, and message heads on
an isolated Unix socket. It has no production account or remote connection.
Each acceptance invocation owns a temporary HOME and its own helper process.
The installed Desktop bundle runs in a background window with sound explicitly
enabled, so real notification dispatch and AVAudioPlayer fallback can be checked.
The script captures both switch states in the requested theme and verifies the
packaged WAV hash against the selected first-round Sand Step.
