#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export PATH="/usr/local/go/bin:$PATH"
output=$(mktemp -d)
name="fennec-owner-telemetry-qa-$$"
cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  rm -rf "$output"
}
trap cleanup EXIT INT TERM
CGO_ENABLED=0 go build -ldflags '-X fennec/internal/updater.BuildVersion=0.0.0-dev' -o "$output/fennec-terminal" ./cmd/fennec-terminal
CGO_ENABLED=0 go build -o "$output/owner-telemetry-qa" ./cmd/owner-telemetry-qa
docker run --rm --name "$name" \
  -p "127.0.0.1:${FENNEC_QA_PORT:-18746}:8080" \
  -e HOME=/qa/home -e FENNEC_TEST_MODE=1 \
  -e FENNEC_TELEMETRY_URL=https://fennec-website-test.runta-inc.workers.dev/api/telemetry \
  -v "$output:/qa/bin:ro" \
  -v /etc/ssl/certs/ca-certificates.crt:/etc/ssl/certs/ca-certificates.crt:ro \
  debian:bookworm-slim /qa/bin/owner-telemetry-qa
