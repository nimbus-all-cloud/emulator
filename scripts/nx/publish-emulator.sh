#!/usr/bin/env bash
# Build, sign, and push the nimbus emulator (and optionally operator) images
# to the configured OCI registry (GHCR by default).
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
version="$(tr -d '[:space:]' < "${repo_root}/VERSION")"
registry="${NIMBUS_REGISTRY:-ghcr.io}"
image_name="${NIMBUS_EMULATOR_IMAGE:-nimbus-all-cloud/emulator}"
image_name="${image_name#${registry}/}"
image="${registry}/${image_name}"
operator_image_name="${NIMBUS_OPERATOR_IMAGE:-nimbus-all-cloud/operator}"
operator_image_name="${operator_image_name#${registry}/}"
operator_image="${registry}/${operator_image_name}"
publish_operator="${NIMBUS_PUBLISH_OPERATOR:-1}"

if ! docker info >/dev/null 2>&1; then
  echo "error: Docker is not running" >&2
  exit 1
fi
if ! docker buildx version >/dev/null 2>&1; then
  echo "error: docker buildx is unavailable" >&2
  exit 1
fi

auth_token="${NIMBUS_ORG_TOKEN:-${GH_TOKEN:-${GITHUB_TOKEN:-}}}"
if [[ -n "${auth_token}" ]]; then
  echo "Logging into ${registry} using provided token..."
  auth_user="${NIMBUS_DOCKER_USER:-${GITHUB_ACTOR:-}}"
  if [[ -z "${auth_user}" ]] && command -v gh >/dev/null 2>&1; then
    auth_user="$(gh api user --jq .login 2>/dev/null || true)"
  fi
  auth_user="${auth_user:-oauth2}"
  echo "${auth_token}" | docker login "${registry}" -u "${auth_user}" --password-stdin >/dev/null 2>&1 || true
fi

extra_args=()
cli_root="${NIMBUS_CLI_ROOT:-${repo_root}/../cli}"
if [[ -d "${cli_root}" && -f "${cli_root}/go.mod" ]]; then
  extra_args+=(--build-context "cli-src=${cli_root}")
fi
if [[ -n "${auth_token}" ]]; then
  export GIT_TOKEN="${auth_token}"
  extra_args+=(--secret "id=git_token,env=GIT_TOKEN")
fi

cd "${repo_root}"

echo "pushing ${image} for linux/amd64,linux/arm64 (version ${version})"
docker buildx build \
  "${extra_args[@]}" \
  --push \
  --platform linux/amd64,linux/arm64 \
  --provenance=true \
  --sbom=true \
  -t "${image}:${version}" \
  -t "${image}:latest" \
  .

digest="$(docker buildx imagetools inspect "${image}:${version}" --format '{{json .Manifest.Digest}}')"
printf '\npublished %s:%s @ %s\n' "${image}" "${version}" "${digest}"

if command -v cosign >/dev/null 2>&1; then
  echo "signing ${image}@${digest} with cosign"
  cosign sign --yes "${image}@${digest}"
fi

if [[ "${publish_operator}" == "1" ]]; then
  echo "pushing ${operator_image} for linux/amd64,linux/arm64 (version ${version})"
  docker buildx build \
    --push \
    --platform linux/amd64,linux/arm64 \
    --provenance=true \
    --sbom=true \
    -t "${operator_image}:${version}" \
    -t "${operator_image}:latest" \
    deploy/operator
  op_digest="$(docker buildx imagetools inspect "${operator_image}:${version}" --format '{{json .Manifest.Digest}}')"
  printf '\npublished %s:%s @ %s\n' "${operator_image}" "${version}" "${op_digest}"
  if command -v cosign >/dev/null 2>&1; then
    cosign sign --yes "${operator_image}@${op_digest}"
  fi
fi
