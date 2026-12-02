#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
image="${1:-nimbus/emulator:dev}"

command -v jq >/dev/null 2>&1 || { echo "error: jq is required" >&2; exit 1; }
command -v curl >/dev/null 2>&1 || { echo "error: curl is required" >&2; exit 1; }

cd "${repo_root}"
bash scripts/verify-dashboard-default.sh "${image}"
bash scripts/verify-log-levels.sh "${image}"
bash scripts/verify-test-runner.sh "${image}"
bash scripts/verify-terratest-example.sh "${image}"

container_name="nimbus-runtime-smoke-$$"
admin_password="runtime-smoke-${RANDOM}"
cleanup() { docker container rm -f "${container_name}" >/dev/null 2>&1 || true; }
trap cleanup EXIT HUP INT TERM

docker run --name "${container_name}" --rm -d -p 127.0.0.1::1704 -e NIMBUS_ADMIN_PASSWORD="${admin_password}" "${image}" >/dev/null
mapping="$(docker port "${container_name}" 1704/tcp)"
endpoint="http://${mapping}"

for _ in $(seq 1 60); do
  if curl -fsS "${endpoint}/api/v1/health" >/dev/null 2>&1; then
    NIMBUS_SMOKE_ENDPOINT="${endpoint}" NIMBUS_SMOKE_ADMIN_PASSWORD="${admin_password}" \
      bash scripts/verify-runtime-smoke.sh
    exit 0
  fi
  sleep 0.5
done
docker logs "${container_name}" >&2 || true
echo "runtime smoke: Nimbus did not become healthy" >&2
exit 1
