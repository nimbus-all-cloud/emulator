# Release-readiness execution plan

**Date:** 2026-12-17
**Scope:** `FEATURES.md` Backlog release-readiness items 1→7 only
**Target release:** `1.2.1` (the target stated by the backlog and validation evidence)
**Execution rule:** one gate at a time; a gate opens only after every preceding gate has passed and its evidence is recorded.

## Idea-validation handoff

On 2026-12-17 the user explicitly approved **BYPASSED** for the idea-validation gate for this implementation-only release-readiness continuation. The recorded repository decision was `REVISE` and MiroFish was `NOT-RUN`; the bypass authorizes execution only. It is **not** market validation, simulated-user evidence, demand proof, pricing validation, or approval of acquisition claims. Provisional recommendations V1–V8 remain provisional. Release claims must be limited to verified product behavior.

## Gate decomposition

### 1. Reconcile release truth and documentation

- **Owner:** Release manager with documentation maintainer.
- **Dependencies:** BYPASSED continuation approval; no other release gate.
- **Work:** Reconcile `VERSION`, `docs/STATUS.md`, `docs/RUN-REPORT.md`, `README.md`, `docs/BETA-COHORT-ONBOARDING.md`, and `docs/beta-program.md` to `1.2.1`; reconcile image/artifact namespaces; remove mixed or stale readiness claims; label every unexecuted check `NOT-RUN`.
- **DoD:** All six named documents identify one target and consistent artifact namespace; historical `1.2.0`/`1.1.0` readiness language is corrected or clearly historical; live Flagsmith, full-suite confirmation, publishing, security, distribution, and cohort checks have truthful states; dated evidence is attached.

### 2. Run full verification twice

- **Owner:** QA/release engineer; component owners fix confirmed regressions.
- **Dependencies:** Gate 1 complete.
- **Work:** Run `make test` twice and all existing CI gates; retain commands, timestamps, logs, and commit identity; investigate any failure before proceeding.
- **DoD:** Both complete `make test` runs and existing CI gates pass on the same release candidate; specifically confirm `pkg/marketplace.TestValidationHistoryIsWorkspaceScopedAndRoundTripsEvidence`; any regression is fixed and the affected full sequence rerun. An isolated passing test cannot substitute for full-suite evidence.

### 3. Perform live Flagsmith operator E2E

- **Owner:** Runtime/dashboard owner with a Flagsmith operator.
- **Dependencies:** Gate 2 complete; operator-provided `NIMBUS_FLAGSMITH_SERVER_KEY`; boolean `dashboard` in the same environment.
- **Work:** Recreate Nimbus, remotely toggle `dashboard` off→on→off, observe each transition after polling without restart, and exercise health, authentication, admin, licensing, and SDK proxy during toggles.
- **DoD:** Dated live evidence proves all three transitions and unaffected non-dashboard behavior; secrets are excluded from artifacts; failure blocks Gate 4. Existing automated same-process tests support but do not replace this check.

### 4. Build, pin, and publish release artifacts

- **Owner:** Release engineer.
- **Dependencies:** Gates 1–3 complete; signing/publishing credentials and registries available.
- **Work:** Produce multi-architecture CLI tarballs and `SHA256SUMS`; push and sign the `1.2.1` GHCR image; capture its immutable digest; update onboarding/install documentation with exact digests and checksums.
- **DoD:** CLI archives and checksums verify; the signed image digest is independently retrievable; published install commands use immutable references; artifact/version/namespace consistency is rechecked. Mutable tags alone are insufficient.

### 5. Triage Dependabot and security backlog

- **Owner:** Security lead with dependency/component maintainers.
- **Dependencies:** Gates 1–4 complete; alert inventory and dependency-update access.
- **Work:** Triage the recorded 157 alerts (9 critical, 59 high, 73 moderate, 16 low), prioritizing critical/high; bump dependencies with regression tests; document accepted risk and false positives with rationale and review/expiry ownership.
- **DoD:** Every alert has a dated disposition; no unresolved Critical finding remains; High findings are fixed or explicitly risk-accepted; dependency changes pass targeted and full regression verification; the final release candidate is retested if artifacts changed.

### 6. Close distribution decisions

- **Owner:** Product maintainer/release owner (maintainer-owned external decisions).
- **Dependencies:** Gates 1–5 complete; namespace, GPG key, repository, and registry policy decisions.
- **Work:** Decide and document Terraform Registry namespace plus GPG signing for `terraform-provider-nimbus`; Homebrew tap repository and automation; Docker Hub dual publishing or an explicit GHCR-only policy; update distribution docs/workflows.
- **DoD:** All three decisions and owners are recorded; applicable workflows/docs match the decisions; required credentials/repositories are confirmed; any deliberately unpublished channel has an explicit supported-install policy.

### 7. Activate the beta cohort

- **Owner:** Beta program lead with release and support owners.
- **Dependencies:** Gates 1–6 all pass; pinned artifacts and support/intake routes ready.
- **Work:** On a clean machine, run quickstart from the pinned digest, log into the dashboard, create/list/delete through the documented SDK proxy, and verify feedback and compatibility intake; only then activate the cohort.
- **DoD:** Fresh clean-machine evidence covers the full journey and both intake paths; onboarding uses the signed immutable release; the 5–10 participant cohort may be activated only after every check passes; outcomes and failures are recorded without overstating readiness.

## MoSCoW prioritization

- **Must:** Gates 1–7, in order; truthful evidence; security dispositions; immutable signed artifacts; maintainer distribution decisions.
- **Should:** Rerun artifact-producing gates after release-candidate changes; retain concise logs and independent checksum/digest checks.
- **Could:** Improve evidence formatting and automation where it does not delay or bypass a gate.
- **Won't (this continuation):** Marketplace runner hardening, product backlog features, new feature flags, market research, or claims derived from the BYPASSED gate.

## Top risks and controls

| Risk | Impact | Control / stop condition |
|---|---|---|
| Version or namespace drift reaches testers | High | Gate 1 consistency review; recheck after Gate 4. |
| Marketplace history failure or another regression is intermittent | High | Two complete runs plus CI; any failure stops Gate 2. |
| Live Flagsmith behavior differs from automated tests | High | Operator off/on/off and unaffected-surface evidence mandatory. |
| Mutable or unsigned artifacts invalidate reproducibility | High | Signed immutable digest and checksum verification mandatory. |
| Critical/High vulnerabilities remain ambiguous | High | Explicit dispositions; unresolved Critical blocks activation. |
| External credentials or namespace decisions stall distribution | Medium | Maintainer owner named at Gate 6; record explicit policy where applicable. |
| Cohort activates before prerequisites pass | High | Gate 7 remains blocked until Gates 1–6 have passing evidence. |

## Sequential wave plan

| Wave | Gate | Entry evidence | Exit / handoff |
|---|---|---|---|
| R1 | Release truth | BYPASSED authorization | Consistent `1.2.1` docs and explicit NOT-RUN ledger |
| R2 | Verification | R1 passed | Two full passes and existing CI passes on one candidate |
| R3 | Live feature delivery | R2 passed | Remote off/on/off plus unaffected-surface evidence |
| R4 | Artifacts | R3 passed | Checksums, signed immutable image digest, updated installs |
| R5 | Security | R4 passed | Complete alert disposition and regression evidence |
| R6 | Distribution | R5 passed | Maintainer decisions and aligned docs/workflows |
| R7 | Beta activation | R6 passed | Clean-machine golden path and intake evidence; cohort activation |

No parallel wave may bypass this sequence. If a later gate changes the release candidate, the release owner must identify and rerun affected earlier verification before continuing.

## Flagsmith rollout plan

The only runtime flag in scope is the existing **`dashboard`** boolean gate; **no new flags** are authorized.

- **Owner:** Runtime/dashboard owner; Flagsmith operator supplies and protects the environment server key.
- **Safe defaults:** Existing `NIMBUS_DASHBOARD_ENABLED` supplies the initial/offline value; after a successful remote evaluation, outages retain the last-known-good value. Missing key/outage must not block startup.
- **Enabled:** Dashboard presentation is available under existing authentication and routing behavior.
- **Disabled:** Dashboard presentation is unavailable; health, authentication, admin, licensing, provider behavior, migrations, and SDK proxy remain independent of the flag.
- **Rollout:** Configure the same environment/key, recreate Nimbus, then remote off→on→off with poll observation and no restart (Gate 3).
- **Rollback:** Remote disable `dashboard`; for Flagsmith control-plane recovery use the documented existing environment fallback at restart. No security, licensing, payment, audit, or data-integrity control may be flag-gated.

## Scrum-master alignment — 2026-12-17

- **Sprint goal:** Produce a reproducible, secure, supportable `1.2.1` candidate and activate beta only after all release evidence passes.
- **Daily order:** Review the active gate's evidence, failures, owner action, and external blocker; do not pull later gates forward.
- **Standup prompts:** What evidence closed since yesterday? What blocks the active gate today? Did the candidate or artifacts change enough to require earlier-gate reruns?
- **Review:** Demonstrate dated artifacts/logs per gate and inspect traceability rows; partial or isolated checks remain open.
- **Retrospective:** After Gate 7, capture test determinism, release-doc drift, operator setup, dependency triage, and clean-machine onboarding lessons.
- **Escalation:** Regressions go to component owners; Flagsmith credentials to its operator; registry/signing/repository policy to maintainers; unresolved Critical security findings block activation.
