#!/usr/bin/env bash
# Owner agent response-time benchmark (FEN-485, #858). See docs/benchmarks/owner-agent-latency.md.
#
#   scripts/owner-latency-bench.sh               # 6 rounds × 3 messages per model (~25 min, real tokens)
#   scripts/owner-latency-bench.sh --reference   # also the FEN-420 6-message live run per model (TestTokenBenchLive)
#
# Runs the real owner agent (Runner.answer) on scratch copies of the generated bench board,
# through the real Magpie on this cloud computer, each model pinned. Nothing touches the real
# board, channels, knowledge or agenda, and the production model choice is not changed.
# Settings: FENNEC_LATENCY_BENCH_MODELS (comma list, default cursor/grok-4.7@256k,codex/gpt-6-astra,
# claude/claude-opus-5-5), FENNEC_LATENCY_BENCH_ROUNDS (6), FENNEC_LATENCY_BENCH_GAP (15s).
# Output: ${OUT_DIR:-/tmp/owner-latency-bench}/{latency.md,latency.jsonl,reference.md}.
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="/usr/local/go/bin:$PATH"
reference=
for a in "$@"; do
  case "$a" in
    --reference) reference=1 ;;
    -h|--help) sed -n 2,12p "$0"; exit 0 ;;
    *) echo "unknown option $a" >&2; exit 2 ;;
  esac
done
out="${OUT_DIR:-/tmp/owner-latency-bench}"
mkdir -p "$out"
rm -f "$out/latency.jsonl"
models="${FENNEC_LATENCY_BENCH_MODELS:-cursor/grok-4.7@256k,codex/gpt-6-astra,claude/claude-opus-5-5}"
FENNEC_LATENCY_BENCH_LIVE=1 FENNEC_LATENCY_BENCH_MODELS="$models" \
  FENNEC_LATENCY_BENCH_JSONL="$out/latency.jsonl" FENNEC_LATENCY_BENCH_OUT="$out/latency.md" \
  go test ./internal/agents/owner -run '^TestLatencyBenchLive$' -count=1 -v -timeout 120m \
  | grep -v '^20[0-9][0-9]/' | grep -v '^=== RUN' || true
if [[ -n "$reference" ]]; then
  rm -f "$out/reference.md"
  FENNEC_TOKEN_BENCH_LIVE=1 FENNEC_TOKEN_BENCH_MODELS="$models" FENNEC_TOKEN_BENCH_OUT="$out/reference.md" \
    go test ./internal/agents/owner -run '^TestTokenBenchLive$' -count=1 -v -timeout 120m \
    | grep -v '^20[0-9][0-9]/' | grep -v '^=== RUN' || true
fi
echo
echo "report: $out/latency.md (raw: $out/latency.jsonl)"
if [[ -n "$reference" ]]; then echo "reference: $out/reference.md"; fi
