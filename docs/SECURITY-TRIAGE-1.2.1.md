# Nimbus 1.2.1 security triage

**Date:** 2026-12-17
**Scope:** Release-readiness RR-5
**Candidate source:** `790678311d3d3038e1bb3372216eafd946574b31` plus the recorded release-readiness working-tree changes

## Historical backlog disposition

`docs/open-items.md` recorded 157 alerts (9 Critical, 59 High, 73 Moderate,
16 Low) for the archived `nimbus-emulator/nimbus` repository. GitHub reports
that Dependabot alerts are unavailable for archived repositories. Dependabot
is disabled on the current `nimbus-all-cloud/emulator` repository. Individual
historical alert records cannot be retrieved through either API, so they are
superseded as a current-candidate checklist by the fresh dependency and image
scans below. No historical alert is represented as individually dismissed or
accepted.

## Fresh findings and remediation

| Surface | Initial result | Disposition | Regression evidence |
| :--- | :--- | :--- | :--- |
| Dashboard npm dependencies | 0 findings | No action required | `npm audit` reports 0 at every severity |
| Main Go module | 3 High, 1 Medium, 1 Unknown | Updated `golang.org/x/net` to `v0.64.0`, `golang.org/x/crypto` to `v0.60.0`, and transitive modules | Focused auth/AWS/Azure/app tests and full `make test` pass |
| Terratest S3 example | 2 High, 3 Medium, 1 Unknown | Updated `klauspost/compress` to `v1.20.2`, `ulikunitz/xz` to `v0.5.15`, `x/crypto`, and transitive modules | Example test package compiles with `go test -run '^$' ./...` |
| Operator Go module | 0 findings | No action required | Fresh Trivy filesystem scan |
| Published emulator OS packages | 3 High, 3 Medium BusyBox findings | Rebuild runtime stage without stale cache so `apk upgrade --no-cache` installs fixed packages | Post-build Trivy image scan recorded separately |

The patched filesystem rescan reports zero vulnerabilities for every scanned
Go and npm module. Evidence is retained in `docs/release/rr5-trivy-fs-patched-2026-12-17.txt`
and `docs/release/rr5-npm-audit-2026-12-17.json`; initial evidence and image
rescan evidence use the same directory.

The replacement multi-architecture image is published as
`ghcr.io/nimbus-all-cloud/emulator@sha256:53cb1f974133bb6e7e7d259dc4124cd8803cce0ae7d5facd3332c554b3f7ad9a`.
Its arm64 runtime contains BusyBox `1.37.0-r34` and is clean. Alpine's amd64
repository supplied `1.37.0-r32`; that architecture retains CVE-2026-38754
(three High package findings) and CVE-2026-38753 (three Medium). The High risk
is explicitly accepted for the internal beta on 2026-12-17 because the fixed
upstream package is not yet available for amd64 and these local denial-of-service
issues do not create a remote code-execution path. Rebuild when amd64 `r34` is
published. No Critical finding is accepted.

The immutable image was keyless-signed after the package update. Cosign
verification passed with certificate identity `rdgacarvalho@gmail.com`, issuer
`https://accounts.google.com`, and offline transparency-log inclusion proof.
Evidence: `docs/release/rr5-cosign-retry-2026-12-17.log` and
`docs/release/rr5-cosign-verify-2026-12-17.json`.
