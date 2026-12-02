#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd -- "${script_dir}/../.." && pwd)"
app_root="${repo_root}"
cli_root="${NIMBUS_CLI_ROOT:-${repo_root}/../cli}"
site_root="${NIMBUS_SITE_ROOT:-${repo_root}/../site}"
operator_root="${repo_root}/deploy/operator"
version="${NIMBUS_VERSION:-$(tr -d '[:space:]' < "${app_root}/VERSION")}"
output="${NIMBUS_AIRGAP_OUTPUT:-${repo_root}/dist/nimbus-airgap-${version}.tar.gz}"
platforms="${NIMBUS_PLATFORMS:-linux/amd64,linux/arm64}"
signing_key="${NIMBUS_BUNDLE_SIGNING_KEY:-}"
license_file="${NIMBUS_LICENSE_FILE:-}"

if [[ -z "${signing_key}" || -z "${license_file}" ]]; then
  echo "NIMBUS_BUNDLE_SIGNING_KEY and NIMBUS_LICENSE_FILE are required" >&2
  exit 2
fi
if [[ ! -f "${license_file}" ]]; then
  echo "license file does not exist: ${license_file}" >&2
  exit 2
fi
for source_file in "${app_root}/go.mod" "${app_root}/Dockerfile" "${cli_root}/go.mod" "${site_root}/package.json" "${site_root}/Dockerfile" "${operator_root}/go.mod"; do
  if [[ ! -f "${source_file}" ]]; then
    echo "required source is missing: ${source_file} (set NIMBUS_CLI_ROOT / NIMBUS_SITE_ROOT or clone sibling repos)" >&2
    exit 2
  fi
done
for command_name in docker helm git go; do
  command -v "${command_name}" >/dev/null || { echo "missing required command: ${command_name}" >&2; exit 2; }
done
(cd "${cli_root}" && GOPRIVATE=github.com/nimbus-all-cloud/* go run ./cmd/nimbus license verify "${license_file}")

work_dir="$(mktemp -d "${TMPDIR:-/tmp}/nimbus-airgap.XXXXXX")"
trap 'rm -rf -- "${work_dir}"' EXIT
mkdir -p -- "$(dirname -- "${output}")" "${work_dir}/bin" "${work_dir}/images" "${work_dir}/charts" "${work_dir}/docs"

artifact_args=()
image_args=()
IFS=',' read -r -a platform_list <<< "${platforms}"
for platform in "${platform_list[@]}"; do
  platform="${platform//[[:space:]]/}"
  case "${platform}" in
    linux/amd64|linux/arm64) ;;
    *) echo "unsupported air-gap platform: ${platform} (want linux/amd64 or linux/arm64)" >&2; exit 2 ;;
  esac
  goos="${platform%/*}"
  goarch="${platform#*/}"
  platform_suffix="${platform//\//-}"
  emulator_archive="${work_dir}/images/nimbus-emulator-${platform_suffix}.tar"
  site_archive="${work_dir}/images/nimbus-site-${platform_suffix}.tar"
  operator_archive="${work_dir}/images/nimbus-operator-${platform_suffix}.tar"

  docker buildx build --build-context "cli-src=${cli_root}" --platform "${platform}" --tag "nimbus/emulator:${version}" \
    --output "type=docker,dest=${emulator_archive}" "${app_root}"
  docker buildx build --platform "${platform}" --tag "nimbus/site:${version}" \
    --output "type=docker,dest=${site_archive}" "${site_root}"
  docker buildx build --platform "${platform}" --tag "nimbus/operator:${version}" \
    --output "type=docker,dest=${operator_archive}" "${operator_root}"

  server_binary="${work_dir}/bin/nimbus-server-${platform_suffix}"
  (cd "${app_root}" && CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -ldflags="-s -w -X github.com/nimbus-all-cloud/emulator/pkg/version.Current=${version}" \
    -o "${server_binary}" ./cmd/server)
  artifact_args+=(--artifact "bin/$(basename -- "${server_binary}")=${server_binary}")

  cli_binary="${work_dir}/bin/nimbus-${platform_suffix}"
  (cd "${cli_root}" && GOPRIVATE=github.com/nimbus-all-cloud/* CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -ldflags="-s -w -X github.com/nimbus-all-cloud/emulator/pkg/version.Current=${version}" \
    -o "${cli_binary}" ./cmd/nimbus)
  artifact_args+=(--artifact "bin/$(basename -- "${cli_binary}")=${cli_binary}")

  operator_binary="${work_dir}/bin/nimbus-operator-${platform_suffix}"
  (cd "${operator_root}" && CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -ldflags="-s -w" -o "${operator_binary}" ./cmd/nimbus-operator)
  artifact_args+=(--artifact "bin/$(basename -- "${operator_binary}")=${operator_binary}")

  artifact_args+=(--artifact "images/$(basename -- "${emulator_archive}")=${emulator_archive}")
  artifact_args+=(--artifact "images/$(basename -- "${site_archive}")=${site_archive}")
  artifact_args+=(--artifact "images/$(basename -- "${operator_archive}")=${operator_archive}")
  image_args+=(--image "nimbus/emulator:${version}[${platform}]")
  image_args+=(--image "nimbus/site:${version}[${platform}]")
  image_args+=(--image "nimbus/operator:${version}[${platform}]")
done

helm package "${repo_root}/deploy/helm/nimbus" --destination "${work_dir}/charts" \
  --version "${version}" --app-version "${version}" >/dev/null
chart_file="$(find "${work_dir}/charts" -maxdepth 1 -type f -name '*.tgz' -print -quit)"

if git -C "${site_root}" rev-parse --verify HEAD:docs >/dev/null 2>&1; then
  git -C "${site_root}" archive --format=tar.gz --prefix=nimbus-docs/ --output="${work_dir}/docs/nimbus-docs-${version}.tar.gz" HEAD:docs
else
  git -C "${repo_root}" archive --format=tar.gz --prefix=nimbus-docs/ --output="${work_dir}/docs/nimbus-docs-${version}.tar.gz" HEAD:docs
fi

artifact_args+=(--artifact "charts/$(basename -- "${chart_file}")=${chart_file}")
artifact_args+=(--artifact "docs/nimbus-docs-${version}.tar.gz=${work_dir}/docs/nimbus-docs-${version}.tar.gz")
artifact_args+=(--artifact "licenses/license.json=${license_file}")
artifact_args+=(--artifact "install/install.sh=${script_dir}/install.sh")
artifact_args+=(--artifact "install/docker-compose.yml=${script_dir}/compose.yaml")
artifact_args+=(--artifact "install/README.md=${script_dir}/README.md")
artifact_args+=(--artifact "install/openapi.yaml=${app_root}/api/openapi.yaml")
artifact_args+=(--artifact "install/SUPPORT-SLA.md=${repo_root}/distribution/commercial/SUPPORT-SLA.md")

source_date_epoch="${SOURCE_DATE_EPOCH:-$(git -C "${repo_root}" show -s --format=%ct HEAD)}"
export SOURCE_DATE_EPOCH="${source_date_epoch}"

(cd "${cli_root}" && GOPRIVATE=github.com/nimbus-all-cloud/* go run ./cmd/nimbus bundle create --output "${output}" --version "${version}" \
  --key "${signing_key}" --platforms "${platforms}" "${image_args[@]}" "${artifact_args[@]}")

echo "created signed offline bundle: ${output}"
echo "verify it against the independently distributed release public key before transfer"
