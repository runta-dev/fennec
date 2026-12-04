#!/usr/bin/env bash
# Download flood ceiling for runfennec.com and its fennec.runta.com alias
# (FEN-876): one WAF rate limiting rule per zone, kept here so it can be
# reviewed and re-applied.
#
#   scripts/cloudflare-waf.sh check     show each zone's rate limiting rules
#   scripts/cloudflare-waf.sh plan      show what apply would send
#   scripts/cloudflare-waf.sh apply     create or update the rule
#   scripts/cloudflare-waf.sh remove    delete the rule (nothing else)
#
# Needs CLOUDFLARE_API_TOKEN with Zone > Zone WAF > Edit and Zone > Zone >
# Read on both zones (or CLOUDFLARE_API_TOKEN_FILE naming a file holding it).
#
# The zones are on the Free plan, which allows one rate limiting rule per
# zone, counted per IP (and Cloudflare location), matching the path only,
# with a 10 s period and a 10 s block. Over the limit Cloudflare answers 429
# before the Worker runs, so a flood costs neither Worker requests nor R2
# reads. The Worker's own per-IP budgets (website/deploy/worker.js) are the
# finer limit behind it: 300 metadata, 30 large-file and 300 cloud-binary
# requests a minute, about 105 per 10 s at most when spread evenly. 200 per
# 10 s leaves room for a burst of cloud computers fetching their binary after
# a release (they share one egress address and fall back to an upload from
# the Mac) while stopping anything above 20 requests a second.
#
# The Free plan cannot match the host, so on runta.com the rule also covers
# runta.com/download/*; at 20 requests a second per IP no person notices.
#
# The script touches only the rule whose ref is fennec_download_ceiling. If
# a zone's free slot holds another rule, apply stops instead of replacing it.
set -euo pipefail

ZONES=(runfennec.com runta.com)
REF=fennec_download_ceiling
RULE=$(cat <<'JSON'
{
  "ref": "fennec_download_ceiling",
  "description": "FEN-876: per-IP ceiling for Fennec downloads (scripts/cloudflare-waf.sh)",
  "expression": "(starts_with(http.request.uri.path, \"/download/\"))",
  "action": "block",
  "ratelimit": {
    "characteristics": ["cf.colo.id", "ip.src"],
    "period": 10,
    "requests_per_period": 200,
    "mitigation_timeout": 10
  },
  "enabled": true
}
JSON
)
API=https://api.cloudflare.com/client/v4

mode=${1:-check}
case "$mode" in check|plan|apply|remove) ;; *) echo "usage: $0 check|plan|apply|remove" >&2; exit 2 ;; esac
if [[ "$mode" == plan ]]; then
  echo "Rule $REF for the http_ratelimit phase of ${ZONES[*]}:"
  jq . <<<"$RULE"
  exit 0
fi

if [[ -z "${CLOUDFLARE_API_TOKEN:-}" && -n "${CLOUDFLARE_API_TOKEN_FILE:-}" ]]; then
  CLOUDFLARE_API_TOKEN=$(<"$CLOUDFLARE_API_TOKEN_FILE")
fi
[[ -n "${CLOUDFLARE_API_TOKEN:-}" ]] || { echo "CLOUDFLARE_API_TOKEN is not set" >&2; exit 2; }

# cf METHOD PATH [BODY] prints the response; it fails on success:false unless
# the caller allows the given HTTP status.
cf() {
  local method=$1 path=$2 body=${3:-} out status
  out=$(mktemp)
  status=$(curl -sS -o "$out" -w '%{http_code}' -X "$method" "$API$path" \
    -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" -H 'Content-Type: application/json' \
    ${body:+--data "$body"})
  if [[ "$status" == 404 && "$method" == GET ]]; then rm -f "$out"; echo '{"result":null}'; return 0; fi
  if ! jq -e '.success' "$out" >/dev/null; then
    echo "$method $path: HTTP $status" >&2; jq -c '.errors' "$out" >&2 || cat "$out" >&2
    rm -f "$out"; return 1
  fi
  cat "$out"; rm -f "$out"
}

for zone in "${ZONES[@]}"; do
  zone_id=$(cf GET "/zones?name=$zone" | jq -r '.result[0].id // empty')
  [[ -n "$zone_id" ]] || { echo "$zone: zone not found" >&2; exit 1; }
  entry=$(cf GET "/zones/$zone_id/rulesets/phases/http_ratelimit/entrypoint")
  ruleset_id=$(jq -r '.result.id // empty' <<<"$entry")
  ours=$(jq -r --arg ref "$REF" '.result.rules // [] | map(select(.ref == $ref)) | .[0].id // empty' <<<"$entry")
  others=$(jq -r --arg ref "$REF" '.result.rules // [] | map(select(.ref != $ref)) | length' <<<"$entry")
  case "$mode" in
    check)
      echo "== $zone ($zone_id) ruleset ${ruleset_id:-none}"
      jq '.result.rules // [] | map({id, ref, description, expression, action, ratelimit, enabled, last_updated})' <<<"$entry" ;;
    apply)
      if [[ -z "$ruleset_id" ]]; then
        cf PUT "/zones/$zone_id/rulesets/phases/http_ratelimit/entrypoint" "$(jq -n --argjson r "$RULE" '{rules: [$r]}')" >/dev/null
        echo "$zone: created the http_ratelimit entrypoint with $REF"
      elif [[ -n "$ours" ]]; then
        cf PATCH "/zones/$zone_id/rulesets/$ruleset_id/rules/$ours" "$RULE" >/dev/null
        echo "$zone: updated $REF ($ours)"
      elif [[ "$others" -gt 0 ]]; then
        echo "$zone: its rate limiting slot holds $others other rule(s); not replacing them" >&2
        jq -c '.result.rules[] | {id, ref, description, expression}' <<<"$entry" >&2
        exit 1
      else
        cf POST "/zones/$zone_id/rulesets/$ruleset_id/rules" "$RULE" >/dev/null
        echo "$zone: added $REF"
      fi ;;
    remove)
      if [[ -n "$ours" ]]; then
        cf DELETE "/zones/$zone_id/rulesets/$ruleset_id/rules/$ours" >/dev/null
        echo "$zone: removed $REF"
      else
        echo "$zone: no $REF rule"
      fi ;;
  esac
done
