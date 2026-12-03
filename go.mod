module fennec

go 1.26.0

require (
	github.com/andybalholm/brotli v1.2.7
	github.com/anmitsu/go-shlex v0.0.0-20200514113438-38f4b401e2be
	github.com/chai2010/webp v1.4.0
	github.com/creack/pty v1.1.24
	github.com/gliderlabs/ssh v0.3.8
	github.com/gorilla/websocket v1.5.3
	github.com/klauspost/compress v1.18.2
	github.com/pelletier/go-toml/v2 v2.2.3
	github.com/pkg/sftp v1.13.7
	github.com/srwiley/oksvg v0.0.0-20221011165216-be6e8873101c
	github.com/srwiley/rasterx v0.0.0-20220730225603-2ab79fcdd4ef
	github.com/tailscale/hujson v0.0.0-20221223112325-20486734a56a
	golang.org/x/crypto v0.31.0
	golang.org/x/sys v0.49.0
	golang.org/x/term v0.27.0
	golang.org/x/text v0.43.0
	modernc.org/sqlite v1.38.2
)

require (
	github.com/jfreymuth/oggvorbis v1.0.5
	golang.org/x/image v0.47.0
)

require github.com/jfreymuth/vorbis v1.0.2 // indirect

require (
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/ebitengine/purego v0.10.1 // indirect
	github.com/gen2brain/webp v0.6.4
	github.com/google/uuid v1.6.0 // indirect
	github.com/kr/fs v0.1.0 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/ncruces/go-strftime v0.1.9 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/exp v0.0.0-20250620022241-b7579e27df2b // indirect
	golang.org/x/mobile v0.0.0-20261011034528-197770444867 // indirect
	golang.org/x/mod v0.42.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/tools v0.52.0 // indirect
	modernc.org/libc v1.66.3 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.11.0 // indirect
)

// Fennec maintains golang.org/x/crypto (SSH client patches, FEN-248):
// third_party/golang.org/x/crypto/FENNEC.md.
replace golang.org/x/crypto => ./third_party/golang.org/x/crypto

// Fennec maintains a copy of oksvg without its x/net dependency (FEN-267):
// third_party/github.com/srwiley/oksvg/FENNEC.md.
replace github.com/srwiley/oksvg => ./third_party/github.com/srwiley/oksvg
