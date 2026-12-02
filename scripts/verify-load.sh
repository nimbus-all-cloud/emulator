#!/bin/sh
set -eu

if [ "$#" -lt 1 ]; then
  echo "usage: $0 ENDPOINT[,ENDPOINT...] [REQUESTS] [CONCURRENCY] [MAX_P95_MS]" >&2
  exit 2
fi

NIMBUS_LOAD_ENDPOINTS="$1"
NIMBUS_LOAD_REQUESTS="${2:-2000}"
NIMBUS_LOAD_CONCURRENCY="${3:-32}"
NIMBUS_LOAD_MAX_P95_MS="${4:-750}"
export NIMBUS_LOAD_ENDPOINTS NIMBUS_LOAD_REQUESTS NIMBUS_LOAD_CONCURRENCY NIMBUS_LOAD_MAX_P95_MS

script_dir=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
app_dir=$(CDPATH= cd -- "$script_dir/.." && pwd)
cd "$app_dir"

exec go test ./tests/performance -run TestProviderLoadAndReadinessRecovery -v -count=1
