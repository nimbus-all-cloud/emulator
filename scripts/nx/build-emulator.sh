#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mode="${1:-local}"
version="$(tr -d '[:space:]' < "${repo_root}/VERSION")"

cd "${repo_root}"
case "${mode}" in
  local)
    docker build -t "nimbus/emulator:${version}" .
    docker tag "nimbus/emulator:${version}" "nimbus/emulator:dev"
    ;;
  multi)
    docker buildx build --platform linux/amd64,linux/arm64 \
      --provenance=true -t "nimbus/emulator:${version}" -t "nimbus/emulator:latest" .
    ;;
  *)
    echo "usage: $0 [local|multi]" >&2
    exit 2
    ;;
esac
