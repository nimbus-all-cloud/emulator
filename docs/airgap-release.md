# Air-gap release operations

This repository-only maintainer runbook covers creation and publication of a
signed Nimbus air-gap bundle. It is intentionally excluded from the public
website. Customer-side verification and installation remain in the
[signed air-gap installation guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/airgap.md).

## Build a release bundle

From a clean committed checkout with Docker Buildx, Helm, Git, and Go 1.27.2+:

```bash
export NIMBUS_VERSION=1.0.1
export NIMBUS_BUNDLE_SIGNING_KEY=/secure/distribution.key
export NIMBUS_LICENSE_FILE=/secure/customer/license.json
export SOURCE_DATE_EPOCH="$(git show -s --format=%ct HEAD)"
distribution/airgap/build.sh
```

The distribution key must not be the license key and must not enter the source
tree or artifact. `SOURCE_DATE_EPOCH`, sorted entries, normalized timestamps,
and modes make identical inputs reproducible. Build output is written
atomically. The builder verifies the customer license against the public key
compiled into that source tree before building images, so an expired,
malformed, or wrong-key license fails early.

For a manually assembled bundle:

```bash
nimbus bundle create --output nimbus-airgap-1.0.1.tar.gz \
  --version 1.0.1 --key /secure/distribution.key \
  --artifact images/nimbus-emulator-linux-amd64.tar=./emulator.tar \
  --artifact charts/nimbus-1.0.1.tgz=./nimbus-1.0.1.tgz
```

Only regular files below `artifacts/` are accepted. Duplicate names, symlinks,
directories, absolute/traversal paths, and missing signing material fail.

## Registry supply chain

Public/private OCI publication is a separate channel. Release automation uses
immutable digest references, Syft package-level SPDX JSON, Cosign image
signatures, and a signed SBOM-reference attestation. The offline bundle's own
SPDX file is a delivery inventory; it does not replace the deeper image package
SBOM. Copies can be included under `artifacts/sbom/` and are then covered by the
bundle checksum signature.

Marketplace readiness assets and publication status live under
`distribution/marketplaces/`; no marketplace listing is claimed until the
external publisher workflow is complete.
