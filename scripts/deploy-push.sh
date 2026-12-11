#!/usr/bin/env bash
# Send a docker image archive to deployd and wait for the job to finish.
set -euo pipefail

host="" file=""
while [ $# -gt 0 ]; do
  case "$1" in
    --host) host="${2:-}"; shift 2 ;;
    --file) file="${2:-}"; shift 2 ;;
    *) echo "usage: deploy-push.sh --host <host> --file <archive>" >&2; exit 2 ;;
  esac
done
[ -n "$host" ] && [ -f "$file" ] || { echo "error: --host and an existing --file are required" >&2; exit 2; }

# Overridable only for local tests.
base="${DEPLOYD_BASE_URL:-https://$host}"
retry_sleep="${DEPLOYD_RETRY_SLEEP:-2}"
conflict_sleep="${DEPLOYD_CONFLICT_SLEEP:-30}"
poll_sleep="${DEPLOYD_POLL_SLEEP:-3}"

die() { echo "error: $*" >&2; exit 1; }

sha=$(sha256sum "$file" | cut -d' ' -f1)
size=$(stat -c %s "$file")

[ -n "${ACTIONS_ID_TOKEN_REQUEST_URL:-}" ] && [ -n "${ACTIONS_ID_TOKEN_REQUEST_TOKEN:-}" ] \
  || die "OIDC is unavailable (needs permissions: id-token: write)"
token=$(curl -sS --fail-with-body --max-time 30 \
  -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
  "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=deployd:$host:$sha" | jq -r .value) \
  || die "could not get OIDC token"
[ -n "$token" ] && [ "$token" != "null" ] || die "empty OIDC token"
echo "::add-mask::$token"

# api METHOD PATH [curl args...]: prints the response body, fails on non-2xx.
api() {
  local method=$1 path=$2; shift 2
  curl -sS --fail-with-body --max-time 90 -X "$method" \
    -H "Authorization: Bearer $token" "$@" "$base$path"
}

echo "Uploading $(basename "$file") ($size bytes, sha256 ${sha:0:12}...) to $host"

session=""
for attempt in 1 2 3; do
  if session=$(api POST /v1/uploads -H 'Content-Type: application/json' \
      -d "{\"size\":$size,\"sha256\":\"$sha\"}" 2>&1); then
    break
  fi
  if [[ "$session" == *'"conflict"'* && $attempt -lt 3 ]]; then
    echo "Another deploy is running, retrying in ${conflict_sleep}s ($attempt/3)"
    sleep "$conflict_sleep"
    continue
  fi
  die "could not start upload: $session"
done
id=$(jq -er .id <<<"$session") || die "bad upload response"
chunk_size=$(jq -er .chunk_size <<<"$session") || die "bad upload response"
chunks=$(jq -er .chunks <<<"$session") || die "bad upload response"

for ((n = 0; n < chunks; n++)); do
  for attempt in 1 2 3; do
    if dd if="$file" bs="$chunk_size" skip="$n" count=1 status=none 2>/dev/null \
        | api PUT "/v1/uploads/$id/$n" -H 'Content-Type: application/octet-stream' \
            --data-binary @- >/dev/null; then
      break
    fi
    [ "$attempt" -lt 3 ] || die "chunk $n/$chunks failed after 3 attempts"
    echo "Chunk $n failed, retrying ($attempt/3)"
    sleep "$retry_sleep"
  done
done
echo "Uploaded $chunks chunks"

job=$(api POST "/v1/uploads/$id/complete" 2>&1 | jq -er .job) || die "could not complete upload"

for ((i = 0; i < 100; i++)); do
  res=$(api GET "/v1/jobs/$job" 2>&1) || die "could not read job status: $res"
  state=$(jq -r .state <<<"$res")
  case "$state" in
    succeeded) echo "Deploy succeeded"; exit 0 ;;
    failed | rolled_back) die "deploy $state: $(jq -r '.message // ""' <<<"$res")" ;;
  esac
  sleep "$poll_sleep"
done
die "timed out waiting for the deploy job"
