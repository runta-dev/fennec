# github.com/srwiley/oksvg, maintained by Fennec

A copy of `github.com/srwiley/oksvg` v0.0.0-20221011165216-be6e8873101c
(BSD-3-Clause, see `LICENSE`), used through the `replace` in the repository's
`go.mod`. `fen`/`fennec-terminal queue icon` (FEN-267) uses it to turn the SVG
an agent draws into the project's PNG icon.

## Patches

`public.go` no longer sets `decoder.CharsetReader = charset.NewReaderLabel`
(marked `FENNEC PATCH`). That import pulled in `golang.org/x/net`, whose
current versions require newer `x/text`/`x/term` and a newer
`golang.org/x/crypto` than Fennec's patched copy (v0.31.0). SVG icons are
UTF-8, which `encoding/xml` reads without a charset reader. The upstream
tests and testdata are left out.

`svg_path.go` scales the stroke width by the drawing transform (marked
`FENNEC PATCH`, FEN-474). Upstream used `stroke-width` as device pixels, so a
line drawn on a small viewBox or inside a scaled group came out hairline-thin.
Project icons are line glyphs on a 24 grid drawn into a 256 px icon, which
needs the SVG behaviour.
