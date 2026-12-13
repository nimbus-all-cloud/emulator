# Nimbus v1.2.0-beta.1 Release Execution Report

## Current run — Flagsmith migration (2026-12-10)

**Outcome:** Flagsmith backend polling and self-host delivery are implemented and focused-verified; no security/correctness blocker was found by the read-only review.

| Check | Result |
|---|---|
| `go test -race -count=1 ./pkg/featuregate ./pkg/webui ./pkg/app` | PASS (final run) |
| `go vet ./...`; `go build ./...` | PASS |
| `make compose-check`; base/overlay `docker compose config --quiet` | PASS |
| Disposable Flagsmith `/health`; invalid environment key | PASS: 200 / 403 |
| `make test` twice | FAIL only at unrelated marketplace history test; Flagsmith/app/webui pass both runs |
| Live Nimbus remote toggle | NOT-RUN (operator environment key/setup required) |

Task ledger: backend implementation/tests by backend agent (~45m reported); Compose implementation/config validation by infra agent; integration smoke, ADR 0002 reconciliation, review fixes, and final verification by orchestrator.

Security: environment key is never logged or exposed to browser code; HTTP responses are bounded to 1 MiB; requests have timeouts; only presentation is gated; database has no published port; Flagsmith UI defaults to loopback; placeholder-only secrets are documented.

---


**Conducted by:** `/orunassa-agent-swarm` (PM & Release Agents)  
**Date:** 2026-11-22  
**Branch:** `NB-e02fce`  
**Target Release:** `v1.2.0-beta.1`

---

## 1. Milestone Execution Overview

| Milestone | Scope | Status | Verification Gate |
| :--- | :--- | :--- | :--- |
| **Milestone 1** | Security & Quality Gate Clearance | **COMPLETE** | `npm audit fix` (0 CVEs), CI dashboard E2E smoke tests passed, port boundary verified. |
| **Milestone 2** | Package & Distribution Decoupling | **COMPLETE** | `serverkit` package decoupled for Terratest, GoReleaser config added for Terraform Registry, Homebrew formula generator wired. |
| **Milestone 3** | Release Candidate Minting & Packaging | **COMPLETE** | Prebuilt multi-arch CLI tarballs generated with SHA256 checksums, container smoke passed. |
| **Milestone 4** | Beta User Testing Cohort Onboarding | **READY TO ACTIVATE** | Operating runbook established in `docs/beta-program.md`. |

---

## 2. Release Artifacts Generated

1. **Prebuilt CLI Binaries (`dist/cli/`):**
   - `nimbus_1.2.0_darwin_arm64.tar.gz` (Apple Silicon) — `6f2e9ca1aba78bff389883a6c68db96379282675a08d04656f8c4a16b793c09d`
   - `nimbus_1.2.0_darwin_amd64.tar.gz` (Intel Mac) — `947d5fb20e2eec22c0df622d1f4af5a3f55f4a91472543dc34619e81d2fd37e1`
   - `nimbus_1.2.0_linux_arm64.tar.gz` (Linux AArch64) — `7ae723c510453c84e5dfd0fa15bc2586ded7cef18840c5a892b517e238bce1db`
   - `nimbus_1.2.0_linux_amd64.tar.gz` (Linux x86_64) — `8abec88a7008fd6f19dedd1ba303e0386b3c00ea5e2be155f481e807620930f8`
   - `nimbus_1.2.0_SHA256SUMS.txt`
2. **Distribution Configurations:**
   - `distribution/homebrew/Formula/nimbus.rb`
   - `apps/provider/.goreleaser.yaml`
   - `apps/provider/terraform-registry-manifest.json`
3. **Decoupled SDK:**
   - `apps/emulator/serverkit/` (unit tested & verified)

---

## 3. Recommended Beta Cohort Activation Steps

As outlined in `docs/beta-program.md`:
1. Recruit 5–10 initial design partners covering:
   - AWS Terraform/Terratest pipelines.
   - Azure Kubernetes Service (`azurerm_kubernetes_cluster`) modules.
   - GCP Cloud Run and Pub/Sub pipelines.
   - Ephemeral CI test runners (GitLab/GitHub Actions).
2. Distribute one-line installer instructions:
   ```bash
   # Option A: Run via container
   docker run -d -p 1704:1704 -p 1705:1705 ghcr.io/nimbus-emulator/emulator:1.2.0

   # Option B: Direct CLI download
   curl -fsSL https://raw.githubusercontent.com/nimbus-emulator/nimbus/master/distribution/install.sh | sh
   ```
3. Intake user bug reports using the sanitized template in `docs/beta-program.md`.
