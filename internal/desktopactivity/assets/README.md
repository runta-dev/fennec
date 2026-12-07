# Message notification sound

`task-done.wav` is the default message notification sound (FEN-1152). It replaces
the FEN-796 Sand Step sound. The source is the owner-supplied
`fennec-task-done.mp3` (25,946 bytes, SHA256
`fa6e64110e09045ed24b52558dd24ea727603addd5080278d10916d15b8cbe95`).

Conversion: `ffmpeg -i fennec-task-done.mp3 -map_metadata -1 -af volume=-4dB
-c:a pcm_s16le -ar 44100 -ac 2 -fflags +bitexact -flags:a +bitexact task-done.wav`.
That gives 44.1 kHz stereo 16-bit PCM WAV, 0.48 seconds (21,168 frames, with the MP3
encoder priming and padding removed), starting immediately. The only change to the
audio is a uniform -4 dB gain, which brings the loudness in line with Sand Step:
-22.5 LUFS against -23.2, and active RMS -22.2 dB against -22.4. The source measures
-18.5 LUFS. The sample rate and channels are unchanged.

macOS notification sounds cannot play MP3, so Desktop bundles the WAV as
`fennec-task-done.wav` and also embeds it for direct `AVAudioPlayer` fallback.
The message notification sound setting (on by default) controls it.

Every Fennec sound on macOS uses this file, including Menubar notifications,
unless the person picks a file in Desktop Settings › Custom sound file (see
`docs/desktop-app.md`). FEN-1152 found Macs still playing Herdr's sound because
an old `desktop-sounds.json` named `custom-sounds/herdr-soft-pair.mp3` as
`done`; those paths are ignored, and only the new setting chooses a file.
Herdr's `done.mp3` was removed from this directory at the same time.
