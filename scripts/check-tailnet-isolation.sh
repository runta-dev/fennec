#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
export FENNEC_TEST_MODE=1
test -z "$(gofmt -l internal/tailnet internal/tailnetpolicy cmd/tailnet-policy)"
go run ./cmd/check-english
go vet ./internal/tailnet ./internal/tailnetpolicy ./cmd/tailnet-policy
go test -race -count=1 ./internal/tailnet ./internal/tailnetpolicy ./cmd/tailnet-policy ./internal/localssh ./internal/preview
docker build -t fennec-tailnet-qa:local -f deploy/tailnet-qa/Dockerfile .
FENNEC_TAILNET_QA=1 go test -v -count=1 -timeout=10m -run '^TestIsolatedTailnetLive$' ./internal/tailnetpolicy
