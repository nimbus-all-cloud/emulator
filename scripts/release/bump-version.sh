#!/usr/bin/env bash
# Bump the Nimbus Emulator release version across every version surface in this repo.
# Usage: bump-version.sh <major|minor|patch|1.2.3>
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${repo_root}"

old="$(tr -d '[:space:]' < VERSION)"

if [[ "${1:-}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  new="${1}"
else
  kind="${1:-patch}"
  new="$(
    node -e '
      const kind = process.argv[1];
      const [M, m, p] = process.argv[2].split(".").map(Number);
      if (kind === "major") process.stdout.write([M + 1, 0, 0].join("."));
      else if (kind === "minor") process.stdout.write([M, m + 1, 0].join("."));
      else process.stdout.write([M, m, p + 1].join("."));
    ' "$kind" "$old"
  )"
fi

if [[ ! "${new}" =~ ^[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?$ ]]; then
  echo "invalid target version: ${new}" >&2
  exit 2
fi

if [[ "${new}" == "${old}" ]]; then
  echo "version already ${old}; nothing to do" >&2
  exit 0
fi

old_re="${old//./\\.}"
replace_all() { perl -pi -e "s{${1}}{${2}}g" "${@:3}"; }

printf '%s\n' "${new}" > VERSION

for pkg in dashboard/package.json package.json; do
  if [[ -f "${pkg}" ]]; then
    perl -pi -e "s/\"version\": \"${old_re}\",/\"version\": \"${new}\",/" "${pkg}"
  fi
done

perl -pi -e "s/var Current = \"${old_re}\"/var Current = \"${new}\"/" pkg/version/version.go
perl -pi -e "s/^  version: \"${old_re}\"$/  version: \"${new}\"/" api/openapi.yaml
perl -pi -e "s/^version: ${old_re}$/version: ${new}/" deploy/helm/nimbus/Chart.yaml
perl -pi -e "s/^appVersion: ${old_re}$/appVersion: ${new}/" deploy/helm/nimbus/Chart.yaml

replace_all "ghcr\.io/nimbus-all-cloud/emulator:${old_re}" "ghcr.io/nimbus-all-cloud/emulator:${new}" \
  compose.yaml deploy/k8s/deployment.yaml deploy/operator/manifests/operator.yaml
replace_all "ghcr\.io/nimbus-all-cloud/operator:${old_re}" "ghcr.io/nimbus-all-cloud/operator:${new}" \
  deploy/operator/manifests/operator.yaml

perl -pi -e "s/\*\*Nimbus ${old_re}\*\*/**Nimbus ${new}**/" README.md

echo "bumped ${old} -> ${new}"
bash scripts/release/verify-version.sh "${new}"
echo "verified all emulator version surfaces agree on ${new}"
