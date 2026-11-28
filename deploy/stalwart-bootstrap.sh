#!/usr/bin/env bash
# One-shot headless bootstrap helper for a fresh Stalwart v1.2.1 empty volume.
#
# Usage (from repository root or deploy/):
#   ./deploy/stalwart-bootstrap.sh mx.example.com [example.com]

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

for cmd in docker curl python3 openssl; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "Error: required command '$cmd' was not found in PATH." >&2
    exit 1
  fi
done

HOSTNAME_ARG="${1:-}"
DOMAIN_ARG="${2:-}"
if [ -z "$HOSTNAME_ARG" ]; then
  echo "Usage: $0 <public-mail-hostname> [default-domain]   (example: $0 mx.example.com example.com)" >&2
  exit 1
fi
if [ -z "$DOMAIN_ARG" ]; then
  # Use an isolated internal management domain so the user's real mail domain
  # remains unowned in Stalwart and can be created/verified cleanly from Bryfo Admin.
  DOMAIN_ARG="sys.${HOSTNAME_ARG}"
fi

if [ -z "${BRYFO_STALWART_HTTP_PORT:-}" ] && [ -f ".env" ]; then
  env_port="$(grep -E '^[[:space:]]*BRYFO_STALWART_HTTP_PORT=' .env | tail -n 1 | cut -d= -f2- | sed -E 's/[[:space:]]+#.*$//' | tr -d "\"'[:space:]" || true)"
  if [ -n "$env_port" ]; then
    BRYFO_STALWART_HTTP_PORT="$env_port"
  fi
fi

COMPOSE_FILES=(-f docker-compose.yml -f docker-compose.mailserver.yml)
if [ -f ".env" ]; then
  COMPOSE_FILES=(--env-file .env "${COMPOSE_FILES[@]}")
fi
RECOVERY_PASS="$(openssl rand -hex 20)"
RECOVERY_PORT="${BRYFO_STALWART_HTTP_PORT:-18095}"

if ! [[ "$RECOVERY_PORT" =~ ^[0-9]+$ ]]; then
  echo "Error: invalid BRYFO_STALWART_HTTP_PORT: ${RECOVERY_PORT}" >&2
  exit 1
fi

if [ -n "$(docker compose "${COMPOSE_FILES[@]}" ps -q --status running stalwart 2>/dev/null || true)" ]; then
  echo "Error: stalwart service is already running. Stop it first before running bootstrap:" >&2
  echo "  docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.mailserver.yml stop stalwart" >&2
  exit 1
fi

if python3 -c 'import socket,sys; s=socket.socket(); s.settimeout(0.5); rc=s.connect_ex(("127.0.0.1", int(sys.argv[1]))); s.close(); sys.exit(0 if rc == 0 else 1)' "$RECOVERY_PORT" 2>/dev/null; then
  echo "Error: 127.0.0.1:${RECOVERY_PORT} is already in use on the host. Free the port or set BRYFO_STALWART_HTTP_PORT before bootstrapping." >&2
  exit 1
fi

# Pass credential via process environment (`-e STALWART_RECOVERY_ADMIN` without `=value`)
# and `curl --config -` stdin so the temporary secret never appears in `ps aux` argv.
echo "[1/4] Starting temporary Stalwart recovery container..."
STALWART_RECOVERY_ADMIN="recovery:${RECOVERY_PASS}" \
  docker compose "${COMPOSE_FILES[@]}" run -d --rm --name bryfo-stalwart-bootstrap \
    -p "127.0.0.1:${RECOVERY_PORT}:8080" \
    -e STALWART_RECOVERY_ADMIN \
    stalwart >/dev/null

cleanup() {
  docker rm -f bryfo-stalwart-bootstrap >/dev/null 2>&1 || true
}
trap cleanup EXIT

curl_recovery() {
  printf 'user = "recovery:%s"\n' "$RECOVERY_PASS" | curl -fsS --config - "$@"
}

echo "[2/4] Waiting for recovery JMAP session on 127.0.0.1:${RECOVERY_PORT}..."
READY=0
for _ in $(seq 1 30); do
  if curl_recovery -L "http://127.0.0.1:${RECOVERY_PORT}/.well-known/jmap" 2>/dev/null \
    | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get("apiUrl")' >/dev/null 2>&1; then
    READY=1
    break
  fi
  sleep 1
done
if [ "$READY" -ne 1 ]; then
  echo "Timed out waiting for Stalwart recovery JMAP session." >&2
  exit 1
fi

echo "[3/4] Running x:Bootstrap/get + x:Bootstrap/set (defaultHostname=${HOSTNAME_ARG}, defaultDomain=${DOMAIN_ARG})..."
GET_RESP="$(curl_recovery \
  -H 'Content-Type: application/json' \
  -d '{"using":["urn:ietf:params:jmap:core","urn:stalwart:jmap"],"methodCalls":[["x:Bootstrap/get",{}, "b0"]]}' \
  "http://127.0.0.1:${RECOVERY_PORT}/jmap")"

BOOTSTRAP_ID="$(printf '%s' "$GET_RESP" | python3 -c 'import json,sys; d=json.load(sys.stdin); lst=d["methodResponses"][0][1].get("list") or []; print(lst[0]["id"] if lst else "")')"
if [ -z "$BOOTSTRAP_ID" ]; then
  echo "Failed to obtain x:Bootstrap singleton id (volume may already be initialized)." >&2
  exit 1
fi

PAYLOAD="$(python3 -c 'import json,sys; print(json.dumps({"using":["urn:ietf:params:jmap:core","urn:stalwart:jmap"],"methodCalls":[["x:Bootstrap/set",{"update":{sys.argv[1]:{"defaultHostname":sys.argv[2],"defaultDomain":sys.argv[3]}}},"b1"]]}))' "$BOOTSTRAP_ID" "$HOSTNAME_ARG" "$DOMAIN_ARG")"

SET_RESP="$(curl_recovery \
  -H 'Content-Type: application/json' \
  -d "$PAYLOAD" \
  "http://127.0.0.1:${RECOVERY_PORT}/jmap")"

echo "[4/4] Verifying bootstrap response and cleaning up temporary recovery container..."
printf '%s\n' "$SET_RESP" | python3 -c '
import json, sys
d = json.load(sys.stdin)
res = d["methodResponses"][0][1]
not_upd = res.get("notUpdated") or {}
if not_upd:
    sys.stderr.write("x:Bootstrap/set failed (notUpdated): " + json.dumps(not_upd) + "\n")
    sys.exit(1)
upd = res.get("updated") or {}
found = False
for _, v in upd.items():
    if isinstance(v, dict) and v.get("username") and v.get("secret"):
        print("============================================================")
        print("ONE-TIME STALWART ADMIN CREDENTIALS (save immediately!):")
        print("  Username:", v["username"])
        print("  Password:", v["secret"])
        print("============================================================")
        found = True
if not found:
    sys.stderr.write("x:Bootstrap/set did not return admin username/secret; inspect volume state before retrying.\n")
    sys.exit(1)
'

cleanup
trap - EXIT
echo "Bootstrap complete. Start normal Stalwart service with:"
echo "  docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.mailserver.yml up -d"
