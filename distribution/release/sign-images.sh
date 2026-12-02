#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "usage: sign-images.sh IMAGE@sha256:DIGEST [IMAGE@sha256:DIGEST ...]" >&2
  exit 2
fi
: "${COSIGN_KEY:?set COSIGN_KEY to a key file, KMS URI, or env:// reference}"
for command_name in cosign syft; do
  command -v "${command_name}" >/dev/null || { echo "missing required command: ${command_name}" >&2; exit 2; }
done
if command -v sha256sum >/dev/null; then
  hash_command=(sha256sum)
elif command -v shasum >/dev/null; then
  hash_command=(shasum -a 256)
else
  echo "missing SHA-256 utility: install sha256sum or shasum" >&2
  exit 2
fi

output_dir="${NIMBUS_ATTESTATION_OUTPUT:-dist/attestations}"
mkdir -p -- "${output_dir}"
for image in "$@"; do
  [[ "${image}" == *@sha256:* ]] || { echo "immutable digest required: ${image}" >&2; exit 2; }
  safe_name="$(printf '%s' "${image}" | tr '/:@' '---')"
  sbom="${output_dir}/${safe_name}.spdx.json"
  predicate="${output_dir}/${safe_name}.sbom-reference.json"

  syft "${image}" -o "spdx-json=${sbom}"
  sbom_digest="$("${hash_command[@]}" "${sbom}" | awk '{print $1}')"
  printf '{"sbom_path":"%s","sbom_hash":"sha256:%s"}\n' "$(basename -- "${sbom}")" "${sbom_digest}" > "${predicate}"

  cosign sign --yes --key "${COSIGN_KEY}" "${image}"
  cosign attest --yes --key "${COSIGN_KEY}" --type custom --predicate "${predicate}" "${image}"
done

echo "signed images and wrote SBOM references under ${output_dir}"
