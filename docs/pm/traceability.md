# Marketplace runner hardening traceability

**Date:** 2026-12-17; verified 2026-12-23
**Source:** `FEATURES.md` Backlog, six marketplace runner hardening acceptance criteria.
**Contract state:** Frozen in `docs/INTERFACES.md` and `api/openapi.yaml`; validator OK.

| Criterion | Endpoints | Screens | Test | Status |
|---|---|---|---|---|
| Network-egress filtering for module runs | Existing POST validation/local and comparison routes | Existing validation report | `go test -count=1 ./pkg/marketplace`; privileged Linux allowed-proxy/denied-direct/firewall-tamper integration | PASS — production-UID live run NOT-RUN |
| cgroup CPU/memory limits for module runs | Existing validation evidence | Existing validation report | cgroup config/failure/cleanup units; privileged Linux membership/cpu.max/memory.max/cleanup integration | PASS — OOM NOT-RUN |
| Kubernetes-safe gVisor/Kata-class isolation supporting RuntimeDefault seccomp without fallback warnings | Existing sandbox evidence | Existing validation report | Helm lint/template and `ruby deploy/verify-marketplace-hardening.rb`; runtime probe units | PASS implementation — live gVisor NOT-RUN |
| Provider mirror/lock reproducible validation | Existing validation/comparison evidence | Existing validation/comparison reports | Mirror config, lock drift/checksum, deterministic repeated fake-engine runs, Helm mirror rendering | PASS — real provider download NOT-RUN |
| OpenTofu vs Terraform comparison reports | POST/GET `/api/v1/marketplace/validations/comparisons...` | Marketplace comparison result | Backend enabled/disabled/outage, same-input, persistence/isolation; dashboard tests | PASS — real external engines NOT-RUN |
| Public longitudinal conformance score portal | POST `/api/v1/conformance/scores`; GET `/api/v1/public/conformance/scores[/history]` | Public `/conformance` | Score/idempotence/cursor/RBAC/private-field/flag tests; dashboard empty/error/history tests | PASS — PostgreSQL live NOT-RUN |

## 2026-12-24 — CR: independent dashboard side-menu Flagsmith

| Requirement | Scope / acceptance criterion | Verification evidence | Status |
|---|---|---|---|
| FS-SM-01 Independent keys | Every rendered non-security side-menu item maps one-to-one to its own stable snake_case registry key; no shared key, alias, or parent dependency. | 15-key registry reconciliation; Go and JavaScript uniqueness/completeness tests | PASS |
| FS-SM-02 Isolated disable | For each key independently, disabling it hides only its item and disables only its route/direct deep link; every other menu item and route remains available. | Parameterized frontend visibility tests and per-key backend remote-state tests | PASS |
| FS-SM-03 Enabled compatibility | With each flag enabled and with all flags enabled, current labels, ordering, destination content, permissions, APIs, and behavior remain unchanged. | Dashboard suite: 78 passed, 1 skipped; backend feature/app/admin/web tests | PASS |
| FS-SM-04 Runtime operation | Remote enable/disable changes take effect through normal client refresh/reconnection without application rebuild or redeploy. | Mocked Flagsmith off/on refresh tests per key; real Flagsmith operator E2E | PASS automated / live NOT-RUN |
| FS-SM-05 Safe unavailable service | Cache miss, expired/unavailable remote state, offline startup, timeout, and Flagsmith outage use `true`, preserving current enabled access without failing closed. | Enabled defaults plus per-key malformed-response last-known-good tests | PASS |
| FS-SM-06 Route parity | Every registry destination has both menu-visibility and direct-route coverage in disabled and re-enabled states. | Shared route policy plus direct-route/alias wiring tests | PASS automated / browser NOT-RUN |
| FS-SM-07 Rollback | Returning only the affected key to `true` restores only its item/route at runtime; other effective flag states remain intact. | Per-key mocked remote re-enable tests | PASS automated / live NOT-RUN |
| FS-SM-08 Security boundary | No authentication, authorization, users/roles, audit, session, token, or other security control is governed by these flags; backend authorization is unchanged. | Read-only adversarial review; feature/app/admin/web regression tests | PASS |
| FS-SM-09 Existing gated destinations | Marketplace, Marketplace Comparison, and Conformance each retain an independent menu key and safe enabled menu default; unrelated product/publication policy remains intact. | Existing rendered destinations reconciled; Topology/Terraform/Marketplace AND-composition tests; comparison/conformance remain separate non-menu surfaces | PASS |
| FS-SM-10 Registry completeness | Any additional non-security destination found during implementation is registered with a unique `dashboard_side_menu_<destination>` key and FS-SM-01–09 coverage before completion. | Exact 15-item `SIDE_MENU_DESTINATIONS` checklist mapped to Go/JavaScript/interface registries | PASS |

Release gate: FS-SM-01 through FS-SM-10 must pass; live NOT-RUN evidence cannot be reported as verified.
