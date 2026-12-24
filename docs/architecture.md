# Architecture

How Nimbus turns one process and one port into three clouds. This page covers request routing, the single-port HTTP/gRPC design, the state store schema, the service contract every emulated service implements, the Docker fallback chain, and the audit/inspector pipeline.

## The 30-second picture

```
 aws cli ─────────────►┌───────────────────────────────────────────────┐
 azure cli ───────────►│              Nimbus gateway  :1704            │
 gcloud / terraform ──►│                                               │
 dashboard (optional) ─►│  h2c server (HTTP/1.1 + HTTP/2 + gRPC)        │
                       │     │                                         │
                       │     ▼                                         │
                       │  routing layer (prefix → Host → AWS signals)  │
                       │     │                                         │
                       │     ▼                                         │
                       │ auth → governance → fidelity → chaos/audit  │
                       │     │                                         │
                       │  ┌──┴───┐  ┌─────────┐  ┌────────┐            │
                       │  │ AWS  │  │  Azure  │  │  GCP   │  services  │
                       │  └──┬───┘  └────┬────┘  └───┬────┘            │
                       │     └───────────┼───────────┘                 │
                       │                 ▼                             │
                       │     unified state store (SQLite / Postgres)   │
                       └───────────────────────────────────────────────┘
```

One binary, one port. The same listener can serve the embedded operational SPA
(`/dashboard`, with `/` redirecting there when its startup gate is enabled),
returns a headless status/route `404`s when disabled, serves public-site redirects (`/docs`),
the admin REST API (`/api/v1/...`), OpenAPI/Swagger (`/openapi.yaml`,
`/swagger`), `/metrics`, all 77 built-in emulation services, dynamically loaded
plugins, and Pub/Sub/Firestore/KMS gRPC compatibility APIs. The public landing
and documentation SPA is built independently from `apps/site/` and is never copied
into the emulator image.

`pkg/featuregate` owns reversible product-surface decisions. Its initial
`dashboard` gate changes presentation routing only and is evaluated per request.
Flagsmith OSS is the default remote provider (`NIMBUS_FLAGSMITH_ENABLED=1`):
backend polling updates the cached value at runtime, with
`NIMBUS_DASHBOARD_ENABLED` as the initial/offline fallback and the last
successful value retained during outages (or when the server key is missing).
The gate sits outside provider dispatch, authentication, authorization,
persistence, and licensing. The image, source, Compose, Helm, and raw manifests
select the dashboard by default; headless mode is an emergency recovery option.
See [Feature Delivery and Dashboard Recovery](feature-delivery.md).

`internal/logging` owns the independent runtime verbosity contract. The server
constructs one structured logger from `NIMBUS_LOG_LEVEL` and passes it through
the application dependency graph. Its outer HTTP middleware assigns a
correlation ID before routing, emits safe DEBUG summaries for successful
requests, WARN summaries for 4xx responses, and ERROR summaries for 5xx
responses; the gRPC inspector uses the same safe field set. Provider
authorization denials add credential-free reasons and hints. Query strings,
arbitrary headers other than the request-correlation ID, and bodies are
excluded from process logs regardless of verbosity.

## Single-port h2c + gRPC design

`internal/gateway/server.go` wraps the root handler in `h2c.NewHandler`, so
the port speaks cleartext HTTP/2 as well as HTTP/1.1. A small handoff in front
of the handler splits traffic:

```
request ──► ProtoMajor == 2 AND Content-Type starts with "application/grpc"?
              │                                    │
             yes                                   no
              ▼                                    ▼
        grpc.Server                          root HTTP mux
        (Pub/Sub, Firestore, KMS)             (admin API, SPA,
                                                emulation endpoints)
```

Pub/Sub, Firestore, and KMS implement `gateway.GRPCService` on the shared
`grpc.Server` — no second port. Pub/Sub and Firestore use their official
Google protobuf APIs; KMS uses the documented Nimbus-only
`nimbus.aws.kms.v1.KMS` compatibility contract because AWS has no KMS gRPC
service. Client libraries connect
with an insecure channel to `localhost:1704` (or `PUBSUB_EMULATOR_HOST`).
Unary and stream interceptors resolve the same authenticated workspace,
service permissions, token scopes, request records, and mutation audits as
the HTTP provider path.

## Request routing decision flow

For every request that reaches the provider router (`internal/gateway/router.go`),
the provider is resolved in strict priority order:

```
                        ┌──────────────────────────┐
                        │ incoming HTTP request    │
                        └────────────┬─────────────┘
                                     ▼
                 1. path starts with /aws/, /azure/, /gcp/?
                    → strip prefix, provider = matched
                                     │ no
                                     ▼
                 2. Host is {provider}.localhost or *.{provider}.localhost?
                    → provider from Host, full path kept
                                     │ no
                                     ▼
                 3. AWS implicit signals on the bare host?
                      X-Amz-Target: DynamoDB_20120810.*  → aws/dynamodb
                      X-Amz-Target: AmazonEC2ContainerServiceV20141113.*
                                                         → aws/ecs
                      X-Amz-Target: AWSWAF_20190729.*    → aws/wafv2
                      X-Amz-Target: TrentService.*       → aws/kms
                      X-Amz-Target: AWSEvents.*          → aws/events
                      X-Amz-Target: AWSStepFunctions.*   → aws/stepfunctions
                      form POST Action=CreateQueue       → aws/sqs (Action table)
                      form POST Action=PutMetricData     → aws/cloudwatch
                      Authorization: AWS4-HMAC-SHA256
                        Credential=akid/date/region/s3/aws4_request
                                                         → aws/s3 (cred scope)
                                     │ no
                                     ▼
                 4. gRPC :path /google.pubsub.v1.*, /google.firestore.v1.*,
                    or /nimbus.aws.kms.v1.* (handled by h2c handoff)
                                     │ no
                                     ▼
                 5. path-style S3 fallback (/{bucket}/{key}) if S3 registered,
                    else 404 {"error":"unknown service",
                              "hint":"use /aws/, /azure/, /gcp/ prefixes"}
```

Within a provider, the service is chosen by the AWS implicit signals first
(exact `Action → service` table, then prefix heuristics, then the SigV4
credential scope), then by **probing each service's mux and keeping the
longest matching Go 1.22 pattern** — which is why broad catch-alls (S3's
`/{bucket}/{key...}`, GCS signed URLs) never shadow specific routes like
`/vaults/...` or `/v1/...`.

Before dispatch, the outer auth interceptor resolves an identity and
workspace. Local accounts use Argon2id (with login-time migration of legacy
hashes); OIDC and signed SAML identities resolve through stable external
subjects, while SCIM owns directory provisioning. Current external group
claims are mapped dynamically into deployment/workspace roles, so removing a
claim or mapping revokes derived access on the next request. See
[Enterprise identity](https://github.com/nimbus-all-cloud/site/blob/main/docs/identity.md). A separate cloud-location context resolves region/partition from
Nimbus headers and AWS SigV4 without changing authorization. The router then
consults the workspace-local enable/disable flag
from `service_config`; a disabled service gets
`403 {"error":"service disabled","provider":...,"service":...}`.
The governance interceptor then applies a shared-database rate window and
advisory mutation locks, meters the resolved call, and delegates generic
resource admission to the registry transaction. Resource count, projected
cost, and serialized registry storage limits are therefore enforced in the
same SQLite write or PostgreSQL per-workspace advisory-locked transaction as
the create. See [Enterprise governance](https://github.com/nimbus-all-cloud/site/blob/main/docs/governance.md).
After admission, the fidelity interceptor records matching active emulator
captures through the shared sanitizer. Chaos and service dispatch still run
normally, and the completed sanitized response is appended to the capture.
Replay re-enters this same router through an unforgeable in-process context;
it never resolves or calls a recorded real-cloud host. See
[Fidelity capture, replay, and replication](https://github.com/nimbus-all-cloud/site/blob/main/docs/fidelity.md).

## The service contract

Every built-in emulated service — all 77 of them — and each loaded plugin
implements one interface
(`internal/gateway/service.go`):

```go
type Service interface {
    Provider() string                  // "aws" | "azure" | "gcp"
    Name() string                      // "s3", "sqs", "pubsub", ...
    Migrations() []db.Migration        // DDL owned by this service
    RegisterHTTP(mux *http.ServeMux)   // mount emulation endpoints
    //                                  // (mux sees provider-stripped paths)
}

type GRPCService interface {           // optional (Pub/Sub, Firestore, KMS)
    Service
    RegisterGRPC(s *grpc.Server)
}

type LifecycleService interface {      // optional background evaluator
    Start() error
    Close()
}
```

Services receive `gateway.Deps{Store, Docker, Logger, Config, Observer}` — a
nil-safe Docker client and bounded metrics observer included. Provider packages expose
`func Services(d gateway.Deps) []gateway.Service`; the single composition root
(`internal/app`) opens the store, applies every service's migrations, registers
every service on the router, mounts the admin API, starts lifecycle services,
and builds the h2c server. `cmd/server` and the Terratest helper both reuse
that composition root.

## State store

The database is the source of truth: services write through on every mutation
and rebuild any in-memory caches lazily from it. SQLite (pure-Go
`modernc.org/sqlite`) by default; Postgres when `DATABASE_URL` is set. All SQL
is dual-dialect (`?` placeholders rebound by `Store.Rebind`, JSON as `TEXT`,
RFC3339 timestamps).

Migrations are embedded per service package, named
`<provider>/<service>/<seq>_<name>` (e.g. `aws/s3/001_init`), applied in
sorted order at startup and tracked in `schema_migrations`. Never edit an
applied migration — add a new one. Maintenance migrations are transactional;
SQLite writes one consistent `*.pre-workspaces-*.bak` before the first such
migration, while PostgreSQL uses an advisory transaction lock.

### Core tables (migration names `core/...`)

| Table | Purpose |
|-------|---------|
| `resources` | **The single enumeration point** — workspace-local generic registry (`id = provider/service/type/name`, `attributes` JSON, `cost_monthly`) consumed by dashboard, cost engine, and Terraform export |
| `audit_logs` | Workspace-local mutating calls, including denied calls, identity, session/request IDs, and status |
| `api_requests` | Workspace-local provider call inspector feed (req/resp bodies ≤ 4 KB) |
| `service_config` | Workspace-local service `enabled` flag + JSON config (PK `(workspace, provider, service)`) |
| `settings` | Key/value app settings |
| `resource_links` | Workspace-local topology edges (`from_id`, `to_id`, `link_type` ∈ `triggers`/`subscribes`/`reads`/`references`) |
| `cluster_events` | Short-lived ordered cross-replica invalidation/notification log |
| `test_sessions` | Workspace-local persisted test lifecycle and topology evidence |
| `governance_*` | Workspace quotas/rate windows, locks, daily usage, resource lifecycle, retention runs, and durable redacted SIEM delivery state |
| `fidelity_*` | Sanitized captures/interactions, replay scores/diffs, replication sources/runs, leases, and source ownership mappings |

Most data-plane services additionally own a *primary table* (workspace plus
the native identifier as a composite key,
`region` + `attributes` JSON + `created_at`/`updated_at`) plus fidelity tables
as needed. Compact control-plane emulators such as ECS, EKS, WAFv2, and the
20 AWS P2/P3 registrations use the
core `resources.attributes` document as their canonical state instead. Every
service MUST register on create and deregister on delete so the uniform view
stays in sync.

### Full table list (from a live database)

```
core:      resources, audit_logs, api_requests, service_config, settings,
           resource_links, schema_migrations, cluster_events, test_sessions
workspace: workspaces, workspace_members, workspace_service_permissions
auth:      auth_users, auth_tokens, auth_meta
team:      pods, pod_versions, pod_locks, chaos_rules, chaos_clock
governance: governance_quotas, governance_locks, governance_usage_daily,
            governance_rate_windows, governance_resource_events,
            governance_siem_sinks, governance_siem_deliveries,
            governance_retention_runs
fidelity:  fidelity_captures, fidelity_interactions, fidelity_replay_runs,
           fidelity_diffs, fidelity_replication_sources,
           fidelity_replication_runs, fidelity_replica_resources
aws:       aws_s3_buckets, aws_s3_objects, aws_s3_uploads, aws_s3_parts,
           aws_sqs_queues, aws_sqs_messages, aws_sns_topics,
           aws_sns_subscriptions, aws_dynamodb_tables, aws_dynamodb_items,
           aws_lambda_functions, aws_lambda_invocations, aws_iam_users,
           aws_iam_roles, aws_ec2_instances, aws_ec2_security_groups,
           aws_ec2_vpcs, aws_ec2_subnets, aws_rds_instances, aws_secrets,
           aws_secret_versions, aws_cw_log_groups, aws_cw_log_streams,
           aws_cw_log_events, aws_ecr_repositories, aws_ecr_images,
           aws_kms_keys, aws_kms_aliases, aws_ssm_parameters,
           aws_eventbridge_rules, aws_eventbridge_targets,
           aws_eventbridge_events, aws_kinesis_streams, aws_kinesis_records,
           aws_cloudwatch_metrics, aws_sfn_state_machines, aws_sfn_executions
azure:     azure_resource_groups, azure_keyvaults, azure_kv_secrets,
           azure_kv_keys, azure_vnets, azure_nsgs, azure_registries,
           azure_function_apps, azure_aks_clusters, azure_blob_containers,
           azure_blobs, azure_blob_blocks
gcp:       gcp_gcs_buckets, gcp_gcs_objects, gcp_pubsub_topics,
           gcp_pubsub_subscriptions, gcp_pubsub_messages,
           gcp_firestore_documents, gcp_secrets, gcp_secret_versions,
           gcp_run_services, gcp_sql_instances, gcp_gke_clusters
```

## Docker-backed services and the fallback chain

`internal/dockerx.Detect()` checks `DOCKER_HOST` / `/var/run/docker.sock` and
pings the daemon with a 2s timeout. Every Docker-backed service follows the
same contract:

```
create resource
      │
      ▼
docker.Available()?          (RDS, Cloud SQL → postgres:16-alpine / mysql:8;
      │                       EKS, AKS, GKE → rancher/k3s; Lambda → runtime image;
   yes│no                     Functions → configured image)
      │ │
      ▼ ▼
 run real container      simulated mode
 record endpoint/port    attributes get "simulated": true,
                         API behaves identically
```

Nimbus **never** errors because Docker is missing. You can see which mode a
resource is in via `GET /api/v1/resources/{id}` — simulated resources carry
`"simulated": true` in their attributes, and `/api/v1/health` reports
`docker_available`. Lambda adds a third rung: Docker → local `python3`/`node`
subprocess → simulated 200.

## Audit and request-inspector pipeline

Middleware wraps every provider call (`internal/gateway/middleware.go`):

```
provider request
      ▼
auth/workspace
  ├─ auth off → default workspace
  ├─ auth on, SDK → X-Nimbus-Token + bound workspace + role/service scopes
  ├─ auth on, dashboard HTTP → signed session + selected workspace/RBAC
  └─ rejected mutations → redacted denial audit
      ▼
governance / fidelity capture / chaos / workspace service availability
      ▼
recovery          panic → 500 {"error":"internal error"}
      ▼
inspector
  ├─ use authenticated identity when present, else best-effort cloud identity
  ├─ buffer request body (restored for the handler)
  ├─ record response status + body (≤ 4 KB each)
  ▼
service mux executes the operation
  ▼
on the way out:
  ├─ INSERT api_requests  (every call: method, path, status, latency_ms,
  │                        principal, req/resp bodies)
  └─ INSERT audit_logs    (mutating calls only: POST/PUT/PATCH/DELETE)
```

The dashboard **Requests** page tails workspace-filtered `api_requests` live over SSE
(`GET /api/v1/requests/stream`, ~1 push/second), and the audit feed is
`GET /api/v1/audit`. Store failures in the pipeline are logged, never fatal —
emulation correctness never depends on the log writers.

In a shared-PostgreSQL deployment the SSE cursor tails rows written by any
replica. A durable `cluster_events` bus invalidates chaos/clock evaluators;
EventBridge uses a database claim for single-fire scheduling. Prometheus
metrics remain per process except the database-derived resource gauges.

## Marketplace hardening pins

Module validation uses default-deny egress through an allowlisting proxy and per-run cgroup v2 CPU/memory ceilings. Unsupported resource isolation fails closed; no feature flag can disable egress, resource, reproducibility, tenant-isolation, or audit controls. Kubernetes production hardening selects an operator-installed gVisor `runsc` RuntimeClass with `RuntimeDefault` seccomp. Bubblewrap remains the development fallback only where supported, with explicit capability evidence rather than a strong-isolation claim.

Provider validation may be pinned to an HTTPS mirror and operator lock file. Dual-engine reports reuse the exact locked module and inputs for OpenTofu and Terraform. Public conformance history is a separate aggregate projection, never a publication of workspace-scoped validation reports. Runtime-controllable surfaces use the registered `marketplace_engine_comparison_reports` and `public_conformance_score_portal` flags, initially disabled with safe offline defaults. See `docs/INTERFACES.md`.

## Configuration

Everything is environment-driven (`gateway.ConfigFromEnv` / `db.ConfigFromEnv`):
`PORT` (1704), `DATABASE_URL` (unset → SQLite), `SQLITE_PATH`
(`./data/nimbus.db`), `PERSIST_STATE` (1), `DOCKER_HOST`,
`NIMBUS_DEFAULT_REGION` (`us-east-1`), `NIMBUS_ENABLE_ALL_SERVICES` (1),
`NIMBUS_AUTH` (on in the official image; unconfigured source default off),
`NIMBUS_PROXY_*` (automatic Docker SDK endpoint on port 1705),
`NIMBUS_METRICS` (on), standard OTLP exporter variables,
optional OIDC variables, and `NIMBUS_SITE_URL` (unset →
the project documentation on GitHub). The
public-site URL is used only for redirects from the embedded `/docs/*` routes.
Because state lives in the database,
restarting the process with the same `SQLITE_PATH` restores everything —
buckets, queues, topics, imported terraform state, cost estimates.
Pull replication additionally reads explicitly named
`NIMBUS_REPLICATION_AUTH_*` values at request time and rejects private targets
unless `NIMBUS_REPLICATION_ALLOW_PRIVATE=1`.

## Workspace boundary

Request context carries the active workspace through the admin API, provider
router, service handlers, store helpers, Terraform/cost engines, pods, chaos,
fidelity capture/replay/replication, and gRPC interceptors. With auth disabled,
middleware assigns `default`. With
auth enabled, browser/admin calls use a session or Bearer token plus
`X-Nimbus-Workspace`; dashboard HTTP provider calls reuse that signed session,
while external SDK provider calls use the separate `X-Nimbus-Token` so native
cloud authorization remains intact. See
[Workspaces and access control](https://github.com/nimbus-all-cloud/site/blob/main/docs/workspaces.md) for the full policy and purge
semantics.

---

Next: [API Reference](https://github.com/nimbus-all-cloud/site/blob/main/docs/api-reference.md) for every admin endpoint, or
[Contributing](contributing.md) to add your own service to this pipeline.
