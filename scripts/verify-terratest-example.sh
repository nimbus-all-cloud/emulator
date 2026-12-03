#!/bin/sh
# Run the real AWS-provider/Terratest example against the final server image.
set -eu

image=${1:-nimbus/emulator:dev}
script_dir=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd)
module_dir="$repo_root/examples/terratest/s3-module"
container_name="nimbus-terratest-$$"

command -v go >/dev/null 2>&1 || { echo "error: go is required" >&2; exit 1; }
command -v curl >/dev/null 2>&1 || { echo "error: curl is required" >&2; exit 1; }

cleanup() { docker container rm -f "$container_name" >/dev/null 2>&1 || true; }
trap cleanup EXIT HUP INT TERM

docker run --name "$container_name" --rm -d \
  -p 127.0.0.1::1704 \
  -e NIMBUS_AUTH=0 \
  -e NIMBUS_PROXY_ENABLED=0 \
  "$image" >/dev/null

mapping=$(docker port "$container_name" 1704/tcp)
endpoint="http://$mapping"
attempt=1
while [ "$attempt" -le 60 ]; do
  if curl -fsS "$endpoint/api/v1/health" >/dev/null 2>&1; then
    break
  fi
  sleep 0.5
  attempt=$((attempt + 1))
done
curl -fsS "$endpoint/api/v1/health" >/dev/null

cd "$module_dir"
AWS_ENDPOINT_URL="$endpoint/aws" \
AWS_REGION=us-east-1 \
AWS_DEFAULT_REGION=us-east-1 \
AWS_ACCESS_KEY_ID=test \
AWS_SECRET_ACCESS_KEY=test \
AWS_EC2_METADATA_DISABLED=true \
TF_IN_AUTOMATION=1 \
  go test -count=1 -v ./...
