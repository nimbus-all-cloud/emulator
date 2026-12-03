# Nimbus emulator overview and competitive comparison

**Reviewed:** 2026-12-03

**Nimbus baseline:** repository version 1.2.0

This is a documentation comparison, not an independent compatibility benchmark.
Service counts are the projects' published counts and do not imply equal API
operation coverage or behavioral fidelity. Validate the exact SDK calls,
Terraform resources, failure behavior, and data-plane semantics used by your
application against each candidate.

## What Nimbus is

Nimbus is an MIT-licensed, self-hosted local cloud emulator and operations
control plane. Its distinguishing scope is one authenticated environment for
AWS, Azure, and GCP, with provider APIs, workspaces, an operational dashboard,
SDK credential injection, infrastructure visualization, and module validation.
It is intended for local development, integration testing, CI, and disposable
preview environments—not as a production cloud replacement.

The emulator repository now has a server-only boundary. It builds the emulator
server and SDK proxy; general operational CLI commands and `nimbus test`
orchestration belong to the separate CLI/client tooling. Terratest executes on
the developer machine or CI runner against a running emulator service.

## Product tour

### Cloud and application surfaces

- **77 registered services:** 63 AWS, 7 Azure, and 7 GCP services according to
  the repository's current product documentation. Treat this as registered
  service scope, not full-provider parity.
- **Provider gateway:** standard SDK/CLI and Terraform-oriented endpoints for
  the supported AWS, Azure, and GCP API subsets.
- **Authenticated dashboard:** resource and service inspection, live and
  Terraform-derived topology, workspaces, sessions, request/audit visibility,
  governance, fidelity, chaos, cost, observability, and Marketplace workflows.
- **Automatic SDK proxy:** listens separately from the control plane, injects
  short-lived Nimbus credentials/workspace/session headers, and preserves the
  client's cloud provider authorization headers.
- **Workspaces and identity:** isolated workspaces with dashboard sign-in,
  scoped API tokens, RBAC, and optional OIDC/SAML/SCIM integration.

### Infrastructure and testing workflows

- **Topology:** visualizes live resources and Terraform state/plan graphs,
  including nested cloud boundaries, resource relationships, selection,
  inspection, zoom/pan, and manual arrangement.
- **Module Marketplace:** validates modules with bundled Terraform/OpenTofu and
  Terragrunt support. Validation is plan-only and runs in a disposable,
  restricted workspace; private signed catalogs and offline mirrors are
  supported.
- **Terratest:** existing Go/Terratest suites run directly on the host or CI
  runner. Set the provider endpoint and dummy local credentials to the running
  Nimbus service; `scripts/verify-terratest-example.sh` is the canonical S3
  example.
- **Fidelity and drift:** reviewed cassette capture/replay, response diffs, and
  JSON/JUnit evidence. The emulator-owned `cmd/drift` command supports the
  scheduled replay workflow without downloading the separate CLI repository.
- **Operations:** SQLite by default, PostgreSQL through `DATABASE_URL`, health
  and readiness APIs, Prometheus metrics, optional OTLP traces, chaos controls,
  retention and governance features. Product-usage telemetry is off by default
  and separate from operational observability.

### Deployment and security defaults

- One container image for the emulator and embedded dashboard, with multi-arch
  `linux/amd64` and `linux/arm64` build support.
- Port **1704** exposes the authenticated control plane and dashboard. Port
  **1705** is the SDK proxy; Compose binds it to host loopback by default
  because it carries an ephemeral provider credential.
- Authentication defaults on in the published image. `NIMBUS_AUTH=0` is an
  explicit local recovery/development exception, not the recommended shared
  deployment mode.
- SQLite state is stored under `/app/data`; the container runs as UID 10001.
  Optional Docker-backed services require explicit Docker daemon access and
  increase the trust boundary.
- Docker Compose, Helm, raw Kubernetes manifests, an operator, and air-gap
  packaging are present. Real high availability, external identity providers,
  and formally disconnected customer environments still require environment-
  specific acceptance testing.

### Source map

| Area | Location |
|---|---|
| Server composition and lifecycle | `pkg/app/`, `cmd/server/` |
| Standalone SDK proxy | `cmd/proxy/` |
| Emulator-owned drift replay | `cmd/drift/` |
| Provider services and admin APIs | `pkg/` |
| React dashboard | `dashboard/` |
| Terratest helpers | `terratest/`, `serverkit/` |
| Deployment | `compose.yaml`, `deploy/` |
| Air-gap packaging | `distribution/airgap/` |
| Verification | `Makefile`, `scripts/`, `tests/` |

### Current limitations to keep visible

- Nimbus implements selected service subsets; a green local run does not prove
  complete cloud parity. Real-cloud contract and drift coverage remain essential.
- Some service implementations are control-plane simulations rather than real
  guest execution or network data planes. Check the service-specific behavior.
- Docker-backed resources share the host daemon's trust and resource boundary;
  Marketplace sandboxing is not a VM or microVM isolation guarantee.
- Registry/provider downloads may require network access unless a reviewed
  mirror and lock strategy is configured.
- The separate CLI remains useful for client-side workflows, but it is no longer
  compiled into or dispatched by the emulator image.

## Competitive snapshot

| Dimension | **Nimbus** | **LocalStack** | **MiniStack** | **miniblue** | **floci-gcp** |
|---|---|---|---|---|---|
| Primary cloud scope | AWS, Azure, GCP in one environment | AWS; a separate Azure public preview is documented | AWS | Azure | GCP; other Floci family members cover other clouds |
| Published service scope | 77 registered services: 63 AWS / 7 Azure / 7 GCP | 80+ overall in getting-started docs; current plan table lists 30+ Hobby, 55+ Base, 110+ Ultimate | 60+ AWS | 28 Azure | 27 GCP on its product page; README details broad GCP categories |
| Core implementation | Go | Python legacy repository; current commercial distribution | Python | Go | Java/native image |
| Standard SDK/CLI and Terraform workflows | Yes, for supported subsets; authenticated proxy included | Yes; AWS SDK/CLI, Terraform, CDK, CloudFormation | Yes; SDK/CLI, Terraform, CDK, Pulumi | Yes; Azure SDKs, Terraform, Pulumi, curl | Yes; GCP SDKs, gcloud, Terraform/OpenTofu |
| Protocol emphasis | Multi-provider HTTP APIs plus selected gRPC services | Broad AWS API emulation | AWS wire behavior, HTTP/2, optional real backends | Azure REST/management and storage APIs | GCP REST plus protobuf/gRPC on one shared port |
| Integrated operational UI | Built-in authenticated multi-cloud dashboard and topology | Web App/sandbox and plan-dependent platform features | Separate StackPort UI listed as an ecosystem integration | No integrated operations UI established in the reviewed README | No integrated operations UI established in the reviewed README |
| Persistence | SQLite by default; optional PostgreSQL | Plan-dependent local persistence/state management and Cloud Pods | Opt-in file persistence with `PERSIST_STATE=1` | Opt-in file or PostgreSQL persistence | Memory, persistent, hybrid, and WAL modes |
| Isolation and identity | Authenticated workspaces, RBAC, scoped tokens, optional OIDC/SAML/SCIM | Accounts/auth tokens; advanced IAM and SSO/SCIM depend on plan | Multi-account and multi-region state keyed by AWS identity/region | No comparable multi-tenant control plane established in reviewed docs | Project-ID isolation; documented IAM enforcement covers only listed services/operations |
| Real sidecar/data-plane execution | Selected Docker-backed services, including database/Kubernetes workflows | Available for selected services; exact behavior is service-specific | RDS, ElastiCache, ECS, Lambda and others can use real processes/containers | Optional PostgreSQL, Redis, Docker ACI, and k3s AKS backends | Cloud SQL, Cloud Run, GKE, Kafka, and BigQuery sidecars/backends |
| Testing extras | Terratest helpers, conformance/fidelity replay, drift artifacts, chaos, topology, plan-only module validation | Extensive integrations; Cloud Pods, previews, IAM and chaos vary by plan | Reset/init hooks, Testcontainers modules, Step Functions mock configuration | Local Azure examples and parity documentation | Testcontainers examples and multi-SDK/Terraform compatibility suites |
| Deployment | Docker, Compose, Helm, Kubernetes/operator, air-gap assets | Local container/CI; enterprise deployment and air-gap options | PyPI, Docker, Compose, Testcontainers | Homebrew, binary, Docker, Helm | Docker/Compose, native image, Testcontainers |
| License and commercial model | MIT repository; optional commercial license enforcement exists as a product capability | Account-based plans; Hobby is non-commercial, Base $39 and Ultimate $89 per license/month billed annually at review time; Enterprise custom | MIT; no account or paid feature gates | MIT; no account required | MIT; no account or paid feature gates |
| Public project state at review time | Active local development; this comparison does not independently measure release cadence | Current product is maintained; legacy `localstack/localstack` repository is archived and no longer receives Community updates | Public repository non-archived; last push reported 2026-12-03 | Public repository non-archived; last push reported 2026-12-02 | Public repository non-archived; last push reported 2026-12-03 |

## Practical selection

- **Choose Nimbus** when a single multi-cloud control plane, authenticated team
  workspaces, dashboard/topology, module validation, governance, and fidelity
  workflows matter more than having the deepest coverage in one cloud.
- **Choose LocalStack** when AWS breadth, vendor support, mature integrations,
  and commercial platform features justify account and licensing requirements.
- **Choose MiniStack** for a free MIT AWS-focused alternative with broad published
  coverage, account/region isolation, Testcontainers, and optional real backends.
- **Choose miniblue** for a small, focused Azure emulator with standard
  Terraform/Pulumi/SDK workflows and optional real backends.
- **Choose floci-gcp** for GCP-specific SDK/gcloud/Terraform testing, especially
  when shared-port REST+gRPC behavior and configurable persistence are priorities.

For an adoption decision, run the same representative application suite against
Nimbus and the relevant single-cloud specialist. Measure supported operations,
error semantics, state isolation, startup/resource use, and CI operational cost;
do not select from the service-count row alone.

## Primary sources

All web sources were accessed on 2026-12-03.

1. Nimbus repository: `README.md`, `compose.yaml`, `FEATURES.md`, `LICENSE`,
   `docs/container-release.md`, and `terratest/INTEGRATION.md` (local source).
2. LocalStack, [Getting started](https://docs.localstack.cloud/aws/getting-started/)
   and [current plans, feature entitlements, and Community-status FAQ](https://www.localstack.cloud/pricing).
3. LocalStack, [legacy repository metadata](https://api.github.com/repos/localstack/localstack).
4. MiniStack, [official repository and feature/configuration documentation](https://github.com/ministackorg/ministack)
   and [repository metadata](https://api.github.com/repos/ministackorg/ministack).
5. miniblue, [official repository, service list, Terraform and persistence documentation](https://github.com/moabukar/miniblue)
   and [repository metadata](https://api.github.com/repos/moabukar/miniblue).
6. Floci GCP, [official repository, protocols, service notes, storage modes and compatibility tests](https://github.com/floci-io/floci-gcp),
   [product page](https://floci.io/gcp/), and [repository metadata](https://api.github.com/repos/floci-io/floci-gcp).
