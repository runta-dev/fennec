# github.com/srwiley/oksvg, maintained by Fennec

A copy of `github.com/srwiley/oksvg` v0.0.0-20221011165216-be6e8873101c
(BSD-3-Clause, see `LICENSE`), used through the `replace` in the repository's
`go.mod`. `fen`/`fennec-terminal queue icon` (FEN-267) uses it to turn the SVG
an agent draws into the project's PNG icon.

## Patch

`public.go` no longer sets `decoder.CharsetReader = charset.NewReaderLabel`
(marked `FENNEC PATCH`). That import pulled in `golang.org/x/net`, whose
current versions require newer `x/text`/`x/term` and a newer
`golang.org/x/crypto` than Fennec's patched copy (v0.31.0). SVG icons are
UTF-8, which `encoding/xml` reads without a charset reader. The upstream
tests and testdata are left out.
