#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mode="${1:-local}"
version="$(tr -d '[:space:]' < "${repo_root}/VERSION")"

extra_args=()
if [[ -d "${repo_root}/../cli" ]]; then
  extra_args+=(--build-context "cli-src=${repo_root}/../cli")
fi
if [[ -n "${NIMBUS_ORG_TOKEN:-${GH_TOKEN:-}}" ]]; then
  TOKEN="${NIMBUS_ORG_TOKEN:-${GH_TOKEN}}"
  export GIT_TOKEN="${TOKEN}"
  extra_args+=(--secret "id=git_token,env=GIT_TOKEN")
fi

cd "${repo_root}"
case "${mode}" in
  local)
    docker build "${extra_args[@]}" -t "nimbus/emulator:${version}" .
    docker tag "nimbus/emulator:${version}" "nimbus/emulator:dev"
    ;;
  multi)
    docker buildx build "${extra_args[@]}" --platform linux/amd64,linux/arm64 \
      --provenance=true -t "nimbus/emulator:${version}" -t "nimbus/emulator:latest" .
    ;;
  *)
    echo "usage: $0 [local|multi]" >&2
    exit 2
    ;;
esac
