#!/bin/sh
# Starts a built croncrow server on a fresh, temporary data directory for
# end-to-end tests. Build first with `make build` (or `make server`).
#
#   e2e/start-server.sh                 # http://127.0.0.1:18080
#   CRONCROW_E2E_PORT=18181 e2e/start-server.sh
#
# Environment: CRONCROW_BIN (default bin/croncrow), CRONCROW_E2E_PORT
# (default 18080), CRONCROW_E2E_DATA (default: a new temporary directory,
# removed on exit).
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="${CRONCROW_BIN:-$ROOT/bin/croncrow}"
PORT="${CRONCROW_E2E_PORT:-18080}"
[ -x "$BIN" ] || { echo "croncrow binary not found at $BIN: run 'make build' first" >&2; exit 1; }
if [ -n "${CRONCROW_E2E_DATA:-}" ]; then
	DATA="$CRONCROW_E2E_DATA"
	mkdir -p "$DATA"
else
	DATA="$(mktemp -d)"
	trap 'rm -rf "$DATA"' EXIT INT TERM
fi
CRONCROW_ADDR="127.0.0.1:$PORT" \
CRONCROW_DATA_DIR="$DATA" \
CRONCROW_LOG_LEVEL="${CRONCROW_LOG_LEVEL:-warn}" \
CRONCROW_SECURE_COOKIES=false \
	"$BIN" &
PID=$!
trap 'kill $PID 2>/dev/null; wait $PID 2>/dev/null; [ -n "${CRONCROW_E2E_DATA:-}" ] || rm -rf "$DATA"' EXIT INT TERM
wait $PID
