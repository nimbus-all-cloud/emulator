# Feature-delivery interfaces

Nimbus evaluates dashboard presentation features through Flagsmith OSS by default (ADR 0002). If no environment SDK key is configured, startup safely uses the environment gates. Backend-polled values control presentation only, never authentication, administration, providers, licensing, or correctness.

| Variable | Default | Semantics |
| --- | --- | --- |
| `NIMBUS_DASHBOARD_ENABLED` | `1` | Local fallback and initial value. Accepts `1`, `true`, `yes`, `on`, `0`, `false`, `no`, and `off`, case-insensitively with surrounding whitespace; other values fail startup. |
| `NIMBUS_FLAGSMITH_ENABLED` | `1` | Enables Flagsmith polling using the same boolean values and errors. Set `0` for environment-only delivery. |
| `NIMBUS_FLAGSMITH_SERVER_KEY` | empty | Flagsmith server environment key. Empty retains the environment fallback without failing startup; unnecessary when disabled. |
| `NIMBUS_FLAGSMITH_URL` | `https://edge.api.flagsmith.com/api/v1` | Flagsmith API base URL, accepted with or without `/api/v1`. |
| `NIMBUS_FLAGSMITH_POLL_INTERVAL` | `30s` | Positive Go duration between completed polling attempts. |
| `NIMBUS_FLAGSMITH_TIMEOUT` | `5s` | Positive Go duration bounding each HTTP request. Responses are limited to 1 MiB. |

The global dashboard Flagsmith feature name is exactly `dashboard`; registered module and side-menu keys are listed below. Before the first valid response Nimbus uses its environment snapshot. A valid response updates recognized feature names only; unknown names are ignored and missing known flags retain their cached values. Subsequent request, HTTP, decoding, size-limit, and timeout failures retain the last-known-good value. Changes appear on later web UI requests without rebuilding or restarting Nimbus.

## Dashboard side-menu feature delivery — 2026-12-24

Every rendered dashboard side-menu destination has an independent Flagsmith boolean. All default to `true` for local startup and when no last-known-good remote value exists. Disabling a key hides only its menu item and displays the existing disabled-feature state on its direct client route; it does not disable APIs or authorization. Existing module flags such as `dashboard_topology`, `dashboard_terraform_import`, and `dashboard_marketplace` continue to compose independently with their menu flags.

| Destination | Flagsmith key | Environment fallback |
| --- | --- | --- |
| Overview | `dashboard_side_menu_overview` | `NIMBUS_FEATURE_SIDE_MENU_OVERVIEW` |
| Resources | `dashboard_side_menu_resources` | `NIMBUS_FEATURE_SIDE_MENU_RESOURCES` |
| Topology | `dashboard_side_menu_topology` | `NIMBUS_FEATURE_SIDE_MENU_TOPOLOGY` |
| Services | `dashboard_side_menu_services` | `NIMBUS_FEATURE_SIDE_MENU_SERVICES` |
| Requests | `dashboard_side_menu_requests` | `NIMBUS_FEATURE_SIDE_MENU_REQUESTS` |
| Observability | `dashboard_side_menu_observability` | `NIMBUS_FEATURE_SIDE_MENU_OBSERVABILITY` |
| Governance | `dashboard_side_menu_governance` | `NIMBUS_FEATURE_SIDE_MENU_GOVERNANCE` |
| Fidelity | `dashboard_side_menu_fidelity` | `NIMBUS_FEATURE_SIDE_MENU_FIDELITY` |
| Sessions (presentation only) | `dashboard_side_menu_sessions` | `NIMBUS_FEATURE_SIDE_MENU_SESSIONS` |
| Cost | `dashboard_side_menu_cost` | `NIMBUS_FEATURE_SIDE_MENU_COST` |
| Terraform import | `dashboard_side_menu_terraform` | `NIMBUS_FEATURE_SIDE_MENU_TERRAFORM` |
| Marketplace | `dashboard_side_menu_marketplace` | `NIMBUS_FEATURE_SIDE_MENU_MARKETPLACE` |
| Chaos | `dashboard_side_menu_chaos` | `NIMBUS_FEATURE_SIDE_MENU_CHAOS` |
| Workspaces (presentation only) | `dashboard_side_menu_workspaces` | `NIMBUS_FEATURE_SIDE_MENU_WORKSPACES` |
| Settings (presentation only) | `dashboard_side_menu_settings` | `NIMBUS_FEATURE_SIDE_MENU_SETTINGS` |

All keys use the existing `/api/v1/features` snapshot, Flagsmith polling, last-known-good cache, and browser refresh behavior. Rollout starts with every key enabled; rollback sets only the affected key to `true`.

## Marketplace runner hardening — 2026-12-17

M1–M4 security controls are mandatory and have no feature-flag disablement. gVisor (`runsc`) is the selected external Kubernetes `RuntimeClass`; cluster operators install it, while Nimbus never provisions a container runtime.

| Variable | Default | Semantics |
| --- | --- | --- |
| `NIMBUS_MARKETPLACE_EGRESS_ALLOW` | empty | Comma-separated additional HTTPS DNS hostnames allowed by the module-run egress proxy. Registry, locked mirror, and Nimbus endpoint rules are derived separately. No CIDR, wildcard, URL-path, or arbitrary-IP rules. |
| `NIMBUS_MARKETPLACE_RUN_CPU_LIMIT` | `1` | Positive CPU-core ceiling for every module run, enforced through a delegated cgroup v2 `cpu.max`. |
| `NIMBUS_MARKETPLACE_RUN_MEMORY_LIMIT` | `1Gi` | Positive memory ceiling for every module run, accepted as bytes or a binary IEC quantity and enforced through cgroup v2 `memory.max`. |
| `NIMBUS_MARKETPLACE_CGROUP_ROOT` | `/sys/fs/cgroup` | Writable delegated cgroup v2 root. Unsupported or undelegated hosts fail the run closed with explicit capability evidence. |
| `NIMBUS_MARKETPLACE_PROVIDER_MIRROR` | empty | Optional absolute `https://` network-mirror URL or `file://` filesystem-mirror URL for an operator-mounted read-only mirror. When set, provider installation uses only this mirror and a required lock file. |
| `NIMBUS_MARKETPLACE_PROVIDER_LOCK` | empty | Required with a mirror: path to an operator-supplied Terraform dependency lock file copied into each disposable run. Read-only init, drift, or checksum mismatch fails closed. |
| `NIMBUS_FEATURE_MARKETPLACE_COMPARISONS` | `0` | Initial/offline value for `marketplace_engine_comparison_reports`. Enables dual-engine execution/report UI only. |
| `NIMBUS_FEATURE_PUBLIC_CONFORMANCE_PORTAL` | `0` | Initial/offline value for `public_conformance_score_portal`. Enables only the public aggregate projection/UI. |

### API additions

- `POST /api/v1/marketplace/validations/comparisons` — authenticated, workspace-scoped execution with the existing module-validation request body and fixed engines `opentofu` and `terraform`.
- `GET /api/v1/marketplace/validations/comparisons/{id}` — authenticated, workspace-scoped normalized report with both engine results and deterministic differences.
- `POST /api/v1/conformance/scores` — authenticated administrator ingestion of the existing `nimbus-conformance` v1 report; content-addressed immutable records are retained independently of workspace history.
- `GET /api/v1/public/conformance/scores` — anonymous, feature-gated current aggregate and public methodology only.
- `GET /api/v1/public/conformance/scores/history?cursor=&limit=` — anonymous, feature-gated cursor-paginated timestamped aggregate projections; no workspace, inputs, plan attributes, logs, or module identities.

All non-2xx responses use `{ "error": { "code": string, "message": string, "details": object|null } }`. Lists use `{ "items": [...], "next_cursor": string|null }`; conformance sorting is fixed to descending `generated_at` plus descending immutable record ID.
