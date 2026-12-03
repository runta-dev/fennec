#!/bin/sh
# Runs a build step that downloads over HTTPS (go mod download, Node.js) and
# also trusts the CA in the optional BuildKit secret extra_ca. Fennec's own CI
# runner sits behind an egress gateway that re-signs TLS with its own CA, so
# the BYOC verify job passes that CA here (FEN-820). Without the secret the
# step runs unchanged, and the CA never ends up in the image.
set -eu
ca=/run/secrets/extra_ca
if [ -s "$ca" ]; then
  bundle=$(mktemp)
  trap 'rm -f "$bundle"' EXIT
  cat /etc/ssl/certs/ca-certificates.crt "$ca" > "$bundle"
  export SSL_CERT_FILE="$bundle" CURL_CA_BUNDLE="$bundle"
fi
"$@"
