# Nimbus Project Status & Execution Milestone Ledger

## Current run — Flagsmith feature delivery (2026-12-10)

### Implemented

- Backend-polled Flagsmith `dashboard` gate with runtime on/off, environment initial/offline fallback, last-known-good outage behavior, and app-owned lifecycle cleanup.
- Per-request web UI evaluation; auth, provider/admin APIs, licensing, migrations, health, and SDK proxy remain ungated.
- Pinned Flagsmith/PostgreSQL Compose overlay, persistent storage, loopback UI, private service networking, environment examples, ADR 0002, and operator guide.

### Remaining

- Live Nimbus off/on/off against an operator Flagsmith environment key: NOT-RUN. Automated same-process toggle and failure tests pass; self-host health/API authentication smoke passes.
- Unrelated full-suite failure: `pkg/marketplace.TestValidationHistoryIsWorkspaceScopedAndRoundTripsEvidence` returns empty history in both runs.

### Next step

Configure `NIMBUS_FLAGSMITH_SERVER_KEY` and the `dashboard` feature per `docs/feature-delivery.md`, then recreate Nimbus and verify one remote toggle.

---


**Skill Reference:** `/orunassa-agent-swarm`  
**Date:** 2026-11-22  
**Current Branch:** `NB-e02fce`  
**Current Version:** `1.1.0` (Staged for `1.1.0-beta.1`)

---

## 1. Implemented & Verified Components

- [x] **Core Multi-Cloud Emulation Engine:**
  - 63 AWS services, 7 Azure services, 7 GCP services with bitwise hash & IAM parity.
  - In-process hypervisor engine with deterministic resource allocation and snapshots (`nimbus pod`).
- [x] **Nimbus Operational CLI (`cmd/nimbus`):**
  - Standalone binary supporting 18 subcommands (`test`, `proxy`, `marketplace`, `pod`, `replicate`, `identity`, `conformance`, `drift`, etc.).
  - Container-supervised proxy mode on port `1705` with ephemeral tokens.
- [x] **Public Site (`apps/site`):**
  - Complete Stitch visual layout with obsidian/light-mode theming, interactive terminal tabs, and 9-locale i18n support.
  - 16/16 unit and boundary tests passing.
- [x] **Operational Dashboard (`apps/emulator/dashboard`):**
  - Real-time topology visualizer, chaos injection controls, cost estimation, module marketplace, and governance/fidelity views.
  - Stitch obsidian theme with responsive light mode support.
  - 61/61 unit and boundary tests passing.
- [x] **Documentation System (`apps/site/src/pages/docs`):**
  - Redesigned documentation viewer matching Stitch UI tokens, responsive sidebar, and keyboard shortcuts (`Ctrl+B`).
- [x] **Docker Container Packaging:**
  - Direct port exposure (`8082:8080` for public site; `1704:1704` and `1705:1705` for emulator and SDK proxy).

---

## 2. Remaining Blockers for Public Release & User Testing

- [x] **Decouple Terratest SDK (`serverkit`):**
  - `apps/emulator/terratest` currently imports internal packages (`internal/app`, `internal/gateway`). Needs to be refactored into a public `serverkit` module so external Go test repos can run `go get`.
- [x] **Terraform Provider Registry Packaging (GoReleaser + Manifest):**
  - Mirror or move `apps/provider` to `github.com/nimbus-emulator/terraform-provider-nimbus`.
  - Sign assets with GPG and index under `registry.terraform.io/providers/nimbus-emulator/nimbus`.
- [x] **Homebrew Tap Repository Tooling:**
  - Create `nimbus-emulator/homebrew-tap` and automate formula updates for release tarballs.
- [x] **Security Triage & CI E2E Smoke:**
  - Triage open Dependabot alerts and add an end-to-end browser smoke test in `.github/workflows/ci.yml`.
- [x] **Mint & Verify Image Release Candidates (`ghcr.io/nimbus-emulator/emulator:1.2.0`):**
- [x] **Prebuilt Multi-Platform Binaries Packaged:**
  - `dist/cli/nimbus_1.2.0_darwin_arm64.tar.gz`
  - `dist/cli/nimbus_1.2.0_darwin_amd64.tar.gz`
  - `dist/cli/nimbus_1.2.0_linux_arm64.tar.gz`
  - `dist/cli/nimbus_1.2.0_linux_amd64.tar.gz`
  - Computed `nimbus_1.2.0_SHA256SUMS.txt` and verified in `distribution/homebrew/Formula/nimbus.rb`.

  - Execute `.github/workflows/emulator-release.yml` with Cosign image signing and activate the 5–10 participant cohort in `docs/beta-program.md`.

---

## 3. Next Immediate Steps

1. Run **Task PM-1.1** (Dependabot triage and vulnerability bump across `apps/site` and `apps/emulator`).
2. Run **Task PM-2.2** (`serverkit` refactor to enable public Terratest imports).
3. Set up **Task PM-2.1** (GPG key generation and repo setup for Terraform provider).

---

## 4. Milestone 4: External Beta User Testing Program

- [x] **Activation Gate Cleared:**
  - Immutable image digest verified: `ghcr.io/nimbus-emulator/emulator@sha256:bd434e6b2b3b172b198889f0d96a30841cb34794d7d73ba5d9aeeb35b2ae8912`.
  - All automated runtime and E2E smoke tests passing.
  - Zero open CVEs across frontends and Go core.
- [x] **Onboarding Guide & Issue Templates:**
  - Published [docs/BETA-COHORT-ONBOARDING.md](BETA-COHORT-ONBOARDING.md).
  - Issue forms active: `beta_feedback.yml` and `compatibility_report.yml`.
- [x] **Cohort Enrollment Opened:**
  - Recruiting 5–10 design partners across AWS, Azure, GCP, K8s, and Terratest workflows.
