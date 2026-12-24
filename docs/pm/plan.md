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

---

# Marketplace runner hardening execution plan

**Date:** 2026-12-17
**Scope:** `FEATURES.md` Backlog, “Marketplace runner hardening (post-release hardening),” all six acceptance criteria.
**Execution rule:** M1→M6 strictly sequential; a milestone opens only after its predecessor's DoD is met. Live kernel/runtime evidence may remain `NOT-RUN` without blocking deployment-support work, but it blocks strong-isolation claims.

## Idea-validation handoff

The user explicitly approved **BYPASSED** on 2026-12-17 for this exact implementation-only continuation. Existing evidence records `REVISE` and MiroFish `NOT-RUN`; this bypass supplies no market-validation evidence and does not validate demand, acquisition, pricing, or security claims.

## Milestones, owners, dependencies, and DoD

### M1 — Network-egress filtering for module runs

- **Owner/wave:** Runner/security engineer / H1.
- **Dependencies:** BYPASSED handoff; inspection of current Bubblewrap networking and module-run policy; no runtime flag.
- **DoD:** Default-deny egress policy with explicit, auditable allow rules is applied to every module run; allowed/denied cases and fail-closed behavior have automated tests; configuration and audit events are documented; existing Bubblewrap behavior remains conservative.

### M2 — cgroup CPU/memory limits

- **Owner/wave:** Runner/runtime engineer / H2.
- **Dependencies:** M1 complete; inspect cgroup v1/v2 and container/Kubernetes delegation support; limits and accounting policy available.
- **DoD:** Configurable CPU and memory ceilings are enforced for module runs where supported; unsupported host modes fail safely and report capability accurately; enforcement, limit rejection, and out-of-resource behavior have tests; no disable flag for resource controls.

### M3 — Kubernetes-safe gVisor/Kata-class isolation and RuntimeDefault seccomp

- **Owner/wave:** Runtime security + Kubernetes engineers / H3.
- **Dependencies:** M2 complete; inspection-driven selection of gVisor/Kata configuration based on target cluster RuntimeClass, privileges, and seccomp support.
- **DoD:** Deployment manifests and operator guidance support a compatible gVisor/Kata-class runtime and `RuntimeDefault` without fallback warnings; unsupported configurations are diagnosed explicitly; automated configuration/static tests pass; live kernel checks are recorded `PASS` or `NOT-RUN`. Conservative Bubblewrap behavior remains until runtime evidence verifies the stronger path; no untrusted-module or strong-isolation claim without that evidence.

### M4 — Provider mirror/lock reproducible validation

- **Owner/wave:** Module-validation/release engineer / H4.
- **Dependencies:** M3 deployment support complete; mirror and lock input format inspected; provider artifacts and checksums available.
- **DoD:** Validation resolves only locked provider versions from the configured mirror; checksum/signature and lock drift fail validation clearly; repeated offline runs produce identical resolution evidence; audit records retain mirror/lock identity; no disable flag for reproducibility or audit controls.

### M5 — OpenTofu vs Terraform comparison reports

- **Owner/wave:** Module-validation backend + dashboard engineer / H5.
- **Dependencies:** M4 complete; pinned external OpenTofu/Terraform versions available or explicit `NOT-RUN`; comparison/portal endpoints proposed below inspected and frozen by orchestrator.
- **DoD:** Same locked module and inputs run through both engines; normalized report shows versions, plan outcomes, diagnostics, and differences without suppressing failures; deterministic fixtures and enabled/disabled/outage flag tests pass; existing dashboard routes/components are reused for report display.

### M6 — Public longitudinal conformance score portal

- **Owner/wave:** Conformance backend + web/dashboard engineer / H6.
- **Dependencies:** M5 complete; score definition, retention, anonymous-public-read policy, and proposed public endpoints inspected/frozen by orchestrator.
- **DoD:** Public portal presents timestamped historical scores and methodology from retained conformance results, including empty/error states; private workspace data is excluded; ingestion and history tests plus enabled/disabled/outage flag tests pass; existing public/dashboard routes and components are reused where suitable.

## MoSCoW

- **Must:** M1–M6 in order; default-deny egress, resource ceilings, conservative isolation, reproducible mirror/lock validation, dual-engine reports, longitudinal public scores; truthful `NOT-RUN` evidence; no runtime disablement of egress/resource/isolation/audit controls.
- **Should:** Deterministic fixtures, capability diagnostics, audit metadata, version pinning, and reusable dashboard components.
- **Could:** Additional runtime/provider engines or richer visualizations after all six Must items pass.
- **Won't (this scope):** Claim strong isolation without runtime evidence; invent the gVisor/Kata runtime choice; add ClickUp configuration; treat BYPASSED as market evidence.

## Top risks and controls

| Risk | Impact | Control / response |
|---|---|---|
| Preflight is `DEGRADED`: Java absent | Medium | Record upfront; use non-Java project checks where applicable and mark Java-dependent verification `NOT-RUN`; do not block unrelated implementation. |
| Preflight is `DEGRADED`: unsupported Helm/kubectl version flags | High | Record upfront; use supported version inspection and schema/static manifest checks; mark affected live cluster probes `NOT-RUN`. |
| Kernel privileges, cgroup delegation, RuntimeClass, or seccomp support absent | High | Capability inspection and explicit diagnostics; retain Bubblewrap; live isolation checks `NOT-RUN`; never claim strong isolation. |
| gVisor/Kata runtime choice unresolved | High | Orchestrator/runtime owner selects only after deployment inspection; conservative Bubblewrap remains until verified. |
| External Terraform/OpenTofu binaries, versions, or network unavailable | High | Pin versions, cache artifacts where permitted, test deterministic fixtures; record engine execution `NOT-RUN` when unavailable rather than simulating success. |
| Egress policy breaks required provider/mirror traffic | High | Explicit minimal allow rules, denied/allowed tests, and auditable policy diagnostics; fail closed. |
| Public portal exposes workspace-private data | High | Public-read projection containing only approved aggregate score fields; authorization and data-exposure tests. |
| Comparison results differ because inputs drift | Medium | Reuse M4 locked inputs and pinned engine versions; report versions and lock/mirror identity. |

## Sequential wave grouping

| Wave | Milestone | Entry gate | Exit / handoff |
|---|---|---|---|
| H1 | Egress filtering | BYPASSED scope approval | Tested default-deny module networking |
| H2 | cgroup limits | H1 DoD | Tested resource ceilings and capability reporting |
| H3 | Runtime isolation | H2 DoD | Inspected runtime configuration, RuntimeDefault support, truthful live/`NOT-RUN` evidence |
| H4 | Mirror/lock reproducibility | H3 DoD | Repeatable locked validation and audit evidence |
| H5 | Dual-engine reports | H4 DoD + contract freeze | Normalized comparison report and flag-state tests |
| H6 | Public score portal | H5 DoD + contract freeze | Longitudinal public scores and exposure/flag tests |

## Flagsmith rollout registry

Only M5 and M6 receive runtime flags; both default **disabled**, including Flagsmith outage with no cached value. Egress, resource limits, isolation, reproducibility, and audit controls are never flag-disableable.

| Key | Owner | Safe default | Enabled | Disabled | Rollout / rollback |
|---|---|---|---|---|---|
| `marketplace_engine_comparison_reports` | Module-validation/dashboard owner | `false` | Comparison execution and report UI available | Existing single-engine validation remains; comparison UI/execution unavailable | Internal cohort then broader enablement; disable remotely to stop new comparison work |
| `public_conformance_score_portal` | Conformance/web owner | `false` | Approved public longitudinal score read/UI available | Public score endpoints/UI unavailable; internal conformance collection remains | Validate public projection and empty states, then enable; disable remotely to withdraw exposure |

Orchestrator must register these keys in the interface registry before implementation. Test enabled, disabled, and Flagsmith-unreachable behavior for both; use last-known-good cached values on outage after a successful evaluation, otherwise disabled.

## Proposed surfaces for orchestrator contract inspection/freeze

All endpoint names below are **PROPOSED, not frozen**. Reuse existing module-run, validation-history, conformance, and dashboard routes/components where they satisfy the criteria.

- M1–M4: extend existing module-run configuration, capability, validation evidence, and audit responses; no new endpoint assumed.
- M5: **PROPOSED** `POST /api/marketplace/validations/comparisons`, `GET /api/marketplace/validations/comparisons/{id}`; existing validation/dashboard detail screen for display.
- M6: **PROPOSED** `GET /api/public/conformance/scores`, `GET /api/public/conformance/scores/history`; existing public/dashboard conformance history screen for display.

## Scrum-master alignment — 2026-12-17

- **Sprint goal:** Deliver all six hardening criteria sequentially with reproducible evidence and truthful runtime claims.
- **Daily order:** Active milestone evidence, capability blockers, owner action, then contract/flag readiness; do not pull later work forward.
- **Standup prompts:** What passed? What is `NOT-RUN`? Did preflight or runtime capabilities change?
- **Review:** Demonstrate each DoD and its single traceability row before opening the next milestone.
- **Retrospective:** Capture egress/resource policy friction, runtime inspection quality, engine reproducibility, and portal data-safety lessons.
- **Escalation:** Runtime choice goes to orchestrator/runtime owner; external engine availability to validation owner; public-data concerns block M6.

## 2026-12-24 — CR: independent Flagsmith for dashboard side menu

### Outcome and MoSCoW scope

**Must have**
- One stable, independent, snake_case Flagsmith key per non-security side-menu destination, including destinations already gated so no destination depends on another menu flag.
- Enabled preserves current menu, route, content, permissions, and behavior. Disabled hides only that item and disables only its route, including direct URL access.
- Runtime evaluation supports enable/disable without rebuild or redeploy. Cached, startup-fallback, timeout, and outage defaults are `true`.
- Per-flag isolation tests, direct-route tests, unchanged-enabled regression tests, runtime-toggle tests, and Flagsmith outage/cache tests.
- Registry reconciliation against the actual rendered menu before implementation; every additional non-security destination receives a unique `dashboard_side_menu_<destination>` row.

**Should have**
- A shared menu/route policy that evaluates each key independently, with no grouped or parent flag overriding a child destination.
- Operator verification evidence recording independent toggles, refresh/reconnection behavior, rollback, and outage handling.

**Could have**
- Non-sensitive diagnostics showing effective menu-flag source (remote/cache/default) to simplify support.

**Won't have in this change**
- Feature flags for authentication, authorization, users/roles, audit, sessions, tokens, or other security controls.
- Backend authorization replacement, API shutdown, feature redesign, pricing/packaging changes, or removal of disabled destination code/data.

### Mandatory Flagsmith rollout registry

All defaults below are enabled (`true`) locally, remotely at initial rollout, in cache fallback, and during outages. Disabled behavior in every row is: hide only the named menu item; block only its client route/direct deep link; leave all other destinations, APIs, permissions, and security behavior unchanged. Enabled behavior is the current destination experience.

| Destination | Stable independent key | Initial/offline | Rollout | Immediate rollback |
|---|---|---:|---|---|
| Overview / dashboard home | `dashboard_side_menu_overview` | `true` | Create enabled; verify baseline; toggle independently in test, then target as approved | Set `true`; confirm menu and direct route recover at runtime |
| Service catalog | `dashboard_side_menu_service_catalog` | `true` | Same per-flag canary and independent verification | Set `true`; verify only catalog returns |
| Resources | `dashboard_side_menu_resources` | `true` | Same | Set `true`; verify resources route returns |
| Topology | `dashboard_side_menu_topology` | `true` | Same | Set `true`; verify topology route returns |
| Drift | `dashboard_side_menu_drift` | `true` | Same | Set `true`; verify drift route returns |
| Module validation | `dashboard_side_menu_module_validation` | `true` | Same | Set `true`; verify module-validation route returns |
| Workspaces (navigation only) | `dashboard_side_menu_workspaces` | `true` | Same; never gate workspace authorization | Set `true`; verify navigation/route only |
| Marketplace | `dashboard_side_menu_marketplace` | `true` | Same; retain independent control despite existing feature gating | Set `true`; verify marketplace route returns |
| Marketplace comparison | `dashboard_side_menu_marketplace_comparison` | `true` | Same; no dependency on Marketplace key | Set `true`; verify comparison route returns |
| Conformance portal | `dashboard_side_menu_conformance` | `true` | Same; independent of its public-report policy | Set `true`; verify conformance route returns |
| Settings (non-security pages only) | `dashboard_side_menu_settings` | `true` | Same; security settings stay outside this mechanism | Set `true`; verify non-security settings route returns |

Inventory rule: if the rendered menu contains another non-security destination, implementation is blocked from completion until its unique registry row and tests are added. Aliases/subroutes belonging exclusively to one destination follow that destination; shared routes remain available. No key may control a security control.

### Wave plan and ownership

1. **Wave 0 — PM contract:** register destinations, exclusions, defaults, acceptance, rollout and rollback; implementation waits for this plan.
2. **Wave 1 — Inventory and shared evaluation:** dashboard owner reconciles actual menu/routes with the registry, centralizes independent evaluation, and establishes safe enabled defaults. No security-control changes.
3. **Wave 2 — Per-destination wiring:** bind each menu item and direct route to its own key; preserve enabled behavior and add each missing registry entry discovered during reconciliation.
4. **Wave 3 — Verification:** run one-flag-at-a-time matrix, all-enabled regression, mixed-state combinations, deep links, runtime toggles, cache reload, offline startup, timeout, and Flagsmith outage tests.
5. **Wave 4 — Rollout:** configure all keys enabled, verify no user-visible delta, canary one destination at a time where targeting is desired, monitor navigation errors, and roll back only the affected key to `true`.

### Risks and mitigations

- **Incomplete menu inventory:** mandatory rendered-menu reconciliation and completion gate; PM inputs do not establish exact source routes.
- **Coupled flags hide unrelated pages:** independent key ownership plus one-flag and mixed-state tests; no parent/child dependency.
- **Menu hidden but deep link remains:** paired menu and direct-route assertions for every key.
- **Outage causes startup regression:** enabled in-code/cache defaults, offline startup and outage tests, never default-disabled bootstrap.
- **Stale cache delays rollback:** document normal client refresh/reconnection semantics and test runtime convergence without build/redeploy.
- **Visibility mistaken for security:** explicitly retain backend authorization and exclude security controls.
- **Existing Marketplace/Comparison/Conformance gates conflict:** compose product policy independently where required, while each side-menu key remains independently testable and enabled behavior unchanged.
- **Live evidence gap:** `docs/STATUS.md` and validation docs report live Flagsmith checks NOT-RUN; release closure requires real runtime evidence, not unit tests alone.

### Exit criteria

All registry rows reconciled and implemented; independent disable/enable and deep-link behavior proven per destination; all-enabled behavior unchanged; runtime changes converge without rebuild/redeploy; offline/cache/outage defaults preserve access; security controls untouched; rollout and per-key rollback verified and logged.
