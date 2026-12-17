# Nimbus 1.2.1 Release-Readiness Report

**Agent:** Orunassa Agent Swarm v1.20.0
**Date:** 2026-12-17
**Active Gate:** Complete — RR-1 through RR-7 PASS; beta cohort active

## Outcome and task ledger

| Task | Executor | Result |
| :--- | :--- | :--- |
| RR-1 reconcile release truth/docs | Release manager | PASS — `1.2.1` sources aligned |
| RR-2 run verification twice | QA/release engineer | PASS — two full tests and existing CI gates |
| RR-3 live Flagsmith operator E2E | Runtime operator | PASS — off/on/off without restart |
| RR-4 publish pinned artifacts | Release engineer | PASS — executable CLI archives/checksums and signed immutable image |
| RR-5 security triage | Security/release engineer | PASS — source remediated, patched image signed/scanned, residual risk recorded |
| RR-6 distribution decisions | Release/distribution maintainer | PASS — GHCR-only policy, Homebrew tap, signed provider release |
| RR-7 activate beta cohort | Release/beta owner | PASS — runtime journey and public intake forms verified; enrollment open |

## Verification evidence

RR-3 full packaged smoke passed in dashboard off, on, and final off states. Direct SDK-proxy S3 returned HTTP 200 in each state. Logs: `docs/release/rr3-flagsmith-*.log`.

RR-4 initially published CLI archives without executables. RR-6 install testing detected the defect; all four archives were rebuilt from commit `47dffd319ccca0e379a6907286239f63ecdaecc1`, checked for executable content, reuploaded, and checksum-verified. `make verify` passed on the CLI source.

The patched emulator image is `ghcr.io/nimbus-all-cloud/emulator@sha256:53cb1f974133bb6e7e7d259dc4124cd8803cce0ae7d5facd3332c554b3f7ad9a`. Its Cosign signature passed certificate, identity, issuer, and offline transparency-log verification. Source scans report zero findings. The amd64 image retains 3 High and 3 Medium BusyBox findings accepted for the internal beta because upstream amd64 `r34` was unavailable; arm64 `r34` is clean. Rebuild when amd64 `r34` is available. No Critical finding is accepted. See `docs/SECURITY-TRIAGE-1.2.1.md`.

Homebrew formula generation was corrected for archive names, versions, checksum validation, Homebrew style, and staged executable installation. `brew audit --strict`, clean installation, and `brew test` pass. Provider `v0.1.1` workflow run 50098061635 passed and its GPG signature verifies. Registry indexing remains unclaimed pending interactive GitHub verification. Details: `docs/release/rr6-distribution-2026-12-17.md`.

RR-7 pulled the pinned image into a fresh container/volume, passed full runtime smoke, real browser dashboard login, and AWS CLI S3 create/list/delete. After source publication, both public intake URLs returned HTTP 200 and both forms resolved remotely. The documented cohort is active; no external participants have been enrolled yet. Details: `docs/release/rr7-clean-machine-2026-12-17.md`.

## Next step

Enroll approved design partners and record non-sensitive cohort details in the private release record.
