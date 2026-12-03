# Air-gap release assets

`build.sh` produces one customer-specific, deterministic
`nimbus-airgap-v1` archive containing per-platform server/CLI/operator
binaries, emulator/site/operator image archives, the Helm chart, public docs/OpenAPI,
an issued license, offline install assets, an SPDX 2.3 inventory, and
in-toto/SLSA v1 provenance.
`SHA256SUMS` covers all inventory and generated metadata; its Ed25519
signature is the archive trust boundary.

Release-side prerequisites are Docker Buildx, Helm, Git, and Go 1.27.2+.
The customer license is verified against the release source's compiled trust
root before image builds begin.

Build from a clean, committed release checkout:

```bash
export NIMBUS_VERSION=1.0.1
export NIMBUS_BUNDLE_SIGNING_KEY=/secure/release-ed25519.key
export NIMBUS_LICENSE_FILE=/secure/customer/license.json
export SOURCE_DATE_EPOCH="$(git show -s --format=%ct HEAD)"
distribution/airgap/build.sh
```

The signing key must be controlled by release infrastructure and must not be
the license-issuance key. Transfer the bundle and trusted public key through
independent channels. The first `nimbus bundle verify` must use a verifier
obtained through a separately authenticated release path; the CLI inside the
bundle is available only after that trust decision. On the disconnected side:

```bash
export NIMBUS_ADMIN_PASSWORD='choose-a-strong-local-password'
nimbus bundle verify --public-key nimbus-release.pub nimbus-airgap-1.0.1.tar.gz
tar -xzf nimbus-airgap-1.0.1.tar.gz
artifacts/install/install.sh \
  --bundle ../nimbus-airgap-1.0.1.tar.gz \
  --public-key ../nimbus-release.pub \
  --runtime docker
```

The Docker runtime starts the authenticated dashboard/control plane
on port `1704` and the automatic provider SDK proxy on host-loopback port
`1705`. Set `NIMBUS_DASHBOARD_ENABLED=0` only for an emergency headless
rollback. Docker bundle installs honor `NIMBUS_LOG_LEVEL=DEBUG|INFO|WARN|ERROR`
from the installer's environment; Helm installs default to INFO and can be
changed later with `helm upgrade --set logging.level=DEBUG`. Configure AWS CLI
with dummy credentials and use `--endpoint-url http://127.0.0.1:1705`; no
separate Nimbus token or proxy process is required. Keep that SDK port on
loopback because network access to it authorizes provider operations in the
configured workspace.

The emulator image is server-only. Disconnected Terratest execution uses an
external Go and Terraform/OpenTofu runner and additionally requires the
customer's module dependencies and provider packages to be vendored or supplied
through an approved local mirror/cache; those repository-specific artifacts are
not embedded in the Nimbus bundle.

For Kubernetes, first import all matching `linux-<architecture>.tar` image
archives into every target node with that cluster's container runtime (for
example, `kind load image-archive`, `k3s ctr images import`, or
`ctr -n k8s.io images import`). Then run:

```bash
artifacts/install/install.sh \
  --bundle ../nimbus-airgap-1.0.1.tar.gz \
  --public-key ../nimbus-release.pub \
  --runtime helm --namespace nimbus --images-preloaded
```

The explicit `--images-preloaded` acknowledgement prevents a misleading Helm
success followed by `ImagePullBackOff`. The generic installer cannot safely
infer or modify every node runtime. Verification performs no network calls and
extracts nothing. Compose copies its license and deployment files to
`./nimbus-airgap` by default; choose another persistent location with
`--install-dir`. The Docker Compose network is internal,
uses only preloaded images (`pull_policy: never`), and deliberately omits the
Docker socket; Docker-backed service subsets use their documented simulation
fallbacks. Internal IdP, PostgreSQL, SIEM, and OTLP endpoints may be added by
the operator when the enclave permits them.

Both runtimes retain the verified architecture-matched `nimbus-server` and
`nimbus-operator` binaries under `<install-dir>/bin`; Helm also retains the
chart under `<install-dir>/charts`.

The persisted `license.json` is mode `0644` so the emulator's non-root UID can
read a Linux bind mount. It contains signed entitlement metadata, not the
vendor private key or a bearer credential; keep the install directory
operator-controlled to prevent denial-of-service replacement.

The generated bundle SPDX file inventories delivery artifacts. Release
automation should additionally generate package-level image SBOMs with Syft
and publish Cosign image signatures/attestations using
`distribution/release/sign-images.sh`; copies of those files can be included as
additional bundle artifacts.
