#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
expected="${1:-$(tr -d '[:space:]' < "${repo_root}/VERSION")}"

if [[ ! "${expected}" =~ ^[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?$ ]]; then
  echo "invalid semantic version: ${expected}" >&2
  exit 2
fi

failures=0
check_exact() {
  local label="$1" actual="$2"
  if [[ "${actual}" != "${expected}" ]]; then
    echo "version mismatch: ${label}=${actual}, expected ${expected}" >&2
    failures=$((failures + 1))
  fi
}
check_contains() {
  local file="$1" needle="$2"
  if ! grep -Fq -- "${needle}" "${repo_root}/${file}"; then
    echo "version mismatch: ${file} does not contain ${needle}" >&2
    failures=$((failures + 1))
  fi
}

check_exact "VERSION" "$(tr -d '[:space:]' < "${repo_root}/VERSION")"
check_exact "dashboard package" "$(node -p "require('${repo_root}/dashboard/package.json').version")"
check_contains "pkg/version/version.go" "var Current = \"${expected}\""
check_contains "api/openapi.yaml" "version: \"${expected}\""
check_contains "deploy/helm/nimbus/Chart.yaml" "version: ${expected}"
check_contains "deploy/helm/nimbus/Chart.yaml" "appVersion: ${expected}"
check_contains "compose.yaml" ":${expected}"
check_contains "Dockerfile" "NIMBUS_DASHBOARD_ENABLED=1"
check_contains "Dockerfile" "NIMBUS_LOG_LEVEL=INFO"

if (( failures > 0 )); then
  exit 1
fi
echo "emulator release version surfaces agree on ${expected}"
