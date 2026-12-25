# Assumption registry

| Date | Area | Assumption | Impact | Status | Resolution |
|------|------|------------|--------|--------|------------|
| 2026-12-04 | Feature delivery | The requested replacement targets the existing `featuregate` package; no separate package named `featureflag` exists. | Low | Resolved | Preserve its public seam and add Flagsmith behind it. |
| 2026-12-04 | Deployment | Docker Compose is the requested self-host target; Helm and raw Kubernetes need no new Flagsmith resources in this change. | Low | Resolved | Ship an opt-in `compose.flagsmith.yaml`; environment-only deployments remain supported everywhere. |
| 2026-12-05 | Runtime config | Operators must map exported Flagsmith credentials to `NIMBUS_FLAGSMITH_SERVER_KEY` and create a boolean feature named exactly `dashboard` in the same environment. | High | Resolved | ADR 0002 keeps startup safe when the key is absent and uses `NIMBUS_DASHBOARD_ENABLED`; the operator guide documents the exact variable and feature names. No credential value is assumed or committed. |
| 2026-12-17 | PM — marketplace hardening | All six backlog criteria are Must and execute sequentially M1 through M6. | Low | Resolved | Explicit user scope and ordering recorded in `docs/pm/plan.md`. |
| 2026-12-17 | PM — marketplace hardening | Only comparison reports and the public portal receive Flagsmith keys, both safely disabled by default; security and audit controls have no disablement. | Low | Resolved | Two proposed keys require orchestrator interface registration before implementation. |
| 2026-12-17 | PM — marketplace hardening | Unavailable live kernel/runtime checks are `NOT-RUN` and do not block deployment-support implementation; strong-isolation claims remain blocked without evidence. | Low | Resolved | Conservative evidence and claims rule recorded for M3. |
| 2026-12-17 | PM — runtime choice | The target gVisor/Kata-class runtime and cluster privilege model are not yet selected. | High | Resolved | Selected operator-installed gVisor (`runsc`) RuntimeClass with RuntimeDefault seccomp. Kata is out of scope; retain Bubblewrap in non-gVisor development and never claim live strong isolation without runtime evidence. |

## 2026-12-24 — Independent dashboard side-menu Flagsmith rollout

- The registry below is the release contract for all non-security dashboard side-menu destinations identifiable from the approved planning inputs. Before implementation, the delivery agent must reconcile it against the rendered menu and add one row per additional non-security destination without reusing or renaming a key.
- Destination names are product-level identifiers; exact route paths and component names require implementation-time source inspection outside this PM run.
- Every cached/offline default is `true` to preserve current enabled behavior during startup, cache misses, timeouts, and Flagsmith outages.
- Disabling a destination hides only its menu entry and blocks only its client route; direct navigation lands on the existing safe unavailable/not-found experience or the enabled overview route without changing authorization.
- Authentication, authorization, users/roles, audit, session, token, and other security controls are excluded and must never be exposed through these flags.
- Existing enabled user journeys, permissions, APIs, and backend authorization remain unchanged; these flags govern navigation and client-route visibility only.
