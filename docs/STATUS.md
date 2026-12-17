# Nimbus Project Status & Execution Milestone Ledger

**Agent:** Orunassa Agent Swarm v1.20.0
**Date:** 2026-12-17
**Target Release:** `1.2.1`
**Release State:** Internal validation; no active cohort enrollment
**Active Gate:** RR-7 BLOCKED — both public issue intake forms return 404

## Release-readiness ledger

| Item | Status |
| :--- | :--- |
| RR-1 release truth/docs | PASS |
| RR-2 full verification twice and CI gates | PASS |
| RR-3 live Flagsmith off/on/off E2E | PASS — packaged smoke and SDK proxy passed in every state |
| RR-4 pinned release artifacts | PASS — corrected executable CLI archives and signed emulator digest verified |
| RR-5 security triage | PASS — patched source scans clean; image signed and verified; residual amd64 BusyBox High/Medium risk accepted for internal beta |
| RR-6 distribution decisions | PASS — GHCR-only; working Homebrew tap; signed provider mirror release |
| RR-7 beta activation | BLOCKED — clean runtime, browser login, and S3 lifecycle passed; intake forms unavailable publicly |

## Current artifacts and distribution

- Emulator: `ghcr.io/nimbus-all-cloud/emulator@sha256:53cb1f974133bb6e7e7d259dc4124cd8803cce0ae7d5facd3332c554b3f7ad9a`; keyless Cosign signature verified.
- CLI: <https://github.com/nimbus-all-cloud/cli/releases/tag/v1.2.1>. All four corrected archives contain executables and pass checksum verification.
- Homebrew: `brew install nimbus-all-cloud/tap/nimbus`; audit, install, and test pass.
- Provider: <https://github.com/nimbus-all-cloud/terraform-provider-nimbus/releases/tag/v0.1.1>; GPG signature verified. Registry indexing is not claimed pending interactive authorization.
- Container policy: GHCR-only. See `docs/distribution.md`.

## RR-7 evidence and blocker

Fresh pinned-image startup, full packaged-runtime smoke, real browser dashboard login, and AWS CLI S3 create/list/delete all passed. Evidence is in `docs/release/rr7-clean-machine-2026-12-17.md` and `rr7-clean-runtime-2026-12-17.log`.

The Beta Feedback and Compatibility Report URLs return HTTP 404 without authentication. Their YAML forms are present in this working tree but absent from the remote default branch. Publishing source changes requires the user's approval; no external participants were enrolled.

## Next action

Approve and publish the source changes containing the two issue forms, rerun both unauthenticated intake checks, then mark RR-7 complete and enable the documented 5–10 participant cohort.
