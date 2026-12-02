#!/usr/bin/env bash
# Owner agent token benchmark (FEN-420). See docs/benchmarks/owner-agent-tokens.md.
#
#   scripts/owner-token-bench.sh            # simulated: all scenarios and strategies (~1 min, no model calls)
#   scripts/owner-token-bench.sh --quick    # the burst scenario only (the check `go test` runs)
#   scripts/owner-token-bench.sh --live     # also the real Magpie: 6 messages 30 s apart, old way vs FEN-420 (spends real tokens)
#
# On the cloud computer it also reads, when they are there:
#   ~/.config/magpie/usage.jsonl             the owner agent's real calls (before/after, S, D, n)
#   ~/.fen/board                             the real board (prompt sizes before/after)
# Override with FENNEC_TOKEN_BENCH_LEDGER, FENNEC_TOKEN_BENCH_BOARD (a home dir), FENNEC_TOKEN_BENCH_PROJECT.
# The report is printed and written to ${FENNEC_TOKEN_BENCH_OUT:-/tmp/owner-token-bench.md}.
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="/usr/local/go/bin:$PATH"
mode=full
for a in "$@"; do
  case "$a" in
    --quick) mode=quick ;;
    --live) export FENNEC_TOKEN_BENCH_LIVE=1 ;;
    -h|--help) sed -n 2,13p "$0"; exit 0 ;;
    *) echo "unknown option $a" >&2; exit 2 ;;
  esac
done
[[ $mode == full ]] && export FENNEC_TOKEN_BENCH=1
if [[ -z "${FENNEC_TOKEN_BENCH_LEDGER:-}" && -f "$HOME/.config/magpie/usage.jsonl" ]]; then
  export FENNEC_TOKEN_BENCH_LEDGER="$HOME/.config/magpie/usage.jsonl"
fi
if [[ -z "${FENNEC_TOKEN_BENCH_BOARD:-}" && -d "$HOME/.fen/board/projects" ]]; then
  export FENNEC_TOKEN_BENCH_BOARD="$HOME"
fi
export FENNEC_TOKEN_BENCH_OUT="${FENNEC_TOKEN_BENCH_OUT:-/tmp/owner-token-bench.md}"
rm -f "$FENNEC_TOKEN_BENCH_OUT"
run='^TestTokenBench$'
[[ -n "${FENNEC_TOKEN_BENCH_LIVE:-}" ]] && run='^TestTokenBench(Live)?$'
go test ./internal/agents/owner -run "$run" -count=1 -v -timeout 60m | grep -v '^20[0-9][0-9]/' | grep -v '^=== RUN' || true
echo
echo "report: $FENNEC_TOKEN_BENCH_OUT"
