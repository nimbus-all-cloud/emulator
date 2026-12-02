# Distribution and release entry points

Packaging consumes the live applications and deployment assets in this
monorepo. It does not maintain copies of emulator, dashboard, site, operator,
or documentation source.

## Published images

| Image | Build context | Contents |
|-------|---------------|----------|
| `ghcr.io/nimbus-emulator/emulator:<version>` | `apps/emulator/` | Gateway, embedded dashboard, CLI, SDK proxy, and module test runner |
| `ghcr.io/nimbus-emulator/site:<version>` | `apps/site/` | Static landing page and curated user guides |
| `ghcr.io/nimbus-emulator/operator:<version>` | `deploy/operator/` | Namespace-scoped Kubernetes controller |

Local builds:

```bash
docker build --target test -t nimbus/emulator:tests apps/emulator
docker build -t ghcr.io/nimbus-emulator/emulator:1.1.0 apps/emulator
docker build -t ghcr.io/nimbus-emulator/site:1.1.0 apps/site
docker build -t ghcr.io/nimbus-emulator/operator:1.1.0 deploy/operator
```

The protected GitHub release workflow builds multi-architecture images,
publishes immutable digests, creates SPDX SBOMs, signs digests keylessly with
Cosign, and attaches the release evidence. Tag-only inputs are never signed.

For a manual already-published digest:

```bash
export COSIGN_KEY=awskms://...
distribution/release/sign-images.sh \
  ghcr.io/nimbus-emulator/emulator@sha256:... \
  ghcr.io/nimbus-emulator/site@sha256:... \
  ghcr.io/nimbus-emulator/operator@sha256:...
```

Release credentials and signing private keys belong in protected build
infrastructure, never in this repository.

## Signed offline delivery

`airgap/build.sh` builds per-platform server/CLI/operator binaries, the three
image archives, Helm chart, public documentation, OpenAPI contract, issued
license, installer, SPDX inventory, provenance, SHA-256 manifest, and Ed25519
signature into one deterministic bundle.

Required inputs:

```bash
export NIMBUS_BUNDLE_SIGNING_KEY=/secure/nimbus-release-private.key
export NIMBUS_LICENSE_FILE=/secure/customer-license.json
distribution/airgap/build.sh
```

Verify without extracting:

```bash
nimbus bundle verify --public-key nimbus-release.pub \
  dist/nimbus-airgap-1.0.1.tar.gz
```

See [`airgap/README.md`](airgap/README.md) and the public
[air-gap guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/airgap.md). License and distribution signing
keys are intentionally separate trust roots.

## Commercial channel assets

- `commercial/`: support intake and non-binding SLA schedule templates;
- `marketplaces/`: technical-readiness checklist and machine-readable channel
  status;
- `release/`: digest-only signing helpers.

These assets do not claim an active marketplace listing, private offer, 24×7
coverage, or contractual response time. External publisher, legal, and
operations approvals remain required before those claims change.
