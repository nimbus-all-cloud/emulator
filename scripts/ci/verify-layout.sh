#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${repo_root}"

required=(
  go.mod
  api/openapi.yaml
  cmd/server/main.go
  dashboard/embed.go
  dashboard/package.json
  pkg/logging/logging.go
  scripts/verify-dashboard-default.sh
  scripts/verify-log-levels.sh
  docs/project/repository-layout.md
  deploy/helm/nimbus/Chart.yaml
  deploy/operator/go.mod
  distribution/README.md
)

for path in "${required[@]}"; do
  if [[ ! -f "${path}" ]]; then
    echo "missing canonical emulator repository file: ${path}" >&2
    exit 1
  fi
done

if [[ -e pkg/adminapi/openapi.yaml || -e internal/adminapi/openapi.yaml || -e openapi.yaml ]]; then
  echo "duplicate OpenAPI source detected; edit api/openapi.yaml only" >&2
  exit 1
fi

echo "emulator repository layout matches the canonical ownership contract"
