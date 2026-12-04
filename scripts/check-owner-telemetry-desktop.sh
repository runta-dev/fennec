#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$HOME/.cargo/bin:/opt/homebrew/bin:$PATH"
zig_version=$(cat .zig-version)
export ZIG="${ZIG:-$HOME/.local/opt/zig-aarch64-macos-$zig_version/zig}"
export FENNEC_TEST_MODE=1
export GOMAXPROCS=2
export GOFLAGS=-p=2
curl -fsS --max-time 5 http://127.0.0.1:18746/qa/evidence | jq -e '.project == "telemetry-qa"' >/dev/null
cargo build --manifest-path desktop/Cargo.toml --locked --quiet --features qa
target=$(cargo metadata --manifest-path desktop/Cargo.toml --no-deps --format-version 1 | jq -r .target_directory)
export FENNEC_OWNER_QA_DESKTOP="$target/debug/fennec-desktop"
export FENNEC_OWNER_QA_OUTPUT="$HOME/.cache/fennec-owner-telemetry-qa/desktop"
go test -count=1 -v ./internal/cli -run '^TestInstalledDesktopOwnerTelemetry$'
