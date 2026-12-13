#!/usr/bin/env bash
set -euo pipefail
umask 077
key=$(mktemp)
pid=
cleanup() {
    if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" || true; fi
    unlink "$key"
}
trap cleanup EXIT
openssl rand -hex 32 > "$key"
for mode in full compact; do
    DIAG_ADDR=127.0.0.1:18443 DIAGNOSTIC_API_KEYS_FILE="$key" DIAG_MODE="$mode" dist/release/agent-diagnostic-linux-amd64 &
    pid=$!
    for _ in {1..20}; do
        if curl -fsS http://127.0.0.1:18443/healthz >/dev/null; then break; fi
        sleep 0.25
    done
    kill -0 "$pid"
    DIAG_SMOKE_COMPACT=$([[ "$mode" = compact ]] && echo 1 || echo 0) DIAG_SMOKE_KEY_FILE="$key" make smoke
    kill "$pid"
    wait "$pid"
    pid=
done
