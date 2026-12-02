#!/usr/bin/env bash
# Assert the bubblewrap marketplace validation sandbox can create its
# namespaces inside the candidate image under the shipped seccomp profile,
# running as the unprivileged runtime user.
set -euo pipefail

image=${1:?usage: verify-marketplace-sandbox.sh <image>}
root=$(cd "$(dirname "$0")/.." && pwd)

docker run --rm \
  --security-opt "seccomp=${root}/seccomp/nimbus.json" \
  --user 10001:10001 \
  --entrypoint /usr/bin/bwrap \
  "${image}" --unshare-user --unshare-pid --ro-bind / / /bin/true

docker run --rm --entrypoint /usr/bin/git "${image}" --version

echo "marketplace sandbox namespace probe and Git toolchain passed for ${image}"
