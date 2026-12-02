#!/bin/sh

# Run focused Nimbus Go tests with the release toolchain, without requiring a
# compatible Go installation on the host. Named caches keep repeated local
# runs fast. Pass normal `go test` package/flag arguments to this script.

set -eu

script_dir=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
app_dir=$(CDPATH= cd -- "$script_dir/.." && pwd)
host_uid=$(id -u)
host_gid=$(id -g)
cache_root=${NIMBUS_GO_TEST_CACHE:-${TMPDIR:-/tmp}/nimbus-go-test-cache-$host_uid}
mkdir -p "$cache_root/mod" "$cache_root/build"

exec docker run --rm \
  --add-host=host.docker.internal:host-gateway \
  --user "$host_uid:$host_gid" \
  -v "$app_dir:/workspace" \
  -v "$cache_root/mod:/cache/go-mod" \
  -v "$cache_root/build:/cache/go-build" \
  -w /workspace \
  -e GOMODCACHE=/cache/go-mod \
  -e GOCACHE=/cache/go-build \
  -e NIMBUS_LOAD_ENDPOINTS \
  -e NIMBUS_LOAD_REQUESTS \
  -e NIMBUS_LOAD_CONCURRENCY \
  -e NIMBUS_LOAD_MAX_P95_MS \
  -e NIMBUS_RELEASE_HARDENING \
  -e NIMBUS_TEST_POSTGRES_MIGRATION_URL \
  -e NIMBUS_TEST_POSTGRES_CONCURRENT_URL \
  -e NIMBUS_TEST_POSTGRES_PROVIDER_MIGRATION_URL \
  -e NIMBUS_TEST_POSTGRES_APP_URL \
  -e NIMBUS_TEST_POSTGRES_AUTH_URL \
  -e NIMBUS_TEST_POSTGRES_CHAOS_URL \
  -e NIMBUS_TEST_POSTGRES_GOVERNANCE_URL \
  -e NIMBUS_TEST_POSTGRES_FIDELITY_URL \
  golang:1.27-bookworm go test "$@"
