#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "usage: install.sh --bundle FILE --public-key FILE [--runtime docker|helm] [--namespace NAME] [--install-dir DIR] [--images-preloaded]" >&2
  exit 2
}

bundle=""
public_key=""
runtime="docker"
namespace="nimbus"
install_dir="${PWD}/nimbus-airgap"
images_preloaded="0"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --bundle) bundle="${2:-}"; shift 2 ;;
    --public-key) public_key="${2:-}"; shift 2 ;;
    --runtime) runtime="${2:-}"; shift 2 ;;
    --namespace) namespace="${2:-}"; shift 2 ;;
    --install-dir) install_dir="${2:-}"; shift 2 ;;
    --images-preloaded) images_preloaded="1"; shift ;;
    *) usage ;;
  esac
done
[[ -n "${bundle}" && -n "${public_key}" && -n "${install_dir}" ]] || usage
command -v nimbus >/dev/null || { echo "the trusted nimbus verifier CLI is required" >&2; exit 2; }
for command_name in tar install; do
  command -v "${command_name}" >/dev/null || { echo "missing required command: ${command_name}" >&2; exit 2; }
done
nimbus bundle verify --public-key "${public_key}" "${bundle}"

bundle_abs="$(cd -- "$(dirname -- "${bundle}")" && pwd)/$(basename -- "${bundle}")"
extract_dir="$(mktemp -d "${TMPDIR:-/tmp}/nimbus-install.XXXXXX")"
trap 'rm -rf -- "${extract_dir}"' EXIT
tar -xzf "${bundle_abs}" -C "${extract_dir}"

case "$(uname -m)" in
  x86_64|amd64) architecture="amd64" ;;
  arm64|aarch64) architecture="arm64" ;;
  *) echo "unsupported host architecture: $(uname -m)" >&2; exit 1 ;;
esac
image_archives=(
  "${extract_dir}/artifacts/images/nimbus-emulator-linux-${architecture}.tar"
  "${extract_dir}/artifacts/images/nimbus-site-linux-${architecture}.tar"
  "${extract_dir}/artifacts/images/nimbus-operator-linux-${architecture}.tar"
)
for archive in "${image_archives[@]}"; do
  [[ -f "${archive}" ]] || { echo "bundle is missing $(basename -- "${archive}")" >&2; exit 1; }
done

version="$(nimbus bundle verify --public-key "${public_key}" "${bundle}" | sed -n 's/.* version=\([^ ]*\).*/\1/p')"
license_file="${extract_dir}/artifacts/licenses/license.json"
[[ -n "${version}" ]] || { echo "verified bundle did not report a Nimbus version" >&2; exit 1; }
[[ -f "${license_file}" ]] || { echo "bundle has no issued license" >&2; exit 1; }
case "${runtime}" in
  docker) ;;
  helm)
    if [[ "${images_preloaded}" != "1" ]]; then
      echo "Helm air-gap installation requires all bundled image archives to be imported into every target node." >&2
      echo "Import ${extract_dir}/artifacts/images/*linux-${architecture}.tar with the cluster runtime, then rerun with --images-preloaded." >&2
      exit 2
    fi
    ;;
  *) usage ;;
esac

mkdir -p -- "${install_dir}/bin"
for binary_name in nimbus-server nimbus nimbus-operator; do
  binary="${extract_dir}/artifacts/bin/${binary_name}-linux-${architecture}"
  [[ -f "${binary}" ]] || { echo "bundle is missing $(basename -- "${binary}")" >&2; exit 1; }
  install -m 0755 -- "${binary}" "${install_dir}/bin/${binary_name}"
done
# The signed license contains entitlements, not a private key or bearer
# secret. 0644 lets the image's non-root UID read a Linux bind mount.
install -m 0644 -- "${license_file}" "${install_dir}/license.json"
install -m 0644 -- "${extract_dir}/artifacts/install/README.md" "${install_dir}/README.md"
install_dir_abs="$(cd -- "${install_dir}" && pwd)"

case "${runtime}" in
  docker)
    command -v docker >/dev/null || { echo "docker is required" >&2; exit 2; }
    for archive in "${image_archives[@]}"; do
      docker load --input "${archive}"
    done
    install -m 0644 -- "${extract_dir}/artifacts/install/docker-compose.yml" "${install_dir}/docker-compose.yml"
    export NIMBUS_VERSION="${version}" NIMBUS_LICENSE_FILE="${install_dir_abs}/license.json"
    docker compose -f "${install_dir_abs}/docker-compose.yml" up -d
    ;;
  helm)
    command -v helm >/dev/null || { echo "helm is required" >&2; exit 2; }
    command -v kubectl >/dev/null || { echo "kubectl is required" >&2; exit 2; }
    chart="$(find "${extract_dir}/artifacts/charts" -maxdepth 1 -type f -name '*.tgz' -print -quit)"
    [[ -n "${chart}" ]] || { echo "bundle has no Helm chart" >&2; exit 1; }
    mkdir -p -- "${install_dir_abs}/charts"
    install -m 0644 -- "${chart}" "${install_dir_abs}/charts/$(basename -- "${chart}")"
    kubectl create namespace "${namespace}" --dry-run=client -o yaml | kubectl apply -f -
    kubectl -n "${namespace}" create secret generic nimbus-license --from-file=license.json="${license_file}" \
      --dry-run=client -o yaml | kubectl apply -f -
    helm upgrade --install nimbus "${chart}" --namespace "${namespace}" \
      --set image.tag="${version}" --set image.pullPolicy=Never \
      --set license.existingSecret=nimbus-license --set license.enforcement=enforce \
      --set airgap.enabled=true
    ;;
esac

echo "Nimbus ${version} installed from a verified bundle (${runtime})"
echo "Verified standalone binaries are available under ${install_dir_abs}/bin"
