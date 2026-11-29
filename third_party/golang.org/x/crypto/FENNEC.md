# golang.org/x/crypto, maintained by Fennec

A copy of `golang.org/x/crypto` v0.31.0 with Fennec's patches, used through
the `replace` in the repository's `go.mod`. Every Fennec binary (iPhone core,
Mac daemon and CLI, cloud `fennec-terminal`) builds with it.

## Patches

All are in `ssh/client_auth.go` and marked `FENNEC PATCH`:

1. With a single configured `AuthMethod`, the client sends it at once instead
   of a `none` request first.
2. With a single public key (not an RSA certificate), the client sends the
   signed `publickey` request at once instead of an unsigned enquiry first.

Each saves one network round trip on every new SSH connection: about 0.45 s
together through the Runta gateway at 220 ms (FEN-248, measured with
`cmd/ux-probe -trace-handshake`).

## Upgrading

1. Replace this directory with the new release (`go mod download -json
   golang.org/x/crypto@<version>`, copy its `Dir`, `chmod -R u+w`).
2. Re-apply the patches (search the old copy for `FENNEC PATCH`) and keep this
   file.
3. Update the `require` version in `go.mod`, then run `go test ./internal/sshpatch/
   ./mobile/ ./internal/terminalstream/` and a `ux-probe -trace-handshake 1`:
   the timeline should show the signed request right after the service accept.
