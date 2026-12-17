# Release-readiness traceability

**Date:** 2026-12-17
**Source:** `features.md` Backlog release-readiness items 1→7
**Status:** RR-1 through RR-6 PASS; RR-7 blocked on unpublished public intake forms.

| ID | Criterion | Surface | Evidence | Status |
|---|---|---|---|---|
| RR-1 | Reconcile release truth/docs | Six named release documents | Dated cross-document review and checks | PASS |
| RR-2 | Full verification twice and CI gates | Go/dashboard/build/release surfaces | Two full tests and existing gates; dated logs | PASS |
| RR-3 | Live Flagsmith off/on/off | Development `dashboard`, runtime and SDK proxy | Full smoke in all states without restart | PASS |
| RR-4 | Pinned artifacts | CLI release and signed GHCR digest | Corrected executable archives/checksums; immutable digest | PASS |
| RR-5 | Security triage | Go/npm/image scans and release signature | Clean patched source scans; verified Cosign signature; explicit residual-risk record | PASS |
| RR-6 | Distribution decisions | Homebrew, provider mirror/GPG, container registry | Homebrew audit/install/test PASS; provider run 50098061635 and GPG verify PASS; GHCR-only docs | PASS |
| RR-7 | Clean beta journey and activation | Pinned container, dashboard, SDK proxy, issue forms | Runtime smoke PASS; browser login PASS; S3 lifecycle PASS; both intake URLs HTTP 404 | BLOCKED |

## RR-6 closure boundary

The required decisions and repositories/workflows are delivered. Terraform
Registry indexing is a separate external publication state and is not claimed:
interactive GitHub verification remains. The canonical source address is
`nimbus-all-cloud/nimbus`.

## RR-7 closure boundary

Fresh evidence covers pinned startup, full packaged smoke, real browser login,
and S3 create/list/delete. Activation requires both documented intake forms to
resolve without authentication. They exist locally but are not on the remote
default branch. No participants were enrolled.
