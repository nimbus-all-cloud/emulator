# SPEC-DISTRIBUTION — Nimbus 1.0 commercial and offline delivery

This file is the implementation contract for roadmap order item 4. It extends
`docs/project/specs/core.md` and the Phase 1/2 specs. Backward compatibility is mandatory:
provider emulation, existing data, and default Community startup cannot depend
on a license server or internet access.

## 1. License policy

### Modes

`NIMBUS_LICENSE_ENFORCEMENT=off|warn|enforce`; empty is `off`.

- `off`: current open behavior; status still reports entitlement drift.
- `warn`: allow requests and return `Warning`,
  `X-Nimbus-License-State`, and `X-Nimbus-License-Warning` on drift.
- `enforce`: reject unentitled commercial mutations with HTTP 402 and a
  stable JSON code. Provider APIs and Community control-plane routes are not
  gated.
- An unrecognized explicit mode is a startup error. Silently weakening an
  requested gate is forbidden.

### Signed payload v2

The existing Ed25519 envelope remains. Payload v2 adds optional fields after
the legacy fields so v1 canonical signatures still verify:

```json
{
  "tier": "enterprise",
  "subject": "Acme Corp",
  "expires_at": "2027-08-30T00:00:00Z",
  "max_workspaces": 50,
  "version": 2,
  "license_id": "lic_...",
  "issued_at": "2026-08-30T00:00:00Z",
  "offline_grace_days": 14,
  "features": []
}
```

`offline_grace_days` is signed and limited to 0–30. Empty `features` uses the
tier defaults; a non-empty list replaces them for vendor-issued add-ons.
`max_workspaces` counts named workspaces and excludes the built-in `default`;
zero is unlimited for an otherwise entitled license.

### Entitlements

- Community: all AWS/Azure/GCP emulation, dashboard/core admin API, default
  workspace, Terraform, cost, public conformance/Terratest/CLI evidence.
- Team defaults: named workspaces, state pods, chaos/clock, sessions/previews,
  and request analytics.
- Enterprise defaults: all Team features plus identity/directory lifecycle,
  governance, fidelity/replication, HA, operator, and air-gap delivery.

Enforcement is at one admin/extension middleware boundary. Reads of the
built-in workspace remain Community. DELETE is always permitted as a cleanup
escape hatch. An authentic license in grace retains its entitlements and
emits a warning. After grace, entitled GET/HEAD/OPTIONS and all DELETE requests
remain available, but paid POST/PUT/PATCH mutations stop. Expiry must never
delete, corrupt, encrypt, or make customer state/export inaccessible.

`GET /api/v1/license` returns tier/subject/ID, timestamps, grace, cap,
effective features, configured/valid/state/read-only fields, and enforcement
mode. Invalid-file errors are sanitized; no filesystem path or signature is
returned.

## 2. Signed air-gap bundle

Format: deterministic tar-gzip `nimbus-airgap-v1`.

Required metadata:

- `manifest.json`: version, platforms, immutable image references, artifact
  paths/kinds/media types/sizes/SHA-256 and SPDX SHA-1 inventory hashes;
- `sbom.spdx.json`: SPDX 2.3 delivery-artifact inventory;
- `provenance.intoto.json`: in-toto Statement v1 with SLSA Provenance v1
  predicate and artifact subjects;
- `SHA256SUMS`: every artifact plus all three generated documents;
- `SHA256SUMS.sig`: base64 Ed25519 signature over exact checksum bytes;
- `BUNDLE-PUBLIC-KEY`: informative key + key ID. It is never its own trust
  root; verification uses the independently supplied or compiled key.

All customer inputs live below `artifacts/`. Creation rejects non-regular
files, duplicate/traversal paths, missing keys, and unstable timestamps.
Entries are sorted with normalized modes/timestamps; `SOURCE_DATE_EPOCH`
provides reproducible release time. Verification streams artifacts, extracts
nothing, performs no network calls, rejects non-regular/duplicate/unlisted
entries, verifies the independent trust root/signature, then verifies every
checksum and manifest size/hash.

The bundle build contains per-platform standalone server/CLI/operator
binaries, emulator and public-site image archives, Helm chart, docs/OpenAPI,
issued license, installer/Compose assets, support schedule, SBOM, and
provenance. Executable modes are normalized and verified. Distribution and
license keys must be separate and held outside the repository. Registry
releases additionally use
immutable digest references, Cosign signatures and package-level image SBOM
reference attestations; offline archive identity is its signed artifact hash.
The offline bundle signature covers copied SBOM/provenance artifacts.

## 3. Deployment behavior

- Helm values expose `license.enforcement` and `airgap.enabled`. Air-gap mode
  requires an existing license Secret, uses `imagePullPolicy: Never`, sets
  `NIMBUS_OFFLINE=1`, and enables enforcement.
- Offline Compose uses preloaded images with `pull_policy: never`, an internal
  Docker network, no Docker socket, persistent SQLite, mounted license, and
  separately published site/control-plane ports. It enables the embedded
  operational dashboard by default and permits an explicit recovery
  `NIMBUS_DASHBOARD_ENABLED=0` override. Its installer copies the Compose file
  and license into a persistent install directory before starting the
  deployment; it never leaves a bind mount pointing into temporary extraction
  state.
- Kubernetes installation requires the matching bundled image archives to be
  imported into every target node before Helm is invoked with
  `imagePullPolicy: Never`. The installer requires an explicit
  `--images-preloaded` acknowledgement because node-runtime import is
  cluster-specific.
- Initial bundle verification requires a trusted Nimbus verifier obtained
  through an independently authenticated channel. The standalone CLI inside
  the archive is useful after verification and for later operations, but an
  archive cannot establish trust in its own verifier.
- `NIMBUS_OFFLINE=1` is an operational declaration, not a general network
  sandbox. The supplied Compose network provides the no-egress boundary;
  Kubernetes operators must apply their own NetworkPolicy. Internal IdP,
  PostgreSQL, SIEM, and OTLP endpoints remain valid enclave dependencies.
- GovCloud and China partition behavior is the same signed runtime already
  covered by multi-region tests; no public endpoint is required.

## 4. Commercial channel truthfulness

Repository marketplace assets are readiness checklists only. No README/site
may claim a listing, private offer, support coverage, credit, or response SLA
until external publisher/legal/operations work is complete. The support/SLA
schedule is a template and binds only through an incorporated Order Form.

## 5. Acceptance gate

- Legacy v1 license signature verifies; v2 issue/verify and validation pass.
- Off/warn/enforce, tier overrides, signed grace, post-grace read-only,
  cleanup, invalid file, and named-workspace cap tests pass.
- Bundle round-trip, deterministic bytes, wrong trust root, corruption,
  traversal/non-regular input, CLI, schema/metadata tests pass.
- Full Go test/build/vet, dashboard/site test/build, canonical OpenAPI validation, Helm
  lint/render (standard and air-gap), shell syntax, SQLite/PostgreSQL, and
  packaged runtime smoke remain green before “delivered” is recorded.
