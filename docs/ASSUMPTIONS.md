# Assumption registry

| Date | Area | Assumption | Impact | Status | Resolution |
|------|------|------------|--------|--------|------------|
| 2026-12-04 | Feature delivery | The requested replacement targets the existing `featuregate` package; no separate package named `featureflag` exists. | Low | Resolved | Preserve its public seam and add Flagsmith behind it. |
| 2026-12-04 | Deployment | Docker Compose is the requested self-host target; Helm and raw Kubernetes need no new Flagsmith resources in this change. | Low | Resolved | Ship an opt-in `compose.flagsmith.yaml`; environment-only deployments remain supported everywhere. |
| 2026-12-05 | Runtime config | Operators must map exported Flagsmith credentials to `NIMBUS_FLAGSMITH_SERVER_KEY` and create a boolean feature named exactly `dashboard` in the same environment. | High | Resolved | ADR 0002 keeps startup safe when the key is absent and uses `NIMBUS_DASHBOARD_ENABLED`; the operator guide documents the exact variable and feature names. No credential value is assumed or committed. |
