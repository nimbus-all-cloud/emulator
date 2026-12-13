# Enterprise implementation status

This is the engineering source of truth for the enterprise roadmap. It tracks
what is present in the repository, what has passed a verification gate, and
what remains. Product intent stays in the root
`docs/project/roadmap.md`; this page records implementation reality.

**Updated:** 2026-09-24

**Current validated source release:** `1.1.0` (Terraform engine bundling and
marketplace provider on top of the stable enterprise platform;
external publication remains gated)

Status meanings:

- **Delivered** — implemented, documented, and covered by automated tests.
- **Stabilizing** — implemented and green in the local release gate; final
  cross-dialect/release checks are still being completed.
- **Planned** — approved scope, not yet implemented; do not market as
  available.

## Release overview

| Release | Theme | Status |
|---------|-------|--------|
| Phase 1 / 0.2 | Terratest-first local and CI testing | **Delivered** |
| Phase 2 / 0.3 | Team deployment foundations | **Delivered** |
| 0.4 | True workspaces, strict access, upgrade safety | **Delivered** |
| 0.5 | Test sessions, preview CI, evidence, AWS P1 expansion | **Delivered** |
| 0.6 | Operator, HA/observability, AWS P2-P3 expansion | **Delivered** |
| 1.0 | Enterprise identity/governance, replication, commercial gates, stable extensibility, AWS P4-P5 | **Delivered** |
| 1.0.1 | Terraform/K3s/deletion correctness, secure all-in-one Docker UX, embedded dashboard/recovery gate, built-in module testing, monorepo consolidation, and public release automation | **Delivered** |
| Post-1.0 hardening | Stateful scenarios, fuzz/drift calibration, privacy telemetry, signed module supply chain, Terragrunt/generation/conformance/IdP tooling | **Delivered in source; external calibration and acceptance exits remain** |

### Phase 0 repository stabilization — 2026-09-13

The post-1.0 source integration is clean at commit
`662c6652f429e38d564cda7b5421f0d4211b1d9a` (`NB-fd12a2 (#35)`), with the
checked-out branch, `master`, and `origin/master` at the same boundary during
review. The already-shared integration commit was preserved rather than
rewritten. Layout, documentation, version, Compose, Helm, raw-manifest, full
Dockerized emulator, public-site, and operator gates passed against that
boundary, followed by built-in test-runner, real Terratest S3, and isolated
authenticated packaged-runtime smokes. The detailed internal record is
[Repository stabilization](repository-stabilization.md).

Repository-side external-beta materials are now prepared: a cohort/triage
guide plus sanitized beta-feedback and compatibility-report issue forms. They
do not activate a beta or publish an image. Enrollment remains blocked on a
signed immutable image, clean-machine quickstart proof, and an approved
external launch decision; see [Beta program](beta-program.md).

## Delivered before 0.4

### Emulator and product foundation

- One HTTP/1.1, h2c, and gRPC gateway for AWS, Azure, and GCP.
- At the 0.4 baseline, 28 services were registered: 14 AWS, 7 Azure, and 7
  GCP. The 0.5 expansion described below raises the current catalog to 35.
- SQLite and PostgreSQL persistence, Docker-backed execution with simulation
  fallback, resource registry, topology, request inspector, audit trail,
  Terraform import/export, and offline cost estimation.
- Independent public landing/docs site in `apps/site/`; operational dashboard
  in `apps/emulator/dashboard/` and embedded in the published emulator image.
- Resource row selection, select-all, confirmed bulk deletion, and per-item
  failure reporting in the dashboard.
- ECS, EKS, and WAFv2 supported subsets added from the ministack-derived
  service backlog.

### Phase 1 testing integration

- `nimbus/terratest` (`nimbustest`) in-process instances with endpoint env,
  fixtures, snapshot/restore, request evidence, JUnit output, and chaos/clock
  helpers.
- `nimbus test`, `nimbus reap`, version reporting, timeout/signal cleanup, and
  JUnit request evidence.
- The published emulator image dispatches `test` directly to that engine and
  packages Go 1.27.2 plus unmodified OpenTofu 1.12.6 (`tofu` and the
  Terratest-compatible `terraform` alias). Mounted module source remains
  separate from disposable state, private test auth is transparent, and the
  dashboard provides a copyable command without a remote execution API.
- GitHub Actions, GitLab CI, and Jenkins templates.
- A raw-HTTP conformance matrix covering all 28 registered services and
  generating `tests/conformance/report.json` plus the public score table.

### Phase 2 team foundations

- Password login, admin bootstrap, OIDC authorization-code flow with RS256
  JWKS verification, signed sessions, users, deployment RBAC, expiring hashed
  API tokens, and dashboard login/token management.
- Versioned, shareable state pods with download/upload, locks, SQLite and
  PostgreSQL snapshot paths, CLI management, and admin-only force actions.
- Chaos rule CRUD, provider interception, namespace matching, latency/error
  injection, deterministic clock, dashboard controls, and Terratest helpers.
- Helm chart, raw Kubernetes manifests, shared-PostgreSQL topology, HPA
  configuration, non-root container policy, and multi-architecture build
  support.
- Signed ed25519 license files and CLI issue/verify tooling. Enforcement is
  intentionally informational until the 1.0 commercial-gating slice.

## 0.4 delivered

### True workspace isolation

- Named workspace metadata, owners, members, workspace-local roles, and
  per-service permissions.
- Workspace-scoped core registry, service configuration, links, request log,
  audit log, Terraform import/export, pods, pod versions/locks, chaos rules,
  deterministic clocks, and API tokens.
- Every AWS, Azure, and GCP state table and handler now reads/writes through
  request workspace context. Identical cloud resource names can coexist in
  different workspaces.
- GCP Pub/Sub gRPC receives the same workspace isolation as HTTP.
- Workspace deletion transactionally purges all scoped state and cannot
  delete `default`.

### Strict access and audit boundary

- When auth is enabled, external SDK HTTP/gRPC calls require a workspace-bound
  Nimbus token; same-origin dashboard HTTP calls may use their signed login
  session. There is no anonymous provider-auth bypass.
- `X-Nimbus-Token` is separate from cloud `Authorization`, preserving AWS
  SigV4 and native provider credentials.
- Browser/admin and dashboard-provider requests require explicit
  `X-Nimbus-Workspace` for scoped paths. Tokens cannot switch away from their
  bound workspace.
- Effective authorization combines deployment role, workspace membership and
  role, workspace service permission, token role, and optional token service
  scopes.
- Denied mutating HTTP and gRPC calls are audited with identity, workspace,
  service, status, session/request correlation, and redacted/omitted bodies.
- `nimbus proxy` injects Nimbus headers for SDKs that cannot add custom
  metadata while preserving cloud authorization headers.

### Workspace operations and dashboard

- `nimbus workspace list|create|delete|current` CLI.
- Global dashboard workspace selector with cache-safe reload behavior.
- Workspace page for create/edit/delete, type-to-confirm destruction, active
  workspace selection, membership/role management, and all-service permission
  toggles.
- Token page workspace binding and comma-separated service scopes, with role
  choices constrained by the caller.

### Clocks, pods, and upgrade safety

- Deterministic clocks are isolated per workspace; operational security,
  migrations, license checks, and lock expiry stay on wall time.
- State pods capture and restore only the active workspace and retain immutable
  versions.
- SQLite creates a timestamped `*.pre-workspaces-*.bak` before the first
  maintenance migration.
- Legacy core and provider rows migrate into `default`; composite keys and
  indexes are rebuilt transactionally and idempotently.

### Completed verification gate

- Full Go package test suite passes in the Docker test target, including the
  CLI proxy regression that proves AWS SigV4 is preserved while Nimbus token,
  workspace, and session headers are injected.
- Dashboard clean production build passes (44 transformed modules).
- Public-site unit tests and clean production build pass with both new
  canonical documentation pages in the generated route set.
- Full-stack isolation coverage creates duplicate S3, Azure Blob, GCS, and
  Pub/Sub resources in two workspaces, freezes distinct clocks, verifies
  read/write and RBAC boundaries, then deletes one workspace and proves the
  other remains intact.
- Migration tests cover legacy data preservation, automatic SQLite backup,
  composite keys, secondary-index preservation, and rerun idempotence.
- Auth tests cover invalid owners/members/services, workspace-admin actions,
  disabled services, scoped tokens, denied-mutation audit, and HTTP/gRPC
  enforcement.
- Live PostgreSQL 16 gates pass for legacy core migration, legacy provider
  migration, idempotent reruns, concurrent application startup under an
  advisory migration lock, and the complete HTTP/gRPC workspace-isolation
  suite.
- The canonical OpenAPI document parses as YAML, resolves every local schema
  reference, and matches the runtime-embedded bytes.
- The built release image passes `scripts/verify-runtime-smoke.sh`: health and
  version, embedded dashboard deep-link, OpenAPI delivery, admin login,
  workspace creation, scoped token creation, native S3 traffic, select-all
  backend deletion, workspace purge, and immediate token revocation.

## 0.5 delivered

### Test sessions and CI previews

- Persisted, workspace-local test sessions with explicit
  `running` → `passed|failed|canceled` transitions, caller metadata, retention,
  cleanup, immutable baseline/final topology snapshots, and request/audit
  correlation through `X-Nimbus-Session`.
- Session REST API, dashboard list/detail/deep-link views, and
  `nimbus session list|start|show|finish|evidence|delete|cleanup` commands.
- `nimbus test --evidence` now creates and finishes its own session while
  preserving child exit/timeout/signal behavior. The authenticated proxy
  injects token, workspace, and session headers without replacing native cloud
  authorization.
- Evidence downloads are deterministic tar-gzip archives containing a
  manifest, requests, audit records, topology diff, SARIF findings, and JUnit.
- `nimbus preview create|destroy` provisions short-lived workspace/token/session
  boundaries on a shared Nimbus instance, supports fixture seeding and env-file
  output, and revokes state on teardown. The GitHub Actions template covers
  create/update, stable dashboard links, evidence upload, and close cleanup.
- Shared-instance conformance runs 12 parallel workspaces with identical S3
  names and proves resource bodies, registry rows, sessions, and credentials do
  not cross-contaminate.

### AWS P1 expansion

- Seven AWS supported subsets are now registered: ECR, KMS, SSM Parameter
  Store, EventBridge, Kinesis, CloudWatch Metrics, and Step Functions. The
  current catalog is 21 AWS + 7 Azure + 7 GCP = 35 services.
- Each service speaks its native AWS JSON or Query protocol, persists
  workspace-local state on SQLite/PostgreSQL, registers dashboard resources,
  exposes a quick-create action, and has routing, lifecycle, error-shape, and
  raw-HTTP conformance tests.
- ECR covers repository/image metadata; KMS covers symmetric key/alias and
  AES-GCM data operations; SSM covers parameter lifecycle/history; EventBridge
  covers buses/rules/targets/event receipts; Kinesis covers deterministic
  one-shard streams and records; CloudWatch covers metric ingestion/query; Step
  Functions covers deterministic state-machine/execution lifecycle/history.
- Terraform import/export maps ECR repositories, EventBridge rules, Kinesis
  streams, and Step Functions state machines. Offline pricing includes every
  new registry resource type. Sensitive KMS material and SSM parameter values
  remain outside generic registry/evidence metadata.

### Completed verification gate

- `docker build --target test` passes the full Go suite, including CLI,
  sessions, shared-instance isolation, all provider packages, Terraform, and
  conformance. The generated score is 35 services, 154 passed operations, 0
  failures, and 4 explicitly documented Docker-only skips. `go vet ./...`
  also passes under the pinned Go 1.23 toolchain.
- Dashboard unit tests pass 4/4 and its clean production build passes; the
  independent public site passes 5/5 canonical-doc/boundary tests and a clean
  production build with the new test-session page bundled from `docs`.
- Live PostgreSQL 16 gates pass for legacy core/provider migration, concurrent
  migration locking, app workspace isolation, and creation of all 13 tables
  owned by the seven new AWS services.
- The canonical OpenAPI document parses and resolves through the Go suite. It
  includes the complete session API and shared
  workspace/session header contracts.
- The `0.5.0` Helm chart passes both `helm lint` and a render with ingress and
  autoscaling enabled; raw Kubernetes and chart image tags match the release.
- The `0.5.0` release image passes the enhanced packaged-runtime smoke with
  auth and strict provider auth enabled: exact version/provider counts, all 35
  services enabled, embedded dashboard/OpenAPI, workspace/scoped token, native
  S3 and ECR traffic, correlated terminal session, six-file evidence archive,
  selected-resource bulk deletion, workspace purge, and token revocation.

## 0.6 delivered

### Platform and operations

- A standalone `nimbus-operator` reconciles `NimbusInstance`,
  `NimbusWorkspace`, `NimbusSnapshot`, and `NimbusChaosRule` resources. The
  four CRDs, RBAC, deployment, raw manifests, optional Helm installation, and
  operator tests are included; the runtime image carries the operator binary.
- A durable PostgreSQL/SQLite-backed cluster event bus invalidates chaos rules
  and workspace clock caches across replicas. The request SSE endpoint tails
  shared durable request rows, so a client connected to one replica observes
  traffic handled by another.
- `/api/v1/ready` reports migration and database readiness independently from
  liveness. `/metrics` exposes Prometheus request, error, latency, resource,
  readiness, and build information; optional OTLP/HTTP tracing exports gateway
  spans without changing the dependency policy.
- `/api/v1/analytics/requests` and the dashboard Observability page aggregate
  volume, errors, latency, providers, services, operations, status codes, and
  time buckets for the active workspace.
- `X-Nimbus-Region` and `X-Nimbus-Partition`, plus AWS SigV4 inference, drive
  region/partition-qualified state for commercial AWS, GovCloud, and China.
  Discovery and resource metadata expose location explicitly.
- EventBridge schedules use the deterministic workspace clock and durable
  compare-and-swap claims, so due schedules execute once across multiple
  replicas. Published scaling, operator, observability, multi-region, load,
  recovery, and HA verification guides cover operation and failure handling.

### AWS P2-P3 expansion

- P2 delivers API Gateway v1, API Gateway v2, ELBv2, Route53, CloudFront, ACM,
  Auto Scaling, and CloudFormation supported subsets.
- P3 delivers DynamoDB Streams, Firehose, SES, SESv2, MSK, Glue, Athena, EBS,
  EFS, EMR, ElastiCache, and OpenSearch supported subsets.
- The catalog is now 41 AWS + 7 Azure + 7 GCP = 55 services. All 20 new
  services have durable workspace-local registry lifecycle, location-aware
  discovery, raw protocol/conformance coverage, and dashboard catalog entries.
- Terraform import/export maps the resource-owning P2-P3 types, including
  region/partition-qualified IDs; registry-only types avoid unsafe writes to
  native service tables. DynamoDB Streams remains table-owned rather than a
  standalone Terraform resource. Static pricing covers every new registry
  type and is guarded by a coverage test.

### Completed verification gate

- `docker build --target test` passes the entire Go matrix, now explicitly
  including `tests/performance/`, operator, cluster, observability, all provider
  packages, Terraform, cost, Terratest, and conformance. `go vet ./...` passes
  with the pinned toolchain.
- Conformance reports 55 services, 214 passed operations, 0 failures, and 4
  explicit Docker-only skips. Dashboard tests/build and independent public-site
  tests/build pass in clean Node containers; the canonical OpenAPI document
  matches the runtime embedding.
- Live PostgreSQL 16 gates pass legacy core/provider migration, concurrent
  advisory-locked startup, full workspace isolation, generated chaos-rule IDs,
  and two-replica shared-state operation.
- `scripts/verify-ha.sh` passes shared request streaming, registry and metrics
  visibility, notification-driven chaos invalidation, deterministic clock
  propagation, frozen timestamps, and cross-replica bulk cleanup. The script
  cleans stale shared controls so interrupted runs are repeatable.
- The authenticated load gate completes 5,000 provider calls at concurrency
  64 with zero failures: about 700 requests/second, p50 85.8 ms, p95 154.1 ms,
  and p99 202.5 ms against a 750 ms p95 ceiling, with readiness green before
  and after.
- Helm 3.17 lint and a CRD-inclusive render pass with three replicas, external
  PostgreSQL, HPA, operator, and existing Secrets. The `0.6.0` packaged image
  is 24,113,425 bytes, embeds dashboard/CLI/operator, reports the exact version,
  and passes the enhanced authenticated runtime smoke for all 55 services,
  multi-region discovery, analytics, evidence, and cleanup.

## 1.0 delivered

### Identity and directory lifecycle delivered

- Passwords now use a versioned Argon2id envelope (64 MiB, three iterations,
  parallelism two, random salt). Existing iterative SHA-512 credentials remain
  usable and upgrade atomically after the next successful password login.
- Signed SAML 2.0 service-provider login includes IdP metadata URL/file
  loading, shared persisted SP credentials, RSA-SHA256 AuthnRequests,
  signature/audience/time/request validation, cross-site POST correlation,
  assertion replay rejection, configurable identity/group attributes, and an
  opt-in IdP-initiated mode.
- SCIM 2.0 exposes authenticated discovery plus paginated/filterable User and
  Group create/read/replace/patch/delete lifecycles with SCIM content/error
  envelopes. Deprovisioning immediately invalidates sessions and owned tokens,
  removes memberships/claims, and retains the durable identity for
  reactivation and audit continuity.
- OIDC, SAML, and SCIM subjects are linked through one external-identity
  schema. Current external groups are reconciled and evaluated dynamically;
  exact provider or wildcard mappings may grant a deployment role, a
  workspace role, or both. Claim/mapping removal takes effect on the next
  request, and token privilege is capped by its owner's current effective
  role.
- Dashboard login renders independent OIDC and SAML choices. Settings now
  shows configured identity capabilities, SAML metadata/SCIM URLs, and an
  admin-only group-mapping create/list/delete surface with dark-mode support.
- Canonical [enterprise identity documentation](https://github.com/nimbus-all-cloud/site/blob/main/docs/identity.md), team/API/
  architecture updates, public-site navigation, and the canonical OpenAPI document cover
  the operational, security, upgrade, and endpoint contracts.

### Completed identity verification gate

- The complete Go suite passes across all packages, including conformance,
  performance, operator, every provider, Terratest, and the new auth cases;
  `go vet ./...` is clean.
- Auth coverage includes Argon2id/legacy verification, file-backed SQLite
  backup + `auth/005` upgrade/backfill/idempotence, signed in-process SAML,
  assertion replay, HTTPS `SameSite=None` correlation cookies, OIDC group
  claims, SCIM discovery and user/group lifecycle, dynamic grant/revocation,
  deactivation, deleted-owner token rejection, and identity cleanup.
- Live PostgreSQL 16 passes the authenticated full-stack workspace/isolation
  gate and the dedicated enterprise migration/lifecycle test: all six new
  identity tables, migration ledger, external subject/group reconciliation,
  combined deployment/workspace mapping, Argon2id persistence, and immediate
  token revocation.
- Dashboard tests pass 5/5 and a clean Node 22 production build transforms 47
  modules. The independent public site passes 5/5 canonical-doc/boundary tests
  and builds 58 modules including the identity guide.
- The canonical OpenAPI source parses as YAML with 81 paths and 50 schemas;
  its runtime embedding is regression-checked for the
  SAML, SCIM, mapping, and active-user contracts.
- The production arm64 image builds successfully at 24,649,358 bytes. A live
  authenticated smoke passes health/catalog, login, combined group mapping,
  SCIM provisioning/group membership/discovery/deprovisioning, dashboard deep
  link, and embedded OpenAPI delivery.

### Governance and enterprise operations delivered

- Workspace policies now cover generic resource count, resolved HTTP/gRPC
  requests per wall-clock minute, projected monthly static cost, serialized
  registry storage, audit retention, and request-history retention. Zero is
  explicitly unlimited/retain forever.
- New resource/count/cost/storage admission runs in the same serialized
  registry transaction as the create. PostgreSQL takes a per-workspace
  advisory transaction lock, and the admitted cost is persisted before that
  lock is released. Existing resources remain updateable after a policy is
  lowered below current consumption.
- Legacy provider handlers compensate a quota-rejected native primary row and
  return a uniform HTTP 429 plus `X-Nimbus-Quota-Rejected: true`; gRPC returns
  `RESOURCE_EXHAUSTED`. Coverage spans AWS REST/S3, AWS Query/SQS, Azure Blob,
  and GCP Storage, with shared helpers for the remaining native table families.
- Provider mutation locks support path/resource scopes, owner metadata,
  bounded TTLs, owner bypass/release, and deployment-admin force release.
  HTTP returns 423 and gRPC `FAILED_PRECONDITION` before a blocked handler can
  mutate state.
- Durable daily metering aggregates provider/service calls, mutations,
  failures, transfer bytes, and latency. Chargeback adds workspace-hours,
  resource-hours, registry-storage byte-hours, and estimated avoided cloud
  cost with bounded JSON/CSV exports.
- Hourly/manual compliance retention transactionally removes eligible audit
  and request rows and keeps a per-workspace run ledger. Operational/security
  time is independent from the emulated deterministic clock.
- Deployment-admin SIEM destinations support JSON, JSON Lines, and CEF;
  HTTPS policy, write-only credentials, HMAC-SHA256 signing, durable cursors,
  database leases, delivery history, and exponential retry capped at five
  minutes. Delivery is explicitly at-least-once and does not follow redirects.
- `nimbus-support-v1` tar-gzip diagnostics expose configuration-presence,
  policy/usage/retention/SIEM status, migration state, resource counts, and
  audit envelopes while excluding credentials, identities' secrets, bodies,
  resource attributes, environment values, and emulated secret payloads.
- The embedded dashboard now exposes Governance policy/status, usage exports,
  owner-aware locks, retention runs, SIEM create/test/delete, and authenticated
  support download with effective-role controls and dark-mode styling. The
  canonical governance guide is built directly into the independent site,
  and the canonical OpenAPI document describes the full route/schema surface.

### Completed governance verification gate

- The clean Docker test target builds the dashboard and all three binaries,
  then passes every Go package including conformance, performance, providers,
  operator, CLI, Terratest, auth, app, and governance; `go vet ./...` is clean.
- SQLite coverage proves count/storage/projected-cost admission, exact
  create/update/delete lifecycle accounting, rate/metering, owner locks,
  retention, signed SIEM delivery, failure/backoff/success cursor behavior,
  support secret exclusion, and authenticated cross-provider compensation.
- Live PostgreSQL 16 passes simultaneous last-resource and last-projected-cost
  admission from two independent stores/engines. A fresh full app database
  also passes the authenticated AWS S3, AWS Query/SQS, GCP Storage, and Azure
  Blob compensation suite; its disposable database was removed after the run.
- Dashboard tests pass 6/6 and the clean production build transforms 48
  modules. The public site passes 5/5 boundary/canonical-doc tests and builds
  59 modules including the governance guide.
- OpenAPI parses as YAML with 93 paths, 147 unique operations, and 61 schemas;
  no schema references are missing and the root/embedded documents are
  byte-for-byte synchronized.
- The Linux arm64 runtime image builds at 24,842,411 bytes. The enhanced
  authenticated packaged-runtime smoke passes the Governance deep link and
  OpenAPI, quota rejection/native compensation, 423 lock/release, metering,
  retention ledger, live signed SIEM delivery, redacted support archive,
  resource cleanup, workspace purge, and token revocation.

### Fidelity capture, replay, and live replication delivered

- A single server-side sanitizer removes cloud/Nimbus authorization, cookies,
  signed query values, and secret-like JSON/form/XML/attribute fields before
  persistence. Text envelopes are bounded to 64 KiB; binary/unknown bodies
  retain only hash, size, content type, and omission metadata. Import and push
  paths sanitize again at the trust boundary.
- Workspace-local captures support provider/service/method/path filters for
  emulator traffic. The `nimbus capture` reverse proxy records read-only real
  cloud traffic by default, preserves native cloud authorization upstream,
  requires HTTPS except loopback, rejects credential-bearing base URLs, and
  sends only sanitized envelopes to Nimbus.
- Portable `nimbus-cassette-v1` export omits database/workspace/actor identity.
  Imports are revalidated and resanitized. Replay accepts stopped captures,
  targets Nimbus only, uses an unforgeable internal context, defaults to a new
  disposable workspace, persists a result for every interaction, and purges
  isolated state on all exit paths.
- Diffing compares exact status, selected safe headers, complete hashes for
  omitted bodies, normalized non-JSON text, and structural JSON. RFC 6901
  ignore pointers and unordered-array pointers are supported; persistence
  failure marks the run failed instead of silently losing evidence.
- Versioned `nimbus-inventory-v1` push and scheduled pull sources sanitize and
  validate a complete inventory before mutation. Terraform-mapped families
  hydrate native plus registry tables; other types remain registry-visible.
  Durable ownership, fingerprints, `skip`/`overwrite` conflict policy, and
  source-only prune protect local and differently owned resources.
- Pull replication requires HTTPS except loopback, disables redirects, pins
  the validated DNS address, rejects private/link-local/special-purpose
  targets by policy, and resolves write-only authorization environment values
  only for a request. Active push/pull work renews its 30-second database lease
  every 10 seconds; retry/backoff and bounded run/item evidence are durable.
- The Fidelity dashboard exposes role-aware capture, cassette, isolated
  replay/diff, source, inventory, and run workflows without rendering secrets.
  Viewers are read-only, developers manage captures and existing push-source
  inventories, workspace managers configure push sources, and deployment
  admins own pull sources.
- All eight additive fidelity tables are workspace-scoped on SQLite and
  PostgreSQL and are included in workspace deletion. Canonical API,
  architecture, scaling, team, testing, CLI, integration, and public-site
  documentation describe the feature and its safety boundaries.

### Completed fidelity verification gate

- The clean Docker test target rebuilt the dashboard and all three binaries,
  then passed every Go package: CLI, operator, conformance, performance,
  Terratest, app/auth/governance/fidelity, all providers, Terraform, and cost.
  `go vet ./...` is clean in the same pinned Go 1.23 toolchain.
- Sanitizer/cassette/replay/replication regressions cover credential removal,
  ownership-free export, import resanitization, forged replay-header
  resistance, isolated cleanup, structural diffing, diff-storage failure,
  strict inventory lengths/control characters, conflict/prune, redirect and
  special-address denial, authorization-reference redaction, and lease
  renewal. CLI coverage proves native upstream authorization is preserved
  while only the sanitized envelope is posted and unsafe mutations/transports
  are refused.
- Live PostgreSQL 16 creates all seven tables and passes two independent
  stores/engines, database lease exclusion, shared sanitized inventory, and
  redacted source reads. The disposable gate database was removed afterward.
- Dashboard tests pass 7/7 and the clean embedded production build transforms
  49 modules. The independent public site passes 5/5 canonical-doc/boundary
  tests and a clean Node 22 production build transforms 60 modules including
  the Fidelity guide.
- The canonical OpenAPI document parses with 108 paths,
  168 unique operations, 77 schemas, and 333 local references with no missing
  schema target. Cassette metadata has a distinct ownership-free schema.
- The final Linux arm64 development runtime image is 25,089,430 bytes. Its
  authenticated packaged smoke passes all 55 services, dashboard/OpenAPI,
  sanitized S3 capture, stopped-cassette isolated replay with a matched diff,
  disposable-workspace purge, registry-only push replication, secret
  redaction, source-owned prune, the full governance workflow, and final
  workspace/token cleanup. Logs contain no fidelity errors.

### Signed distribution and enforceable licensing delivered

- Backward-compatible signed license payload v2 adds a license ID, issued
  time, signed 0–30-day offline grace, and explicit feature overrides while
  preserving verification of existing v1 envelopes. Tier defaults cover Team
  collaboration and Enterprise identity, governance, fidelity, HA, operator,
  and offline-delivery entitlements.
- `NIMBUS_LICENSE_ENFORCEMENT=off|warn|enforce` keeps existing deployments
  open by default. One central admin/extension boundary applies feature and
  named-workspace limits. Community provider/core behavior stays available;
  warn mode adds response diagnostics; enforce mode returns a stable HTTP 402
  contract for unentitled commercial mutations.
- Expiry is state-safe: an authentic signed grace retains entitlements, and
  post-grace deployments keep reads, exports, authentication recovery, and all
  DELETE cleanup paths while blocking paid mutations. License failures never
  delete, encrypt, or hide customer state.
- `GET /api/v1/license` and the Settings license panel expose the effective
  tier, state, grace, workspace cap, enforcement mode, read-only state, and
  feature set without returning a license path, signature, or secret.
  `nimbus license issue|verify` supports v2 fields, overrides, and grace.
- HA, operator, and offline startup declarations are checked against their
  Enterprise entitlements when enforcement is enabled. Air-gap mode cannot
  silently start as Community, and the operator refuses an unentitled target.
- `nimbus bundle create|verify|keygen` implements deterministic
  `nimbus-airgap-v1` tar-gzip delivery. A separately trusted Ed25519 key signs
  `SHA256SUMS`; verification streams all artifacts, rejects unsafe/unlisted
  entries, and cross-checks the manifest, SPDX 2.3 inventory, and in-toto/SLSA
  provenance subjects without extraction or network access.
- Release assets build per-platform standalone server/CLI/operator binaries,
  emulator/site image archives, a Helm chart, docs/OpenAPI, license, installer,
  support schedule, and offline Compose deployment. Helm air-gap mode requires
  a license Secret and preloaded images; Compose persists its license/install
  files, uses `pull_policy: never`, an internal network, and no Docker socket.
- Registry release helpers require immutable image digests and generate
  package-level Syft SBOMs plus Cosign signatures/attestations. Public support,
  security, commercial support-template, intake, and marketplace-readiness
  files clearly separate repository readiness from an actual listing or
  binding customer SLA.

### Completed distribution verification gate

- The full Go suite, `go vet ./...`, and `go build ./...` pass. Focused tests
  cover v1 compatibility, v2 issue/verify, modes, entitlements, signed grace,
  read-only expiry, cleanup, invalid files, workspace caps, bundle round-trip,
  concurrent cap serialization, deterministic bytes, trust-root mismatch,
  corruption, unsafe paths, normalized executable modes, changing source
  artifacts, metadata cross-checks, CLI behavior, middleware, and operator
  startup.
- The clean Docker test target rebuilds the embedded dashboard and all three
  binaries, then passes every package. Dashboard source tests pass 8/8 and its
  clean Node 22 production build transforms 50 modules, including the license
  status surface.
- Fresh CGO-free cross-builds of the server, CLI, and operator pass for both
  advertised bundle targets: `linux/amd64` and `linux/arm64`.
- The independent public site passes 7/7 deployment/boundary/navigation tests,
  builds 62 modules, and its hardened Nginx image serves health and the new
  air-gap documentation deep link.
- The canonical OpenAPI document remains synchronized. Helm lint and normal/
  air-gap renders pass; missing air-gap license Secrets and invalid
  enforcement values fail at template time. Offline and public-site Compose
  files validate, and all release shell scripts pass syntax validation.
- Live PostgreSQL 16 passes the full workspace-isolation clock/deletion gate
  plus the commercial runtime boundary. The disposable database was removed
  after verification.
- A fresh production image reports a Community license with an empty feature
  list, serves the embedded dashboard, and accepts Community S3 mutations. In
  enforce mode it still accepts S3 while returning structured 402 for an
  Enterprise governance mutation; `NIMBUS_OFFLINE=1` without
  `enterprise.airgap` exits immediately with a sanitized error.

### Stable extensibility delivered

- `sdk/plugin/v1` is a public, internal-package-free Go SDK with a stable
  `nimbus.plugin/v1` manifest/request/response/event contract and typed gRPC
  client/server adapters over language-neutral protobuf `Struct` messages.
- `NIMBUS_PLUGIN_CONFIG` loads required or optional out-of-process services.
  TLS is the default; insecure transport is restricted to loopback/Unix
  development endpoints. Manifest pinning, duplicate rejection, bounded
  requests/timeouts, sanitized errors, and graceful connection shutdown are
  enforced before traffic is accepted.
- Built-in and custom-provider plugins participate in normal routing,
  authentication, workspace, service toggles, governance, fidelity, chaos,
  request/audit/metrics, event delivery, and dynamic service discovery.
- Workspace-scoped durable events record completed provider/plugin mutations
  plus readiness/shutdown lifecycle. Webhooks support filtered subscriptions,
  write-only environment secret references, HMAC-SHA256 signatures,
  at-least-once leased delivery, capped exponential retry, inspection, and
  explicit redelivery.
- Workspace managers can persist bounded OpenAPI 3.x JSON contracts and serve
  deterministic examples/schema-generated responses under `/mock/{name}`.
  Path templates, method handling, local references, persistence, restart,
  RBAC, workspace isolation, and Team entitlements are covered.
- Perfect completed replay evidence can be explicitly promoted with
  `reviewed=true` into a durable `nimbus-conformance-fixture-v1` document.
  Volatile identity/time/duration fields are excluded; imperfect evidence is
  rejected and fixture reads/exports/deletes remain workspace-scoped.

### AWS P4-P5 and gRPC fidelity delivered

- P4 adds Cognito, AppSync, Cloud Map, AppConfig, Backup, CloudTrail, Config,
  Resource Groups, Cloud Control API, Inspector2, Organizations, and Account.
- P5 adds Bedrock, IoT, Scheduler, Transfer Family, Batch, Aurora DSQL, RDS
  Data API, S3 Tables, S3 Files, and Classic WAF.
- All 22 registrations expose a canonical native-shaped create/get-or-
  describe/list/delete (or statement-receipt) subset with region/partition-
  qualified state, workspace isolation, service toggle, registry/Terraform,
  pricing, dashboard quick-create, routing, and conformance coverage.
- The catalog is 63 AWS + 7 Azure + 7 GCP = 77 services. Conformance records
  300 passing operations, zero failures, and four documented Docker-only
  skips.
- Firestore exposes the official `google.firestore.v1.Firestore` gRPC subset
  over the REST state. KMS exposes a documented Nimbus-only
  `nimbus.aws.kms.v1.KMS` gRPC compatibility subset because AWS publishes no
  KMS gRPC service.

### Completed 1.0 release verification gate

- `go test ./...`, `go vet ./...`, and `go build ./...` pass under Go 1.23.
  Focused race-detector runs pass for the public plugin SDK, plugin manager,
  events/webhooks, OpenAPI mocks, fidelity, AWS, GCP, and gateway packages.
- The clean Docker `test` target runs the dashboard tests and production build,
  builds the server, CLI, and operator, and passes every Go package including
  the public SDK. The pinned Node 22 dashboard gate reports 16 passing tests
  and one intentional live-integration skip, then builds 50 modules.
- The independent public site passes all seven deployment, canonical-doc, and
  boundary checks, builds 66 modules, and produces its hardened Nginx image.
- Conformance covers all 77 registered services with 300 passing operations,
  zero failures, and four explicit Docker-only skips. The canonical OpenAPI
  document parses with 123 paths and 94 schemas after
  the Terraform validation contract was added.
- Helm 3.17 lint plus normal PostgreSQL/HPA, operator, and air-gap renders pass.
  Application, public-site, and offline Compose files validate; release shell
  scripts pass syntax checks; fresh CGO-free `linux/amd64` and `linux/arm64`
  builds pass.
- The production arm64 image is 25,637,857 bytes and reports `1.0.0`. Its full
  authenticated SQLite smoke passes the 77-service catalog, dashboard and
  OpenAPI delivery, workspace/token/session lifecycle, native AWS requests,
  evidence, select-all deletion, governance, fidelity, replication, support,
  and cleanup workflows.
- An explicit persisted upgrade starts the `0.6.0` image, creates an S3 bucket,
  then starts `1.0.0` over the same SQLite data directory. The bucket remains,
  the catalog grows from 55 to 77 services, and the new plugin, event, mock,
  and fixture APIs are available after additive migration.
- A fresh PostgreSQL 16 deployment applies all 58 migrations and passes the
  same packaged-runtime smoke. The new event/webhook, OpenAPI mock, and
  fidelity-fixture tables exist; events persist; and a live OpenAPI mock can
  be created, listed, served, and deleted through the authenticated API.
- The documented disposable local HA Compose topology passes shared feeds,
  cache/clock propagation, resource visibility, metrics, and cleanup. Its
  Dockerized 5,000-request gate completes with zero failures at about 794
  requests/second and 241.8 ms p95 against a 750 ms ceiling.
- All containers, PostgreSQL data, SQLite upgrade data, and session cookies
  created solely for these release checks were removed after verification.

### Post-1.0 Terraform import safety delivered

- `POST /api/v1/terraform/validate` now performs a read-only preflight against
  the importer registry and reports every module-aware resource address as
  supported, unsupported, or ignored, with provider, instance count, reason,
  and Nimbus target mapping.
- Terraform import responses embed the authoritative validation report,
  structured skipped-resource details, ignored counts, and ordered safe
  diagnostics. Server logs record validation/import lifecycle and failures
  without logging state attributes or secrets.
- The dashboard now requires review and explicit confirmation before applying
  the supported subset, blocks all-unsupported imports, renders the import log,
  and safely normalizes the `skipped` array that previously caused a blank
  React page when a state contained types such as `github_repository`.
- Backend and dashboard regressions cover mixed supported/unsupported/ignored
  state, read-only validation, secret-free logs, response normalization, and
  the validation-before-import workflow.

### Post-1.0 Kubernetes container runtime correction delivered

- EKS, AKS, and GKE now use one shared K3s lifecycle with the child container
  explicitly privileged for cgroup/runtime management. The Nimbus emulator
  container itself does not require privilege beyond its existing Docker
  socket access.
- The default image is pinned to `rancher/k3s:v1.34.1-k3s1` and may be
  redirected to an approved mirror with `NIMBUS_K3S_IMAGE`.
- A cluster is marked non-simulated only after Docker reports the
  in-container Kubernetes `/readyz` healthcheck as healthy. Exit, unhealthy,
  and timeout paths include bounded health/container diagnostics, remove the
  failed child, and retain the provider's simulated fallback endpoint.
- Unit tests cover the privilege/image/health contract; the opt-in Docker
  regression and EKS/AKS/GKE conformance paths pass on Docker Desktop with
  cgroup v2. Docker-unavailable conformance remains at 300 passing operations,
  zero failures, and now five explicit Docker-only skips because GKE has the
  same real-child assertion as EKS and AKS.

### Post-1.0 persistent-container dashboard deletion correction delivered

- Admin deletion is now wired to optional `gateway.ResourceDeleter`
  implementations discovered per application instance. The request context
  is preserved, so provider cleanup uses the same authenticated workspace as
  the registry operation without global cross-instance callbacks.
- EKS single/select-all deletion stops and removes its K3s container and
  cascades node groups/add-ons. AKS and GKE stop/remove their K3s containers
  and delete their workspace-scoped primary-table rows. Only after those
  operations succeed does the admin API remove registry and topology state.
- RDS, Azure Functions, and Cloud SQL use the same contract for their
  persistent database/custom-image children and workspace-scoped primary
  rows. Lambda needs no hook because each invocation already removes its
  short-lived child before returning.
- Teardown errors return a visible per-resource failure and retain registry
  state for retry. An already-absent Docker child is treated idempotently as
  cleaned up.
- Fast app/provider regressions cover simulated single and bulk cleanup. The
  opt-in live Docker regression creates EKS, RDS, AKS, Cloud SQL, and GKE
  children, exercises single and bulk endpoints, then confirms all five
  container IDs are absent from Docker. Function App provider-row cleanup is
  covered in simulated mode; configured custom-image teardown uses the same
  lifecycle path.

### Post-1.0 complete provider-state dashboard deletion delivered

- The app now binds a provider-level `gateway.ServiceResourceDeleter` fallback
  for every built-in service that does not need a specialized external-runtime
  lifecycle. The request context and workspace are preserved, and concrete
  `ResourceDeleter` implementations continue to take precedence.
- AWS cleanup covers all primary-table registry types and cascades S3
  multipart/object data, SQS messages, SNS subscriptions, DynamoDB items,
  secret versions, log streams/events, Lambda invocations, ECR images,
  EventBridge targets, and Kinesis records.
- Azure cleanup cascades Blob blocks/blobs and Key Vault secrets/keys, and
  clears resource-group, network, and registry primary rows. GCP cleanup
  cascades GCS objects, Pub/Sub subscriptions/messages plus child
  registry/topology state, Firestore collection documents, Secret Manager
  versions, and Cloud Run primary rows.
- A Docker-independent app regression creates nested S3, Azure Blob, GCS,
  Pub/Sub, and Firestore resources over real provider APIs, bulk-deletes their
  dashboard IDs, and asserts every primary, child, registry, and link row is
  gone. Specialized simulated and live-Docker regressions remain in place.

### Post-1.0.1 authenticated dashboard creation correction delivered

- HTTP provider authentication now recognizes signed dashboard Bearer/cookie
  sessions as well as workspace API and embedded-proxy tokens. Session calls
  retain workspace membership, effective-role, service-enable and read-only
  enforcement; an invalid explicit `X-Nimbus-Token` cannot fall back to a
  browser cookie.
- The process-wide HTTP boundary assigns a request ID before authentication and
  returns it to the browser. Safe 4xx summaries emit at WARN, 5xx summaries at
  ERROR, and provider authorization denials include a credential-free cause and
  remediation context.
- Quick Create errors decode JSON and provider REST-XML responses and display
  the request ID. Full-stack tests create S3, Azure Blob, and GCS resources with
  dashboard sessions, and the final-image dashboard smoke exercises the same
  authenticated three-provider path.
- Root-cause and prevention evidence is retained in
  [Bug history](bug-history.md).

### Post-1.0.1 interactive dependency topology delivered

- The dashboard topology now uses a deterministic layered layout for connected
  resources and centered packing for independent components. Rectangular
  spacing prevents the node collapse and label overlap of the former
  force-layout implementation.
- Provider-colored resource cards show service/type and connection counts;
  arrows are clipped to card boundaries and carry readable relationship
  labels. Selecting a card highlights its graph neighbourhood and describes
  incoming and outgoing relationships in an inspection panel.
- Cards support mouse/touch drag, keyboard arrow movement, double-click
  per-card reset, and complete **Auto layout** restoration. Manual positions
  remain stable across polling refreshes for resources still in view.
- Dashboard regressions cover disconnected-node spacing, deterministic
  ordering, directed layering, dangling/duplicate edge handling, drag bounds,
  edge geometry, and relationship labels. The pinned Node 22 production build
  passes without introducing a graph-library dependency.

### Post-1.0.1 multilingual web experience delivered

- The independent public site and embedded dashboard now use pinned
  `i18next`/`react-i18next` integrations with English, Brazilian Portuguese,
  German, Spanish, Simplified Chinese, Japanese, French, Korean, and Russian
  catalogs. Each build owns its catalog so the emulator image does not acquire
  the public-site source tree or deployment dependency.
- A reusable, accessible React language menu sits beside every theme control,
  including the pre-authentication login page. It exposes menu/radio semantics,
  native language names, the current choice, outside-click and Escape closure,
  and compact placement in constrained headers.
- That menu is now the single dropdown implementation for the whole dashboard:
  all 23 former native selects across Resources, Services, workspaces, tokens,
  observability, sessions, identity, governance, fidelity, chaos, and Settings
  use the same styling and interaction contract. It supports checkmarked
  selection, grouped and disabled options, Arrow/Home/End navigation, focus-safe
  Tab behavior, and portal positioning that avoids clipped cards and viewport
  overflow.
- A supported browser locale is detected on first use. Explicit selection is
  stored under the common `nimbus-language` key, synchronized through browser
  storage events, reapplied across reloads, and reflected in the document
  `lang` attribute. English is the deterministic fallback for unknown locales
  or blocked storage.
- The public landing experience, route failures, copy/theme controls, docs
  navigation and deployment notices are localized. Dashboard navigation,
  login, Resources, interactive Topology, and core Settings workflows include
  localized content, status/confirmation feedback, date formatting, and
  accessibility labels. Cloud brands, service/resource identifiers, raw API errors, CLI
  commands, payloads, and canonical public Markdown stay unchanged to preserve
  protocol and support fidelity.
- Separate site/dashboard regressions pin the exact locale set, normalization,
  storage precedence, representative catalog coverage, accessible menu
  behavior, and placement beside theme controls. A dashboard-wide audit also
  rejects native selects and pins all 28 shared dropdown usages. Both frontend
  source suites pass before production container builds.

### Post-1.0.1 Terraform module marketplace delivered

- The embedded dashboard now has a **Module Marketplace** for the public
  Terraform Registry. Catalog requests require Registry `verified=true` and a
  second, explicit cloud-publisher allowlist: `aws-ia` for AWS, `Azure` for
  Azure/azurerm, and `GoogleCloudPlatform` or
  `terraform-google-modules` for Google Cloud. Verified third-party partners
  are excluded fail-closed.
- Users can filter and search modules, choose an exact version, inspect
  Registry-declared inputs/resources/providers, supply typed required inputs
  plus optional JSON, and start one automatic validation from the same page.
- Users can also paste a public `registry.terraform.io` module page for any
  AWS, Azure, or Google Cloud publisher they own or trust. The backend accepts
  no other scheme, host, port, source type, or cloud system; resolves `latest`
  to a canonical exact version; labels Registry verification separately from
  Nimbus curation; and does not add the module to the curated catalog.
- Metadata resolution is read-only. An uncurated module cannot reach an execution engine
  unless the UI/API supplies a per-run `acknowledge_untrusted_code=true`; the
  dashboard resets the acknowledgement on module/version changes and explains
  the bubblewrap sandbox boundary and its limits.
- Each validation can select bundled OpenTofu or bundled HashiCorp
  Terraform (1.16.3, the default; operator-overridable with a verified binary).
  A read-only engine endpoint probes self-reported product identity/version;
  the API accepts only `opentofu`/`terraform` identifiers, never executable
  paths, and the report records the exact engine/version. Any operator-supplied
  Terraform binary is enabled only when it identifies as
  HashiCorp Terraform (and remains the operator's provenance responsibility), so the
  image's
  `terraform -> tofu` Terratest compatibility symlink cannot be mislabeled.
- The selected engine and automatic authenticated `nimbus proxy` run
  `init -backend=false`, `validate`, refresh-disabled `plan`, and `show -json`
  in a timeout-bound disposable non-root workspace. There is no apply path.
  Cloud credentials are not inherited; validations are serialized and
  provider plugins are cached in the disposable workspace by default.
  Operators can set `TF_PLUGIN_CACHE_DIR` to opt into a reusable cache on a
  filesystem sized for their providers.
- Results distinguish `passed`, `incompatible`, and `failed`; include planned
  action counts, Nimbus Terraform mappings, supported/unsupported/local
  resources, simplified monthly USD prediction, bounded redacted stage output,
  structured logs, and downloadable JSON evidence. Input values and plan
  attributes are not persisted in the report or structured server logs.
- The catalog API caches each cloud for 15 minutes and can serve a marked
  last-known-good result during a Registry outage. Module detail fetches and
  first-time artifact downloads still require internet access.
- Backend policy, catalog filtering, strict Registry-link parsing, custom trust
  acknowledgement, engine identity/selection, input validation, runner,
  redaction, plan analysis, API routing, dashboard behavior, OpenAPI, public
  usage guidance, Compose, and Kubernetes runtime wiring have regression
  coverage. Signed private/offline catalogs, immutable module digests, and
  workspace validation history are now delivered. Engine commands (`init`,
  `validate`, `plan`, `show -json`) additionally run inside a bubblewrap
  user/PID/IPC/UTS/cgroup namespace sandbox when available
  (`NIMBUS_MARKETPLACE_SANDBOX=auto` by default; `require` fails closed, `off`
  disables): unprivileged UID 10001, read-only engine/TLS/DNS binds, writes
  confined to the disposable workspace (including its default provider cache)
  or an operator-configured persistent plugin cache, scrubbed environment,
  and no `/proc`, with per-report `sandbox: bubblewrap|none` evidence. The
  packaged-image probe (`scripts/verify-marketplace-sandbox.sh`) runs in the
  release workflow, and the CI Go job installs bubblewrap to execute the
  isolation tests. Network-egress filtering, cgroup limits,
  provider mirror/lock automation, dual-engine comparison reports, and public
  longitudinal conformance scores remain ongoing roadmap items.
- The packaged-runtime live gate on 2026-09-11 retrieved 167 current official
  modules across the four allowed namespaces in two non-overlapping pages
  (100 + 67), rejected a verified third-party publisher with `403`, and
  completed all six stages for `registry.terraform.io/aws-ia/label/aws`
  `0.0.6` in 19.2 seconds. The mixed `aws-ia/mwaa/aws` `0.0.8` preflight
  identified 1 mapped and 11 unmapped declarations and produced the expected
  $0.115/month simplified S3 estimate.
- The dual-engine packaged-runtime gate on 2026-09-11 first proved that the
  standard image reports bundled OpenTofu 1.12.6 as available while rejecting
  its `terraform -> tofu` symlink as HashiCorp Terraform. It then mounted a
  checksum-verified official Terraform 1.16.2 Linux/ARM64 executable read-only,
  detected both engines, and completed all six plan-only stages for
  `aws-ia/label/aws` `0.0.6` with `execution_engine=terraform` and the exact
  version recorded in 28.2 seconds. The unsupported `shell` engine identifier
  returned 400 before Registry access or execution.
- The custom-link packaged-runtime gate on 2026-09-11 accepted a copied
  `terraform-aws-modules/vpc/aws/latest?tab=inputs#usage` page, ignored its UI
  suffix, and pinned it to Registry version `6.7.2`. A forged Registry hostname
  and an unacknowledged plan each returned `400` before runner execution. After
  reviewing the exact source tag, the deliberately small unverified
  `clouddrove/labels/aws` `1.3.1` smoke completed all six plan-only stages in
  21.6 seconds with its warnings retained. It added zero catalog entries and
  live resources, and left zero temporary workspaces.

### Post-1.0 roadmap engineering slice delivered in source

- Stateful chaos now includes durable workspace-scoped ordered scenarios.
  Matching calls atomically consume named phases; each phase can pass through
  deterministically or return bounded latency/status/body/headers. Scenario
  state exposes current phase/call/total/completion, supports reset/enable/
  repeat/delete, heals after the final non-repeating phase, invalidates across
  replicas, and is managed from the Chaos dashboard and documented API.
- A maintained `tests/fuzz` corpus exercises AWS JSON/Query/REST-XML, Azure
  ARM, GCP REST, and malformed protocol input through the complete app. Normal
  tests replay every seed; a weekly/manual Go fuzz workflow mutates the corpus
  and uploads minimized regressions. Requests/replies are bounded and every
  iteration asserts that readiness survives.
- `internal/producttelemetry` is strictly opt-in and independent of
  Prometheus/OTLP. Binary, Compose, Helm, and Kubernetes defaults send nothing.
  Explicit opt-in requires a safe destination and 5m–168h interval; delivery
  has no redirects and contains only fixed-category aggregate provider/feature
  counts, version/runtime, period/uptime, and a random per-process ID. Paths,
  payloads, service/resource/workspace/user names, credentials, IPs, and hosts
  are excluded. The authenticated read-only API and Settings card show the
  exact payload preview/data policy and cannot enable telemetry.
- The original release-hardening target is one opt-in test: 32 concurrent real
  `nimbus test` processes become child-ready, eight parents are SIGKILLed, the
  remaining 24 finish, validated orphans are stopped, and `nimbus reap` must
  remove exactly eight workdirs with none left. A weekly/manual workflow owns
  this intentionally expensive gate.
- Marketplace validation now computes a canonical `sha256-tree-v1` source
  digest and persists redacted reports per workspace with configurable 90-day
  retention. The dashboard lists/reopens history. Self-contained expiring
  Ed25519 catalogs bind private/offline module metadata to reviewed relative
  source trees and their digests; signature, key, path, expiry, symlink, or
  content tampering fails startup. `offline` has no Registry fallback;
  `merge` combines signed and live entries. CLI keygen/sign/verify/digest,
  Compose overlay, Helm mounts/config, OpenAPI, and public guidance are present.
- `nimbus generate terratest` performs bounded static module inspection and
  writes plan-only, opt-in Go source plus generation metadata without
  overwriting by default. Optional AI sends only extracted names/types/
  resources/outputs to an operator-configured HTTPS/loopback endpoint, accepts
  a bounded strict schema, and remains behind both human review and
  `NIMBUS_RUN_GENERATED_TESTS=1`.
- The image bundles checksum-pinned Terragrunt v1.1.4. `nimbus terragrunt run`
  exposes only current `run --all plan|validate`, uses the ephemeral test
  lifecycle/fixture/JUnit/evidence engine, and can select OpenTofu or an
  operator-provided Terraform path. Native dependency mocks are rendered from
  a bounded contract and refused unless checked-in HCL explicitly includes
  `NIMBUS_TERRAGRUNT_MOCKS_FILE`, preventing silent non-application.
- `nimbus inventory collect` normalizes bounded official AWS Resource Groups
  Tagging, Azure Resource Manager, or GCP Cloud Asset CLI JSON into the
  identity-only `nimbus-inventory-v1` contract. `nimbus conformance` validates
  and executes endpoint-confined ordered HTTP customer packs with extraction,
  assertions, variable redaction, JSON/JUnit, and no shell/filesystem/arbitrary
  network primitive. `nimbus drift replay` imports and re-sanitizes a reviewed
  cassette, runs isolated Nimbus-only replay, emits digest-bound JSON/JUnit,
  cleans evidence by default, and fails on mismatch/skip/error.
- A weekly/manual drift workflow always gates the replay engine but claims
  real-cloud calibration only for human-reviewed cassettes. An empty corpus
  emits `NO_CALIBRATION_DATA.txt`. Named Okta, Entra, and Keycloak OIDC kits
  generate secret-free exact callback/environment templates and optionally
  verify discovery issuer/endpoints without redirects.

### Completed post-1.0 verification gate — 2026-09-12

- The pinned Docker Go suite passes every emulator package and the complete
  77-service conformance matrix. A real 10-second provider-protocol mutation
  run completed 5,699 executions, found three new interesting inputs, and
  preserved readiness without a failure.
- The opt-in release-hardening gate started 32 real isolated `nimbus test`
  processes, killed eight parents, validated/stopped their orphan process
  groups, let the other 24 complete, and reaped exactly eight workdirs with
  none left. It completed in 2.55 seconds after removing inherited command
  pipes from the child lifecycle.
- The dashboard passes 52 tests plus one intentional live-only skip and its
  production build transforms 87 modules. The public site passes all 16
  isolation/deployment tests, also builds 87 modules, and its non-root Nginx
  image serves health plus landing, pricing, and documentation deep links with
  the configured security headers.
- Emulator and operator Go test/vet/build checks pass. Compose base/catalog/
  Terraform/HA/site/air-gap configurations, Helm, raw manifests, repository
  layout, public-doc isolation, Markdown links, and `1.0.1` version surfaces
  pass. Helm additionally rejects six invalid telemetry/catalog combinations.
- The final non-root emulator image passes the complete authenticated runtime
  smoke across dashboard, OpenAPI, all 77 services, Marketplace engine
  detection, provider lifecycle, governance, fidelity, replication,
  telemetry privacy, metrics, and cleanup. Its built-in test runner reports Go
  1.27.1, OpenTofu 1.12.6, Terraform compatibility, and Terragrunt v1.1.4 and
  produces JUnit/evidence. Final emulator, site, and operator images build
  locally. The checked-in DynamoDB conformance pack also completed 4/4 steps
  from the final image through the automatic authenticated proxy and emitted
  JSON/JUnit evidence. No image/tag/signature/release was published.
- Real-cloud drift cassettes, customer IdP/tenant/account/cluster acceptance,
  and formally disconnected commercial delivery remain external gates and are
  not implied by these local results.

### 1.0.1 source and release hardening delivered and verified

- Official Docker runs enable authentication, default the embedded dashboard
  on, and supervise the bundled provider SDK proxy on a separate
  loopback-published port. Its ephemeral credential is provider-only, so AWS
  CLI/SDK use is token-transparent without opening the admin API.
- Runtime, dashboard/site packages, OpenAPI, Compose, Helm, Kubernetes,
  operator, docs, and packaging defaults now share one `1.0.1` version. The
  consistency gate is `scripts/release/verify-version.sh 1.0.1`.
- The startup banner derives its state label from the active store dialect, so
  PostgreSQL selected through `NIMBUS_POSTGRES_AUTO_URL` is no longer reported
  as SQLite. A focused regression covers the auto-detected path.
- The source/image toolchain is pinned to Go 1.27.2. Docker integration now
  imports the supported versioned Moby client/API modules instead of the
  deprecated Docker root module; gRPC, OpenTelemetry, SAML signature, and
  `golang.org/x` dependencies were refreshed. `govulncheck v1.7.0` reports
  zero reachable vulnerabilities.
- Public-repository hygiene excludes local worktrees, assistant transcripts,
  credentials, state databases, and generated bundles. Root licensing,
  contribution, conduct, issue, pull-request, and security guidance is present.
- CI covers Go formatting/test/vet/build/race, synchronized OpenAPI,
  dashboard/site tests and production builds, Compose/Helm/shell validation,
  and tested emulator/site image builds. Separate scheduled/PR automation
  covers secret history, dependencies, Trivy, CodeQL, and Dependabot.
- Release publication is manual and dry-run by default. `publish=true` requires
  approval of the `release-production` environment before multi-architecture
  image pushes, provenance/SBOM generation, keyless signing, source tagging,
  or GitHub release creation.

### Repository consolidation delivered

- The latest emulator, dashboard, public site, Helm/Kubernetes, operator, and
  distribution snapshots are back under one versioned repository layout.
- `apps/emulator/Dockerfile` tests/builds the dashboard and embeds it directly
  into `nimbus/emulator`; the temporary reverse-proxy/derived-enterprise image
  layer is no longer required.
- `apps/site` remains independently deployable, `deploy/operator` remains an
  independently buildable Go module/image, and narrow Docker contexts preserve
  the runtime boundaries inside the monorepo.
- Public user guides are canonical in `apps/site/docs`; internal roadmap,
  release, architecture, and maintainer material remains under root `docs` and
  cannot enter the site context.
- The sibling split-repository checkouts were left untouched as recoverable
  snapshots; deleting or archiving their remotes is a future strategy decision.

### All-in-one dashboard delivery and recovery gate delivered

- `internal/featuregate` defines a backend-owned interface and immutable
  environment snapshot. The dashboard is the only current key; unknown keys
  fail closed and invalid explicit booleans stop startup with an actionable
  error.
- The published Docker image, direct source execution, Compose, Helm values,
  and raw Kubernetes manifest select the dashboard by default. The same
  `nimbus/emulator` artifact owns the UI and backend.
- Headless `GET /` returns a machine-readable mode/status document.
  `/dashboard*`, `/login*`, icons, and embedded assets return a deliberate
  `404`; public documentation redirects remain available. Provider/admin APIs,
  auth/RBAC, licensing, migrations, metrics/OpenAPI, proxy, and `nimbus test`
  are unchanged.
- Banner/container diagnostics report the effective mode and do not advertise
  a disabled URL. The runtime smoke accepts an explicit expected mode and runs
  the same backend/enterprise assertions in each.
- Flagsmith is an optional backend-polled dependency with environment fallback
  and last-known-good outage behavior. Backend-only evaluation, environment-key
  handling, security boundaries, and self-host operations are recorded in
  `docs/feature-delivery.md`.

### Completed 1.0.1 verification gate

- The presentation-gate delta passes the complete pinned Docker Go
  suite, including the 77-service conformance matrix and new feature-gate/app/
  web-UI regressions. The final production image passes the complete packaged
  runtime smoke in both image-default dashboard and explicit recovery-headless
  modes; invalid configuration exits with an actionable error.
  Compose (including offline), shell, Dockerfile, Markdown links/layout, Helm
  lint, and both Helm gate renders pass. The public-site image passes all 12
  tests and its 58-module production build.
- The 2026-09-04 Docker-onboarding delta passes the pinned full Go suite,
  focused auth/router regressions, Compose and shell validation, both image
  builds, and a packaged-runtime smoke. A real AWS CLI v2 creates and lists an
  S3 bucket through `1705`; an SQS follow-up succeeds through its returned
  `1705` QueueUrl; Azure Resource Groups and GCP Storage create successfully;
  dashboard login succeeds on `1704`; and anonymous admin requests remain
  `401` through both ports.
- The clean Go 1.25.14 Docker test target passes every package; conformance
  remains 77 services, 300 passed operations, zero failures, and five explicit
  Docker-only skips. `go vet ./...`, `go build ./...`, and focused race tests
  for app/admin/Terraform/Docker lifecycle packages pass.
- The dashboard's clean architecture build reports 22 passed tests plus one
  intentional live-only skip and builds 52 modules. The public site passes its
  four test files (12 subtests), builds 58 modules, and serves its health check
  plus the public `/docs/quickstart` deep link; repository-only release pages
  are excluded from the image.
- The final emulator image passes its built-in-runner smoke and executes the
  versioned Terratest S3 module example with Go 1.27.2, OpenTofu 1.12.6, and
  the locked AWS provider. The gate covers refresh, apply, API assertion,
  session evidence, and destroy rather than merely checking binary presence.
- `govulncheck v1.7.0` reports zero reachable vulnerabilities. npm production
  audits report zero vulnerabilities; current-tree and 14-commit Gitleaks
  scans report no leaks; Trivy reports zero fixed HIGH/CRITICAL findings in
  source/configuration and both arm64/amd64 emulator and site images. The one
  operator Service-RBAC exception is path-scoped, justified, and expires for
  mandatory review on 2027-09-01.
- The OpenAPI document, all four Compose definitions, Helm lint plus normal,
  PostgreSQL/HPA, operator, and air-gap renders, shell syntax, release-version
  synchronization, and GitHub workflow linting pass.
- Authenticated packaged-runtime smoke passes on fresh SQLite and PostgreSQL.
  It exercises the full enterprise surface and now imports a mixed Terraform
  state: the supported S3 bucket is created while `github_repository` is
  skipped with safe validation/import diagnostics, then bulk cleanup succeeds.
- Real Docker tests prove a privileged K3s child becomes healthy and that
  single/select-all deletion removes persistent EKS, RDS, AKS, Cloud SQL, and
  GKE children; no child container remains after the gate.
- The disposable two-replica PostgreSQL topology passes shared request feeds,
  resources, metrics, chaos invalidation, and clocks. Its 5,000-request gate
  records zero failures, 815.0 requests/second, and 240.7 ms p95 against a
  750 ms ceiling.
- A persisted PostgreSQL rehearsal upgrades an existing `1.0.0` instance with
  three AWS resources to `1.0.1`, rolls back to `1.0.0`, and returns to
  `1.0.1`; version/readiness and all three resources survive every transition.
- Local non-root emulator and site production images were built and inspected
  for both `linux/arm64` and `linux/amd64`. No tag, image push, signature,
  marketplace listing, or GitHub release was performed locally.

### Repository roadmap items still open after 1.0

- Flagsmith remote feature delivery is implemented with pinned self-host
  Compose resources, backend-only evaluation, and deterministic cached/static
  outage behavior. Production operation still requires the operator to secure
  and back up Flagsmith and validate restoration. It cannot replace auth,
  licensing, migrations, or correctness policy.
- All 77 services remain explicitly documented supported subsets rather than
  complete cloud APIs. Deeper operations/data planes and broader fuzz/drift
  seeds stay in each service's ongoing fidelity backlog. The drift workflow is
  delivered, but no real-cloud calibration claim exists until reviewed
  cassettes are committed.
- The Terratest helper remains importable as `nimbus/terratest` inside this
  module. A separately versioned public helper cannot be claimed until its
  internal dependencies are made public/stable and an external module release
  is published. The image-native `nimbus test` path is the supported public
  distribution meanwhile.
- Signed catalogs pin module source trees, not provider plugin binaries. Fully
  reproducible disconnected validation still needs a reviewed provider
  mirror/lock; live/custom execution now runs inside a bubblewrap namespace
  sandbox over the non-root disposable directory — still not a microVM
  boundary (shared network, no cgroup limits). Automated dual-engine
  comparison and a public
  longitudinal score portal remain future work.
- Okta/Entra/Keycloak kits, official-CLI collectors, customer pack contracts,
  Kubernetes, and air-gap tooling have local tests, but a specific real
  tenant/account/cluster/customer still needs its own external browser,
  deprovisioning, least-privilege, disconnected, and acceptance evidence.

Every delivered area and the local substitute for external dependencies is
mapped in [Local enterprise feature testing](local-enterprise-testing.md).

### External release operations

Marketplace account enrollment, provider review, public listings, private
offers, billing integration, production customer-specific bundle signing, and
staffed contractual SLA operations remain external business/release work. The
repository includes readiness checklists and non-binding templates only; no
marketplace availability or customer contract is claimed. Deeper parity and
metadata/credential endpoints remain attached to each owning service rather
than blocking the 1.0 supported-subset release.

## Release rule

A planned item becomes delivered only when its native API behavior, durable
state, workspace/security model, dashboard or CLI surface where relevant,
automated tests, OpenAPI/canonical docs, upgrade path, and packaged-image smoke
test all pass. The roadmap is not evidence by itself.
