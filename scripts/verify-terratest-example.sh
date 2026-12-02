#!/bin/sh
# Run the real AWS-provider/Terratest example through the final image.
set -eu

image=${1:-nimbus/emulator:dev}
script_dir=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd)
module_dir="$repo_root/examples/terratest/s3-module"

exec docker run --rm \
  --user "$(id -u):$(id -g)" \
  -v "$module_dir:/workspace" \
  "$image" test --module /workspace --timeout 15m -- go test ./... -v
