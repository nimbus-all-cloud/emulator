# Nimbus — Enterprise Feature Roadmap

*From a multi-cloud emulator to the enterprise platform for fast, deterministic, zero-cost infrastructure testing.*

---

## 1. Executive summary

Nimbus today has a MIT-licensed Go emulator gateway (port 1704) that emulates 77 cloud services across AWS, Azure, and GCP on one endpoint, backed by a SQLite/PostgreSQL state store. It already ships capabilities many emulators never reach: a full audit trail of every mutating request, a durable cross-replica API request inspector, persisted test sessions with evidence archives, a resource registry with topology links, Terraform tfstate import/export, static cost prediction, and Prometheus/OTLP observability. The all-in-one repository also owns the embedded operational React dashboard, public site/user guides, Kubernetes operator, and commercial deployment assets.

The strategic wedge is positioning, not just coverage. The incumbent, LocalStack, is AWS-only and positioned as a developer sandbox: its paid tiers sell individual productivity features — per-developer sandboxes, state persistence, IAM policy testing — to developers who want a local AWS (per LocalStack public pricing, 2026). Nimbus should not compete head-on as "another sandbox." It should own the adjacent, underserved position: **the multi-cloud testing platform**. The buyer is not the individual developer but the engineering organization whose Terratest suites take 45 minutes, burn real cloud spend, flake on eventual consistency, and leak resources on crashes.

Three bets define this roadmap:

1. **Testing-first, not sandbox-first.** The flagship P0 is seamless Terratest integration: ephemeral Nimbus environments per test run, parallel-safe namespaces, guaranteed teardown, CI templates, and JUnit evidence export. Nimbus becomes the "Terraform testing cloud" — a category nobody owns today.
2. **Multi-cloud as a structural advantage.** One gateway, one state model, one dashboard for AWS, Azure, and GCP. LocalStack's architecture and pricing are AWS-shaped; multi-cloud enterprises must buy and learn multiple tools. Nimbus's single binary is also inherently air-gap-friendly — a decisive property for regulated and sovereign environments.
3. **Open-core commercial model.** The MIT-licensed Community edition remains the adoption engine (LocalStack's frozen community edition created visible community resentment — Nimbus commits to never freezing core). Revenue comes from Team and Enterprise tiers: identity/governance, shared state, Kubernetes delivery, chaos testing, support SLAs, and air-gapped distribution.

This document details the competitive landscape, the flagship Terratest integration design, the full enterprise feature roadmap grouped by theme, a phased 18-month rollout, and the risks and open questions that must be resolved along the way.

---

## Implementation status — 2026-09-13

Product intent and shipped behavior are tracked separately. The canonical,
test-evidence-backed engineering ledger is
[`docs/enterprise-implementation-status.md`](../enterprise-implementation-status.md).

Repository delivery was reconsolidated on 2026-09-07. `apps/emulator` owns the
gateway, dashboard, CLI, and test tooling; `apps/site` owns the public landing
page and user guides; `deploy` and `distribution` own Kubernetes and commercial
packaging. The flagship `ghcr.io/nimbus-emulator/emulator` image embeds the
dashboard and enables it by default. Repository visibility remains a separate, gated
history/content audit rather than an automatic consequence of consolidation.

The 2026-09-13 Phase 0 stabilization review confirmed the committed source
boundary, canonical layout, and local build/deployment gates without rewriting
the already-shared integration history. Phase 2 beta-program materials are
prepared privately in the repository, but no beta image or participant program
is active until the protected publication and clean-machine onboarding gates
are approved. See the implementation ledger's
[stabilization record](../repository-stabilization.md) and
[beta program](../beta-program.md).

| Release line | Current state | Summary |
|--------------|---------------|---------|
| Phase 1 / 0.2 | **Delivered** | Terratest helper, ephemeral CLI runner/reaper, fixtures/snapshots, JUnit evidence, CI templates, and 28-service conformance suite |
| Phase 2 / 0.3 | **Delivered** | OIDC/password auth, RBAC/tokens, state pods/locks, chaos/clock, Helm/Kubernetes, and signed informational licensing |
| 0.4 | **Delivered** | True workspace isolation, strict provider HTTP/gRPC access, service-scoped tokens, per-workspace clocks/pods/chaos/Terraform/audit, dashboard/CLI management, and migration backup |
| 0.5 | **Delivered** | Persisted test sessions, preview CI/evidence bundles, shared-instance isolation, and seven-service AWS P1 expansion (35 services total) |
| 0.6 | **Delivered** | Kubernetes operator, HA invalidation/live feeds, observability, multi-region behavior, distributed schedules, and AWS P2-P3 expansion (55 services total) |
| 1.0 | **Delivered** | Identity/directory lifecycle, governance, fidelity/replication, signed distribution, stable plugin/event/mock extensibility, reviewed fixtures, AWS P4-P5, and Firestore/KMS gRPC compatibility (77 services total) |
| 1.0.1 | **Delivered in source; publication gated** | Safe Terraform import preflight/logs, reliable K3s/deletion lifecycle, authenticated all-in-one dashboard UX, automatic SDK proxy, built-in Terraform/Terratest image runner, accurate diagnostics, monorepo packaging, and protected signed Docker Hub automation |

The 0.4 implementation now makes workspaces structural isolation boundaries:
identical provider resource names can coexist, every core/provider table is
scoped, GCP Pub/Sub gRPC follows the same policy, and deleting a workspace
purges only that workspace. Authentication-enabled external SDK calls use a
workspace-bound `X-Nimbus-Token`; the cloud-native `Authorization` header
remains available for AWS SigV4 and equivalent credentials. Dashboard HTTP
provider actions may use their signed login session and still enforce the
selected workspace and RBAC. The dashboard includes a global workspace selector
and full workspace/member/service management. SQLite upgrades receive an
automatic timestamped pre-workspace backup.

The 0.4 delivery gate passed on SQLite and live PostgreSQL 16, including
legacy-state upgrades, concurrent startup, full HTTP/gRPC cross-cloud
isolation, clean dashboard/public-site builds, synchronized OpenAPI, and a
packaged-image workflow through login, scoped provider traffic, bulk resource
deletion, workspace purge, and token revocation.

The 0.5 implementation adds workspace-local test-run lifecycle and retention,
dashboard deep links, CLI-managed sessions and pull-request previews, and
downloadable manifest/request/audit/topology/SARIF/JUnit evidence. A shared
instance test runs 12 identical workspace-bound CI flows concurrently without
cross-contamination. AWS P1 adds ECR, KMS, SSM Parameter Store, EventBridge,
Kinesis, CloudWatch Metrics, and Step Functions, taking the catalog to 21 AWS
services, 7 Azure services, and 7 GCP services.

The 0.5 delivery gate passed the full Dockerized Go/conformance suite (35
services; 154 passed operations, 0 failed, 4 Docker-only skips), dashboard and
public-site tests/builds, synchronized OpenAPI, live PostgreSQL migration and
isolation tests, and an authenticated packaged-image workflow covering native
S3/ECR traffic plus correlated session evidence and cleanup.

The 0.6 implementation adds the Kubernetes operator and four CRDs, durable
cross-replica cache notifications and request feeds, readiness, Prometheus and
optional OTLP tracing, request analytics, commercial/GovCloud/China location
semantics, and deterministic schedules claimed once across replicas. AWS
P2-P3 adds 20 supported subsets, taking the catalog to 41 AWS, 7 Azure, and 7
GCP services. Terraform and static cost coverage follow the new registry
types.

The 0.6 delivery gate passed 55-service conformance (214 passed operations, 0
failed, 4 Docker-only skips), the full Dockerized Go/performance suite, vet,
clean dashboard/public-site builds, synchronized OpenAPI, live PostgreSQL
migration/isolation/generated-ID tests, Helm lint and CRD-inclusive HA render,
an authenticated 5,000-request load gate, a two-replica shared-state HA smoke,
and the enhanced `0.6.0` packaged-runtime smoke.

The first 1.0 slice is delivered: Argon2id password soft migration, signed
SAML, SCIM User/Group provisioning, durable external identities and current
group claims, dynamic deployment/workspace mappings, immediate
deprovisioning/revocation, dashboard controls, and canonical docs/OpenAPI. Its
full Go/vet, file-backed SQLite upgrade/backup, live PostgreSQL, frontend, and
packaged-image gates passed.

The second 1.0 slice is also delivered: atomic workspace resource/rate/
projected-cost/storage quotas, HTTP/gRPC advisory locks and daily metering,
chargeback exports, compliance retention, durable signed at-least-once SIEM
delivery, and redacted support bundles. The dashboard, canonical public guide,
and OpenAPI cover the operational surface. Full Go/vet/frontend gates, SQLite
behavior, two-replica PostgreSQL last-slot admission, a full authenticated
cross-provider PostgreSQL test, and an authenticated packaged-image smoke all
passed.

The third 1.0 slice is delivered: bounded sanitized emulator and read-only
real-cloud capture, portable ownership-free cassettes, Nimbus-only isolated
replay with structural response diffs, and versioned push/pull inventory
replication with source ownership, safe prune, SSRF controls, renewable
database leases, and role-aware dashboard/CLI workflows. The full Go/vet,
frontend, synchronized OpenAPI, live PostgreSQL two-replica, and authenticated
packaged-image gates passed on 2026-08-29.

The fourth 1.0 slice is delivered in the repository: backward-compatible
signed license v2 payloads, off/warn/enforce entitlement policy, safe
grace/expiry and workspace caps, dashboard/API status, deterministic
Ed25519-signed offline bundles with SPDX/SLSA metadata, offline Compose/Helm
delivery, image-signing helpers, and public support/security/channel-readiness
assets. Its full Go/vet, frontend, OpenAPI, Helm/Compose, live PostgreSQL, and
packaged-runtime gates passed on 2026-08-30. Marketplace publication, private
offers, production customer signing, billing, and staffed contractual SLA
operations remain external work and are not claimed as available.

The fifth 1.0 slice delivers the public `nimbus.plugin/v1` SDK, TLS-first
out-of-process plugins and dynamic provider discovery, durable signed
webhooks, workspace-scoped OpenAPI-generated mocks, and reviewed promotion of
perfect replay evidence into deterministic conformance fixtures.

The sixth 1.0 slice delivers all 22 AWS P4/P5 supported subsets and the
Firestore/KMS gRPC compatibility work. The catalog is now 63 AWS, 7 Azure,
and 7 GCP services; conformance records 300 passing operations, zero failures,
and four Docker-only skips. Exact evidence remains in the implementation-
status ledger.

Post-1.0 Kubernetes runtime hardening is also delivered: EKS, AKS, and GKE
share a pinned, child-only privileged K3s lifecycle and are reported as real
only after an in-container `/readyz` healthcheck passes. Failed children emit
bounded diagnostics, are removed, and fall back to simulation. The added GKE
real-child assertion brings the current Docker-unavailable conformance score
to 300 passed, zero failed, and five explicit Docker-only skips.

Post-1.0 dashboard deletion hardening is delivered as well. Single-resource
and select-all operations now run app-scoped, workspace-safe lifecycle cleanup
for every built-in service: provider primary/dependent tables are cleared,
registry-canonical services are removed directly, and persistent EKS, RDS,
AKS, Functions, Cloud SQL, and GKE children are stopped and removed before
registry/topology cleanup. Failed cleanup stays visible and retryable.

The Docker onboarding hardening is delivered: the official all-in-one emulator
defaults the control plane and embedded dashboard to authenticated access and
supervises the bundled `nimbus proxy` in the same container. Compose publishes
the SDK endpoint only on host loopback. Its random
process-local developer credential is accepted only
for provider HTTP/gRPC calls in one workspace, never for dashboard/admin
routes, so AWS CLI setup needs only dummy AWS credentials and the
`localhost:1705` endpoint override.

The 1.0.1 source gate was fully verified on 2026-09-01: clean Go/frontend,
conformance, security, Compose/Helm, non-root amd64/arm64 image, authenticated
SQLite/PostgreSQL, live K3s/deletion, two-replica HA/load, and persisted
upgrade/rollback checks all pass. Public tags, Docker Hub pushes, signatures,
marketplace approvals, and production customer signing remain explicitly
external release operations. The authenticated-image/automatic-proxy delta was
reverified on 2026-09-04 with the pinned Go suite, both production image builds,
dashboard/admin isolation checks, and real AWS CLI S3/SQS traffic. The same
image now has an explicit `test` mode with a current Go toolchain, OpenTofu's
Terraform-compatible CLI, isolated module/state directories, JUnit/evidence,
and a final-runtime packaging gate; the dashboard advertises the command but
does not expose remote arbitrary-code execution.

Dashboard delivery is implemented without a remote dependency. The flagship
image builds the dashboard and embeds it directly in the same-origin Go
gateway; Compose, Helm, and raw Kubernetes default to that image. A static
environment switch remains for emergency headless rollback. APIs, auth,
licensing, migrations, the proxy, and
`nimbus test` remain presentation-independent. An
optional Flipt adapter is deferred until after the dashboard premiere and must
preserve static outage fallbacks and server-side evaluation; see
[`docs/feature-delivery.md`](../feature-delivery.md).

The post-1.0 engineering hardening is now source-delivered. Nimbus has durable
ordered call-count fault scenarios; a maintained provider-protocol fuzz corpus
and weekly mutation job; strictly opt-in aggregate product telemetry with an
exact read-only preview; and the original combined 32-process/SIGKILL/reaper
gate. A scheduled drift engine replays only reviewed sanitized real-cloud
cassettes and explicitly reports when no calibration data exists. Full cloud
API parity and creation/review of the recurring real-cloud corpus remain
ongoing work. The in-repository Terratest helper is delivered, but publishing
it as an independent Go module remains release/distribution work.

The approved developer ecosystem track now includes live and signed
private/offline Terraform catalogs, immutable module-tree digests, durable
workspace validation history, an opt-in schema-only AI Terratest generator,
plan/validate-only Terragrunt `run --all` orchestration with explicit native
dependency mocks, official-CLI inventory normalization, bounded customer
conformance packs, and Okta/Entra/Keycloak OIDC adoption kits. Live/custom
module execution now runs inside a bubblewrap namespace sandbox (user, PID,
IPC, UTS, and cgroup namespaces as an unprivileged UID, writes confined to the
disposable workspace and plugin cache, scrubbed environment, no `/proc`) on
top of the non-root disposable directory; it still shares the container
network and lacks cgroup limits, so it is a filesystem/environment boundary
rather than a microVM. Provider plugin reproducibility still requires a
reviewed mirror/lock, and real tenant/customer acceptance stays external.

The 2026-09-12 post-1.0 local gate passed the full 77-service source suite,
real protocol mutation fuzzing, the 32-process forced-kill/reaper test,
dashboard/site/operator builds and tests, deployment render checks, and the
authenticated final-image runtime smoke. This verifies the source-delivered
track without claiming real-cloud cassette calibration, customer acceptance,
or a published artifact.

Marketplace publication, billing/private offers, production customer bundle
signing, formal disconnected-environment acceptance, and staffed contractual
support remain external commercial/operational work. None is implied by the
delivered source status.

Items marked planned are not supported claims. They move to delivered only
after native API behavior, persistence, security/workspace coverage, automated
tests, docs/OpenAPI, upgrade handling, and packaged-image smoke verification
all pass.

---

## 2. Competitive landscape & positioning

### 2.1 LocalStack: the incumbent and its monetization playbook

LocalStack is the reference point for cloud emulation economics (per LocalStack public pricing, 2026):

| Tier | Price | Key contents |
|------|-------|--------------|
| Hobby | Free | 30+ services, community support |
| Base | $39/license/mo | 55+ services, per-developer sandboxes, state persistence, basic IAM policy enforcement, cloud storage for state files, app previews |
| Ultimate | $89/license/mo | 110+ services, advanced IAM policy testing, live AWS resource replicator, productivity/visibility features |
| Enterprise | Custom | Flexible deployment, unlimited users/workspaces, CI integrations at scale, Kubernetes delivery, resiliency/chaos testing tooling, extra regions + GovCloud, custom SSO + SCIM, fully offline/air-gapped delivery, enterprise support, AWS Marketplace private offers |

Two lessons follow. First, the market has already validated exactly the features this roadmap proposes — SSO/SCIM, chaos testing, air-gapped delivery, K8s delivery, state sharing — and validated that enterprises pay custom pricing for them. Second, LocalStack's community edition is frozen; the maintained product lives behind paid plans. That decision funds development but forfeits the open-source growth flywheel. Nimbus's MIT core plus honest open-core boundaries is a direct counter-position.

LocalStack's structural limits relative to Nimbus: AWS-only coverage, per-developer (sandbox) rather than per-test-run (CI) framing, and a heavier deployment footprint.

### 2.2 Terratest: the ecosystem Nimbus plugs into

Terratest (Gruntwork, Apache 2.0) is the de-facto Go library for automated infrastructure testing, used by thousands of companies. It orchestrates `terraform init/apply`, validates outcomes via cloud API calls, HTTP, or SSH, and tears down with `destroy`. Its pain points are Nimbus's opportunity:

- **Slow**: real cloud applies take minutes per test; full suites run 30–60+ minutes.
- **Costly**: real infrastructure accrues real spend, multiplied across CI runs.
- **Flaky**: cloud eventual consistency forces retriable-error workarounds baked into the library itself.
- **Leaky**: a crashed test run strands real resources — orphaned VMs, buckets, and their bills.

Every one of these pain points disappears when the target is a deterministic local emulator instead of a real cloud API.

### 2.3 Terraform native test: the encroachment

Terraform's built-in test framework (v1.6+, HCL-based, with mock providers in 1.7) is absorbing Terratest's unit-level use cases. This is a tailwind, not a threat: mock providers validate *configuration logic*, but enterprises still need end-to-end integration testing against *real API behavior* — state machines, error codes, IAM semantics, cross-service interactions — which mocks deliberately do not provide. Nimbus is the missing substrate for that layer: realistic API behavior, instantly available, for all three major clouds.

### 2.4 Positioning summary

| Axis | LocalStack | Terratest | Terraform native test | **Nimbus** |
|------|-----------|-----------|----------------------|------------|
| Clouds | AWS only | Any (real cloud) | Provider-agnostic (mocked) | **AWS + Azure + GCP, emulated** |
| Primary use | Dev sandbox | E2E test runner | Unit/config tests | **Testing & CI platform** |
| Behavior fidelity | High (AWS) | Real (100%) | None (mocks) | **High, multi-cloud** |
| Speed/cost in CI | Fast / $0 | Slow / real spend | Fast / $0 | **Fast / $0** |
| Deployment | App + license | Library | CLI built-in | **Single binary, air-gap-ready** |

**Where Nimbus wins:** multi-cloud estates (the enterprise norm), testing/CI-first workflows (where the budget and pain are), and offline/regulated environments (where a single MIT-licensed Go binary beats any SaaS-adjacent tool).

---

## 3. P0 flagship: Terratest seamless integration

**Delivery status (2026-09-04): Delivered in the repository and emulator image.** The in-process
`nimbus/terratest` helper, `nimbus test`/`nimbus reap`, fixtures,
snapshot/restore, request evidence, JUnit export, preview sessions, CI
templates, public conformance reporting, and self-contained image runner are
implemented. A separately published helper module and the original combined
32-way forced-kill validation target remain release-hardening work.

### 3.1 What it is

A first-class integration that lets any existing Terratest suite run against Nimbus with minimal code changes, replacing real cloud targets with a local or shared emulator — cutting a typical 45-minute, real-spend suite to under two minutes at $0, deterministically.

### 3.2 User stories

- **As a platform engineer**, I change one line in my existing Terratest setup — pointing AWS/Azure/GCP endpoints at Nimbus — and my whole suite runs locally with no code rewrites.
- **As a CI maintainer**, I run `nimbus test` in my pipeline; it boots an ephemeral Nimbus container, runs the suite against a unique namespace, and tears everything down. No leaked state, no cross-test contamination, full parallelism.
- **As a module author**, I seed Nimbus from a tfstate file or fixture so my tests start from a realistic mid-flight infrastructure state, and snapshot/restore between test phases to test upgrade and migration paths.
- **As a QA lead**, every CI run emits JUnit XML derived from Nimbus's request inspector, so test evidence and the exact API call sequence are archived with the build.
- **As a developer debugging a failure**, I click a link in the CI output and land in the Nimbus dashboard on the exact request-inspector session the test produced, and replay what the test did call by call.

### 3.3 Technical design sketch

**1. Go helper module — `github.com/nimbus-cloud/nimbus-terratest`** (also mirrored in-repo at `/terratest`). A thin drop-in library wrapping Terratest conventions:

```go
// One line: redirect this test process at Nimbus.
env := nimbus.OverrideEndpoints(t, nimbus.AllProviders) // sets AWS_ENDPOINT_URL,
// Azure endpoints, GCP emulator env vars, and injects custom HTTP clients

// Or, full lifecycle: ephemeral instance + namespace + teardown.
ns := nimbus.Start(t, nimbus.WithFixture("testdata/prod-like.tfstate"),
                       nimbus.WithSnapshot("after-apply"))
defer ns.Teardown(t) // guaranteed, even on panic
```

The module handles endpoint override (environment variables, SDK config, provider blocks), credentials stubbing, and health-wait polling so tests never race emulator startup.

**2. `nimbus test` CLI — ephemeral environments.** The CLI starts an in-process Nimbus on an ephemeral loopback port with a private SQLite workdir, injects cloud endpoint/credential variables through a session-correlating proxy, runs the child from an independently validated module directory, propagates its status, and enforces process-tree teardown. The published emulator image dispatches `docker run IMAGE test ...` directly to this engine and bundles Go plus OpenTofu's `terraform`-compatible command; no host toolchain or separately running server is required. The long-running dashboard exposes only a copyable invocation, never a remote command-execution API.

**3. Fixtures and snapshots.** `nimbus fixture apply <tfstate|dir>` seeds emulator state via the existing tfstate import path, extended to per-service fixture files (JSON/YAML). `nimbus snapshot create/restore` checkpoints the full state store between test phases — enabling "apply v1 → snapshot → apply v2 → diff" migration testing, a workflow that is prohibitively slow against real clouds.

**4. CI templates and evidence.** Ready-made pipeline snippets for GitHub Actions, GitLab CI, and Jenkins. A `--junit-out` flag converts the request inspector's audit trail into JUnit XML: each test's API calls become timestamped case entries, giving compliance-grade test evidence for free.

**5. Dashboard session linking.** Every `nimbus test` run registers a session ID. Source-mode runs print a temporary dashboard URL scoped to that request stream, topology diff, and audit entries. Disposable image runs intentionally keep the loopback server unpublished and preserve the same record in their downloadable evidence archive; shared preview sessions remain clickable in the long-running dashboard.

### 3.4 Why this is the moat

- **Nobody owns "Terraform testing cloud."** LocalStack sells sandboxes; Gruntwork sells a library; HashiCorp sells mocks. The enterprise need — fast, deterministic, multi-cloud E2E infrastructure testing with evidence — is unclaimed.
- **Structural fit:** Nimbus already has the audit trail, request inspector, tfstate import, and multi-cloud surface that this feature composes. The marginal engineering cost is low; the perceived value is the entire product category.
- **Viral adoption loop:** Terratest users are exactly the enterprise platform engineers who champion internal tooling purchases. A free, MIT helper module that saves 45 minutes per CI run sells the Team tier from the bottom up.
- **Data moat over time:** conformance suites and recorded real-cloud traffic (Section 4) compound fidelity in ways a sandbox vendor has no incentive to build.

---

## 4. Enterprise feature roadmap

Features are grouped by theme. Effort: S (<1 engineer-month), M (1–3), L (3+). Suggested tier: Community (MIT), Team, Enterprise.

Status is evidence-based: **Delivered** means the repository implementation,
tests, documentation, and packaged-runtime gate are complete; **Core
delivered / ongoing** identifies a usable shipped capability with explicitly
named fidelity or collector expansion still open; **Partial** means only part
of the combined row is shipped; **Planned** is not implemented; and
**External** is commercial or customer acceptance work outside the source
repository.

### 4.1 Testing & CI

| Feature | Status | Description | Why it matters | Effort | Tier |
|---------|--------|-------------|----------------|--------|------|
| Terratest module + built-in `nimbus test` runner | **Delivered** | Section 3; helper, ephemeral isolated runs, module-directory safety, timeout/signal cleanup, teardown reaper, and a self-contained emulator-image path with Go/OpenTofu plus JUnit/evidence | Flagship; the category-defining feature | M | Community |
| Terraform module marketplace | **Core delivered / ongoing** | Live official-publisher and signed private/offline AWS/Azure/GCP catalogs, strict acknowledged Registry links, search/exact inputs, selectable bundled OpenTofu/Terraform engines (Terraform default, operator-overridable binary), disposable plan-only validation, immutable module-tree digest, durable workspace history, compatibility/cost, safe evidence, dashboard/API, and fail-closed signature/source checks are delivered; engine runs are confined to a bubblewrap namespace sandbox with per-report `sandbox` evidence. Network-egress filtering, cgroup limits, provider mirror/lock automation, dual-engine comparison, and public cross-version score views remain | Turns proven emulator patterns into reusable validation workflows and creates an adoption loop around module quality | L | Community live/public-link catalog; Team private catalogs |
| AI-generated Terratest per Terraform module | **Delivered / review-gated** | Bounded static schema inspection generates deterministic plan-only Terratest source and metadata; optional operator-configured AI receives names/types/resources/outputs only, returned cases are schema-validated, existing files are protected, and execution requires human review plus `NIMBUS_RUN_GENERATED_TESTS=1` | Compresses the path from an existing module to deterministic behavioral coverage while retaining human ownership | L | Team; Enterprise private-model controls |
| Terragrunt integration for resource mocking | **Delivered** | Bundled checksum-pinned Terragrunt runs only `run --all plan|validate` against an ephemeral Nimbus with fixture/evidence support; bounded native dependency mocks require an explicit checked-in include and cannot silently be ignored | Makes Nimbus usable in large layered Terragrunt estates and avoids real-cloud dependencies between stacks | M | Community adapter; Team shared orchestration |
| Ephemeral preview environments per PR | **Delivered** | CLI-managed pull-request previews with isolated workspace state, seeding, evidence, and dashboard links | Reviewers validate infra changes interactively; parallels LocalStack's paid "app previews" | M | Team |
| JUnit / evidence export | **Delivered** | Inspector and test-session evidence to JUnit XML, manifests, request/audit/topology archives, and SARIF | Compliance-ready test evidence without extra tooling | S | Community |
| Contract testing / API conformance suites | **Delivered / ongoing** | Release conformance covers all 77 services; bounded customer packs emit JSON/JUnit, and a scheduled reviewed-cassette drift engine fails on mismatch while distinguishing an empty corpus. Adding real-cloud cassettes and deeper parity remains ongoing | Trust: users can verify fidelity per service; catches API drift | L | Community (suite), Enterprise (customer packs) |
| Fuzz & chaos/fault injection | **Delivered / ongoing** | Probabilistic chaos, deterministic ordered call-count scenarios, and a maintained cross-provider HTTP protocol fuzz corpus with weekly mutation/minimized-regression workflow are delivered; corpus breadth grows with service fidelity | Enterprises pay LocalStack Enterprise-tier prices for exactly this; validates retry/backoff logic | M | Enterprise |
| Deterministic clock | **Delivered** | Workspace-scoped freezable, advanceable, and rate-controlled service time with operational/security wall-time separation | Kills an entire class of flaky tests; enables TTL/expiry test scenarios | S | Team |

### 4.2 Identity & governance

| Feature | Status | Description | Why it matters | Effort | Tier |
|---------|--------|-------------|----------------|--------|------|
| SSO (OIDC/SAML) | **Delivered** | OIDC and signed SAML dashboard/admin authentication with durable identity linking, nonce/signature validation, group claims, dynamic role/workspace mappings, logout, and local mock-IdP coverage | Table stakes for any enterprise deployment and the identity base for private module/AI services | M | Enterprise |
| SCIM provisioning | **Delivered** | SCIM 2.0 User/Group provisioning, reconciliation, deactivation, and immediate access revocation | Removes manual user management at scale; part of LocalStack Enterprise too | M | Enterprise |
| RBAC roles | **Delivered** | Deployment and workspace roles, dynamic group mappings, service controls, and effective-role enforcement | Prevents accidental state destruction in shared instances | M | Team |
| Per-developer sandboxes | **Delivered** | Structurally isolated workspaces with members, service toggles, quotas, clocks, pods, chaos, Terraform, audit, and provider state | Proven paid feature in LocalStack Base tier | M | Team |
| API tokens | **Delivered** | Hashed, expiring, workspace- and service-scoped tokens for CI and service accounts | Secure automation without embedding user credentials | S | Team |
| Audit log export (SIEM) | **Delivered** | Durable signed at-least-once SIEM delivery in JSON, JSON Lines, or CEF with leases, retry, and delivery history | Security teams require emulator activity in the same SIEM as real cloud | S | Enterprise |

### 4.3 Team collaboration

| Feature | Status | Description | Why it matters | Effort | Tier |
|---------|--------|-------------|----------------|--------|------|
| Shared/remote state pods | **Delivered** | Save, load, version, upload, download, and share workspace snapshots on SQLite and PostgreSQL | Onboard a colleague onto a fully seeded environment in seconds; LocalStack sells cloud state storage in Base | M | Team |
| Workspace management | **Delivered** | Named structurally isolated workspaces with independent state, members, services, tokens, quotas, and deletion | Mirrors how teams already organize Terraform workspaces | M | Team |
| Resource locking | **Delivered** | Pod locks plus provider mutation locks with owners, TTLs, resource/path scopes, and admin force release | Prevents parallel shared-instance runs from corrupting each other's fixtures | S | Team |

### 4.4 Platform & scale

| Feature | Status | Description | Why it matters | Effort | Tier |
|---------|--------|-------------|----------------|--------|------|
| Helm chart + Kubernetes operator | **Delivered** | First-class Kubernetes install, HPA/security configuration, and an operator with instance, workspace, fixture, and chaos-rule CRDs | Enterprise standard delivery; LocalStack gates this at Enterprise tier | L | Enterprise |
| Feature delivery | **Local gate delivered; Flipt adapter planned** | The all-in-one image embeds and enables the dashboard; an environment switch provides emergency headless rollback. A remote evaluator remains optional and cannot gate security or correctness | Supports controlled recovery without making offline startup depend on another service | S core / M adapter | Shared platform |
| Horizontal scaling with shared Postgres | **Delivered** | Stateless replicas over PostgreSQL with durable cache invalidation, request feeds, database leases, and once-only schedules | Serves hundreds of concurrent CI namespaces from one cluster | M | Enterprise |
| Multi-region simulation | **Delivered** | Region- and partition-qualified state, signed-region inference, commercial regions, and isolated AWS partition semantics | Completeness for DR and multi-region testing scenarios | M | Team |
| GovCloud / sovereign mode | **Delivered** | Emulated GovCloud/China partitions are isolated location semantics with signed-region inference and no public-cloud dependency | Regulated-industry differentiator; LocalStack charges Enterprise for this | M | Enterprise |
| Air-gapped offline delivery | **Delivered (repository)** | Deterministic signed bundle with server/CLI/operator binaries, emulator/enterprise/site images, Helm, docs/OpenAPI, license, installer, SPDX/SLSA metadata, offline verification, and no-pull Compose/Helm paths | Defense, finance, and sovereign buyers often cannot reach external services | M | Enterprise |
| ARM64 images | **Delivered** | Native `linux/arm64` containers and binaries, verified alongside `linux/amd64` release assets | Apple-silicon developer machines and ARM CI runners | S | Community |

### 4.5 Fidelity & coverage

| Feature | Status | Description | Why it matters | Effort | Tier |
|---------|--------|-------------|----------------|--------|------|
| Service coverage expansion | **Delivered / ongoing** | P1–P5 breadth is shipped: 63 AWS plus 7 Azure and 7 GCP services (77 total), with 300 passing conformance operations. Deeper operations/data planes remain tracked per service in `docs/aws-service-expansion.md` | Coverage breadth is the top evaluation criterion after fidelity | Ongoing | Community |
| Stateful scenario scripting | **Delivered** | Durable workspace-scoped ordered phases consume matching calls atomically, support pass-through/fault/latency/header responses, reset/repeat, and automatic healing after a non-repeating final phase | Deterministic failure-path testing without chaos randomness | M | Team |
| Request record/replay | **Delivered** | Capture sanitized emulator or read-only real-cloud traffic, export/import portable cassettes, replay only against Nimbus with structural diffs, and promote reviewed perfect evidence into deterministic conformance fixtures | Grounds fidelity in reality and produces reusable conformance evidence | L | Enterprise |
| Live cloud replicator | **Core delivered / ongoing** | Authenticated push and safe scheduled pull plus official AWS/Azure/GCP CLI normalizers hydrate identity-only versioned inventories with ownership, conflicts, prune, retries, SSRF controls, and HA leases; richer per-service attributes remain ongoing | Onboards teams from realistic starting state instantly; proven high-value paid feature | L | Enterprise |

### 4.6 Observability & cost

| Feature | Status | Description | Why it matters | Effort | Tier |
|---------|--------|-------------|----------------|--------|------|
| Prometheus metrics / OpenTelemetry | **Delivered** | Prometheus counters/latency plus optional OTLP tracing across the gateway and operational paths | Operators need emulator health in the same dashboards as everything else | S | Team |
| Request analytics | **Delivered** | Durable and cross-replica request analytics for volume, errors, latency, providers, services, operations, and status codes | Helps teams shrink slow tests and spot SDK misuse | M | Team |
| FinOps cost reports | **Delivered** | Static projected-cost admission plus per-workspace chargeback for estimated avoided cloud cost and bounded JSON/CSV export | Turns Nimbus into a provable ROI story: "this quarter Nimbus saved $X of test spend" | M | Team |
| Usage metering per team | **Delivered** | Daily provider/service calls, mutations, failures, transfer, latency, workspace-hours, resource-hours, and storage byte-hours | Foundation for fair-scale limits and internal showback | M | Enterprise |
| Opt-in anonymized product telemetry | **Delivered** | Disabled everywhere by default; explicit HTTPS/loopback opt-in sends only fixed-category aggregate provider/feature counts, version/runtime and ephemeral process/timing data, with exact API/dashboard preview and no identifiers/paths/payloads | Supports evidence-based product decisions without making operational telemetry or offline use a tracking channel | S | Shared platform |

### 4.7 Extensibility

| Feature | Status | Description | Why it matters | Effort | Tier |
|---------|--------|-------------|----------------|--------|------|
| Plugin SDK | **Delivered** | Stable `nimbus.plugin/v1` SDK with TLS-first out-of-process gRPC plugins and dynamic custom-provider discovery | Community contributes long-tail service emulations; customers emulate internal/proprietary clouds | L | Community SDK; Enterprise for private plugin support |
| Webhook / event bus | **Delivered** | Durable workspace events and HMAC-signed at-least-once webhooks with filters, leases, retry, inspection, and redelivery | Lets teams build custom automation on top of Nimbus without forking | S | Team |
| OpenAPI-generated mocks mode | **Delivered** | Persistent workspace-scoped OpenAPI 3.x JSON mocks with examples, deterministic schema synthesis, templates, and local references | Covers the long tail of SaaS APIs in test environments | M | Team |
| gRPC service expansion | **Delivered** | Official Firestore plus documented Nimbus KMS gRPC compatibility subsets over shared HTTP state | Fidelity for clients that negotiate gRPC first | M | Community |

### 4.8 Commercial packaging

| Item | Status | Sketch |
|------|--------|--------|
| Tiers | **Source capabilities delivered; commercial launch external** | **Community (MIT, free):** emulator, operational dashboard, CLI, Terratest helper, and conformance suite. **Team (~$30–40/dev/mo, anchored below LocalStack Base/Ultimate per LocalStack public pricing, 2026):** RBAC, sandboxes, state pods, previews, FinOps reports, and metrics. **Enterprise (custom):** SSO/SCIM, K8s operator, chaos, replicator, air-gap, GovCloud, metering, SIEM export, and support SLA. |
| Support SLAs | **Repository assets delivered; staffed SLA external** | Public policy, non-binding schedule template, security policy, and intake assets are delivered. A named channel, response commitment, and support window bind only through an executed Order Form and staffed support operation. |
| Marketplace listings | **Readiness delivered; publication external** | AWS/Azure/GCP/GitHub readiness checklist and status manifest are delivered; provider review, public listings, billing, and private offers remain external work. |
| Licensing / key management | **Delivered** | Signed offline v1/v2-compatible licenses, feature/workspace entitlements, bounded signed grace, safe read/export/delete expiry, and off/warn/enforce rollout. Production issuance keys remain outside the repository. |
| Telemetry | **Delivered, opt-in only** | Product usage reporting is off by default and separate from Prometheus/OTLP; deployment-only opt-in, validated destination, bounded aggregate schema, no identifiers/payloads, and exact read-only preview are implemented. |

---

## 5. Phased rollout

### Phase 1 — Delivered in source (historical 0–3 month horizon)

| Deliverable | Status | Current result / remaining exit |
|-------------|--------|---------------------------------|
| `nimbus-terratest` Go module + `/terratest` in-repo package | **Delivered in repository; publication pending** | The importable `nimbus/terratest` helper covers all three providers, lifecycle, fixtures, snapshots, evidence, chaos, and clock controls. Publishing a separately versioned public module remains release work. |
| Built-in `nimbus test` with ephemeral isolation and reaper | **Delivered** | The emulator image directly runs mounted modules with bundled Go/OpenTofu, separate module/state paths, transparent private auth, JUnit/evidence, timeout/signal cleanup, and final-runtime smoke. Shared-instance isolation and the original combined 32-way/eight-SIGKILL/reaper gate are automated. |
| Fixtures + snapshot/restore | **Delivered** | Tfstate seeding and snapshot/restore round trips are covered by automated tests. |
| CI templates (GitHub Actions, GitLab CI, Jenkins) + JUnit export | **Delivered** | Copy-paste templates, request-derived JUnit, session evidence archives, and pull-request previews are shipped. |
| API conformance suite | **Delivered / ongoing** | The public score covers all 77 registered services with 300 passing operations, zero failures, and five documented Docker-only skips; recurring real-cloud drift calibration remains ongoing. |

### Phase 2 — Delivered in source (historical 3–9 month horizon)

| Deliverable | Status | Current result / remaining exit |
|-------------|--------|---------------------------------|
| SSO (OIDC and SAML), SCIM, RBAC, API tokens, per-developer sandboxes | **Delivered** | Authenticated shared deployment, structural workspace isolation, dynamic identity/group grants, scoped tokens, service toggles, and quotas are shipped and verified. |
| Shared/remote state pods + workspace management + locking | **Delivered** | Versioned snapshots, upload/download, SQLite/PostgreSQL restore paths, memberships, CLI/dashboard management, and owner/admin locks are shipped. |
| Helm chart + operator; horizontal scaling on Postgres | **Delivered** | Helm, raw manifests, four operator CRDs, HPA, readiness, shared-state invalidation/feeds, leases, and the two-replica HA gate pass. |
| Chaos/fault injection + deterministic clock | **Delivered** | Workspace-scoped rules and clocks are configurable through API/dashboard and exposed through the Terratest helper. |
| Team tier commercially available | **Source ready; commercial launch external** | Signed tier/feature licensing and documentation are live in the repository; billing, sales operations, and public commercial availability remain external. |

### Phase 3 — Core delivered; external exits remain (historical 9–18 month horizon)

| Deliverable | Status | Current result / remaining exit |
|-------------|--------|---------------------------------|
| Live cloud replicator + record/replay fidelity pipeline | **Core delivered / ongoing** | Versioned inventories are mirrored, official CLI outputs normalize safely, replay diffs are durable, reviewed perfect replays promote to fixtures, and a scheduled calibration engine consumes reviewed cassettes. Richer provider attributes and the first maintained real-cloud corpus remain. |
| Marketplace listings (AWS/Azure/GCP, GitHub) + private offers | **Readiness delivered; publication external** | Checklists, status manifest, support/security assets, signed distribution, and licensing are ready; provider approval, billing, public listings, and the first marketplace-sourced contract remain external. |
| Air-gapped delivery + GovCloud/sovereign mode | **Repository implementation delivered; customer acceptance external** | Signed offline bundles, verification/install paths, no-pull Compose/Helm, and sovereign partition behavior pass; customer-specific signing and formal disconnected-environment acceptance remain external. |
| Usage metering per team + SCIM + SIEM export | **Delivered** | Durable daily metering/chargeback, SCIM User/Group lifecycle, retention, signed at-least-once SIEM delivery, and governance UI/API are shipped and verified. |

### Post-1.0 developer ecosystem — Source implementation delivered

| Deliverable | Status | Required exit |
|-------------|--------|---------------|
| Terraform module marketplace | **Core delivered / ongoing** | Live and signed private/offline catalogs, strict acknowledged Registry links, exact inputs/engines, plan-only analysis, source-tree digests, persisted workspace history, dashboard/API/docs, and fail-closed startup are delivered, plus bubblewrap namespace isolation of engine runs with per-report sandbox evidence. Network-egress filtering, cgroup limits, provider mirror/lock automation, dual-engine comparison and public longitudinal score presentation remain. |
| Terratest AI generation per module | **Delivered / review-gated** | Deterministic schema inspection works without AI; explicit AI mode sends schema only to an operator-configured safe endpoint, validates 1–20 returned cases, writes review metadata, and never executes until the operator sets the run gate. Real model quality/privacy approval remains deployment-specific. |
| Terragrunt resource-mocking integration | **Delivered** | Current `run --all` plan/validate orchestration, endpoint injection, fixture seeding, lifecycle/evidence, checksum-pinned binary, and reviewed native dependency mocks are included. Apply/destroy and silent mock fallback are unavailable. |
| Enterprise SSO adoption kits | **Delivered / tenant acceptance external** | Secret-free Okta, Entra, and Keycloak templates/checklists plus exact safe OIDC discovery validation are implemented on top of delivered OIDC/SAML/SCIM. Tenant policies/assignments still require a real browser/deprovisioning acceptance test. |

---

## 6. Risks & open questions

| Risk / question | Assessment | Mitigation / next step |
|-----------------|------------|------------------------|
| **Cloud provider API drift** — AWS/Azure/GCP change APIs continuously; emulation rots silently. | High likelihood, high impact on trust. | The conformance suite (Phase 1) is the primary defense: replay against recorded real responses, publish scores, treat regressions as release blockers. Record/replay (Phase 3) automates drift detection. Open question: cadence and cost of re-recording real-cloud traffic. |
| **Trademark / legal exposure** — emulating proprietary APIs and using provider names. | Moderate; API reimplementation has favorable precedent, but branding misuse is self-inflicted. | Legal review of naming/branding ("compatible with AWS APIs" vs implying endorsement); avoid provider logos; seek counsel before marketplace listings. Open question: whether any provider's marketplace terms restrict emulator listings. |
| **Terraform native test encroachment** — HashiCorp keeps absorbing testing use cases. | Real at the unit layer; structurally incapable of replacing multi-cloud API-behavior E2E. | Position explicitly as the complement: native tests for config logic, Nimbus for behavior. Track Terraform releases each quarter for overlap. The native `nimbus` Terraform provider now ships for plan-time module validation (`apps/provider`, data source only); test-time endpoint injection remains an open follow-up for that provider. |
| **LocalStack's moat** — 110+ AWS services, brand, marketplace presence, enterprise references. | Cannot win a coverage race soon; should not try. | Win on multi-cloud, testing-first workflows, and MIT trust; price Team below Base/Ultimate. Open question: how deep must AWS fidelity be before Terratest users accept Nimbus for AWS-heavy suites — answer with conformance data, not opinion. |
| **Support burden of MIT open source** — free users consume maintainer time; enterprise buyers demand SLAs the team can't yet honor. | Grows with adoption; the LocalStack-style freeze is the failure mode to avoid. | Clear tier boundaries and a public support policy from day one; docs-first support; convert heavy free users with Team features rather than closing the core. Open question: at what community size does a dedicated support rotation become mandatory? |
| **Module/AI supply-chain risk** — marketplace modules or generated Terratest code could execute unreviewed code, expose state, or hallucinate unsupported assertions. | High impact if automation is trusted by default. Curated modules remain preferred; pasted modules are explicit opt-in and engine runs execute inside a bubblewrap namespace sandbox confined to the disposable workspace. | The delivered URL allowlist, exact pin, trust labeling, per-run acknowledgement, controlled credentials, no-apply rule, redaction, signed catalogs, immutable source digests, offline catalog mode, bubblewrap sandbox with per-report evidence, schema-only AI input, and generated-code review gate limit exposure. Network-egress filtering, cgroup limits, kernel-level (gVisor/Kata) runners for Kubernetes, provider mirror/lock automation, deployment-specific AI approval, and conformance-backed public compatibility scores remain hardening exits rather than follow-up polish. |

---

## How to use this document

This roadmap is a working alignment artifact, not a fixed plan. Product and engineering leads should use Section 4 as the status-tracked epic inventory, Section 5 to compare delivered phases with their remaining engineering or external exits, and Section 6 as a standing agenda for leadership review each quarter. The implementation-status ledger linked near the top is the source of truth for shipped-vs-remaining claims and release evidence. Section 3 doubles as the design brief for the P0 flagship. Revisit the competitive facts in Section 2 semi-annually, as LocalStack pricing and tier composition change frequently. External claims marked "(per LocalStack public pricing, 2026)" should be re-verified before reuse in sales or marketing material.
