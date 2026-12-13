# Nimbus — Unified Cloud Provider Emulator

**One gateway. Three clouds. Zero accounts.**

Nimbus is an open-source (MIT), containerized Go platform that unifies AWS, Azure, and GCP local emulation behind one gateway (`:1704`) with an embedded web Admin Dashboard enabled by default. Its landing page and documentation are a separately built public static site from the same repository. It lets DevOps, SREs, Cloud Architects, and Platform Engineers validate, test, and emulate cloud infrastructure decisions locally — no cloud accounts, credentials, or costs.

Architectural references (do NOT fork): ministack (AWS patterns), miniblue (Azure patterns), floci-gcp (GCP patterns). Release-line source builds use **Go 1.27.2+**; the exact toolchain is declared in `apps/emulator/go.mod`.

---

## 1. Repository Layout

```
/apps/emulator/cmd/server              → composition root
/apps/emulator/internal               → gateway, state, providers, enterprise features
/apps/emulator/dashboard              → embedded operational React SPA
/apps/emulator/api/openapi.yaml       → single canonical API contract
/apps/emulator/{sdk,terratest}        → public integration surfaces
/apps/emulator/tests                  → conformance, performance, and HA fixtures
/apps/site                            → independent public landing/docs SPA
/apps/provider                        → Terraform provider (plan-time module validation data source)
/docs                                 → private maintainer/project documentation
/apps/site/docs                       → curated public end-user documentation
/docs/project                         → roadmap, specifications, and archive
/deploy                               → Helm, Kubernetes, and operator assets
/distribution                         → release, marketplace, commercial, air-gap assets
/examples                             → copyable CI/integration examples
```

Go module path: `nimbus` (plain, no domain).

---

## 2. Tech Constraints (non-negotiable)

| Layer | Choice | Notes |
|-------|--------|-------|
| Language | Go 1.27.2+ | stdlib `net/http` ServeMux (Go 1.22 pattern routing) |
| SQLite driver | `modernc.org/sqlite` | pure Go, CGO-free |
| Postgres driver | `github.com/lib/pq` | via `DATABASE_URL` |
| gRPC | `google.golang.org/grpc` + `google.golang.org/genproto/googleapis/pubsub/v1` | NO protoc codegen — genproto ships generated types |
| h2c | `golang.org/x/net/http2/h2c` | gRPC + HTTP on one port |
| Docker | supported `github.com/moby/moby/{client,api}` modules | optional at runtime; fallback required |
| Dashboard | React 19 + Vite + Tailwind CSS | built to `dashboard/dist`, embedded via `embed.FS` |
| Public site | React 19 + Vite + Tailwind CSS | independently built to `apps/site/dist`; static hosting |
| API docs | OpenAPI 3.0 YAML at `/openapi.yaml` + Swagger UI at `/swagger` | hand-maintained YAML |
| Migrations | built-in runner (see §4.2) | no external migration tool |
| Deps policy | open-source only; prefer stdlib | keep `go.mod` lean |

Dialect rule: all SQL must run on BOTH SQLite and Postgres. Use `?` placeholders via a tiny rebind helper (`db.Store.Rebind`), `TEXT/INTEGER/BLOB/REAL` column types, store JSON as `TEXT`, timestamps as RFC3339 `TEXT` or INTEGER unix. Auto-increment: use `INTEGER PRIMARY KEY AUTOINCREMENT` on SQLite / `SERIAL` on Postgres behind a dialect helper (`db.Store.AutoID()`).

---

## 3. Gateway & Routing

### 3.1 Single port `:1704` serves
- Embedded dashboard `/dashboard` when its startup gate is enabled (`/` redirects there); headless JSON/route `404`s when disabled; `/docs*` always redirects to the public `NIMBUS_SITE_URL`
- Admin REST API `/api/v1/...`
- OpenAPI `/openapi.yaml`, Swagger UI `/swagger`
- Provider emulation endpoints (see §3.3)
- gRPC (h2c): requests with `Content-Type: application/grpc` are handed to the grpc.Server via `h2c.NewHandler`

### 3.2 Config (env)
| Var | Default | Meaning |
|-----|---------|---------|
| `PORT` | `1704` | listen port |
| `DATABASE_URL` | unset | Postgres DSN; unset → embedded SQLite |
| `SQLITE_PATH` | `./data/nimbus.db` | SQLite file location |
| `PERSIST_STATE` | `1` | when `1`, state survives restarts (default DB-backed anyway) |
| `DOCKER_HOST` | unset | enables real Docker-backed services when reachable |
| `NIMBUS_K3S_IMAGE` | `rancher/k3s:v1.34.1-k3s1` | optional pinned K3s image override for EKS/AKS/GKE private or air-gapped registries |
| `NIMBUS_DEFAULT_REGION` | `us-east-1` | default region |
| `NIMBUS_LOG_LEVEL` | `INFO` | immutable minimum runtime level: `DEBUG`, `INFO`, `WARN`, or `ERROR`; invalid values stop startup |
| `NIMBUS_SITE_URL` | project docs on GitHub | public landing/docs origin used for `/docs*` redirects |
| `NIMBUS_DASHBOARD_ENABLED` | `1` | initial/offline-fallback presentation gate; Flagsmith (default) can update it at runtime; set `0` for recovery/headless operation; invalid booleans stop startup |
| `NIMBUS_FLAGSMITH_ENABLED` | `1` | Flagsmith OSS backend-polled feature delivery (default); set `0` for env-only fallback |
| `NIMBUS_FLAGSMITH_SERVER_KEY` | unset | Flagsmith server/environment SDK key; required for remote evaluation (missing key falls back to env gate) |
| `NIMBUS_FLAGSMITH_URL` | unset | Flagsmith API base URL |
| `NIMBUS_FLAGSMITH_POLL_INTERVAL` | `30s` | remote feature refresh interval |
| `NIMBUS_FLAGSMITH_TIMEOUT` | `5s` | maximum remote feature request duration |
| `NIMBUS_ENABLE_ALL_SERVICES` | `1` | force-enable every catalog service on startup |
| `NIMBUS_AUTH` | `1` in official image; unset source default | require dashboard/admin/provider authentication; explicit false is local recovery |
| `NIMBUS_ADMIN_PASSWORD` | unset | initial `admin` password; bootstraps an empty auth database only |
| `NIMBUS_ADMIN_PASSWORD_RESET` | `0` | with `NIMBUS_ADMIN_PASSWORD` set, apply it to the existing `admin` account on restart |
| `NIMBUS_PROXY_ENABLED` | `1` in Docker; auto-off in Kubernetes | supervise the bundled `nimbus proxy` with the gateway |
| `NIMBUS_PROXY_LISTEN` | `0.0.0.0:1705` in image | internal SDK-proxy listener; publish to host loopback only |
| `NIMBUS_PROXY_PUBLIC_URL` | `http://localhost:1705` in image | advertised provider endpoint, including returned SQS/Lambda URLs |
| `NIMBUS_PROXY_WORKSPACE` | `default` | workspace for the ephemeral provider-only proxy credential |
| `NIMBUS_MARKETPLACE_TIMEOUT` | `5m` | module plan timeout; accepted range 30s–15m |
| `NIMBUS_MARKETPLACE_SANDBOX` | `auto` | Marketplace engine sandbox: `auto` uses bubblewrap namespaces when usable, `require` fails closed, `off` disables |
| `NIMBUS_MARKETPLACE_DEFAULT_ENGINE` | `terraform` | default Marketplace engine; `opentofu` or `terraform` |
| `NIMBUS_OPENTOFU_BIN` | `tofu` | trusted OpenTofu executable name/path |
| `NIMBUS_HASHICORP_TERRAFORM_BIN` | `/opt/nimbus-tools/terraform` in image | trusted HashiCorp Terraform executable name/path; overrides the bundled binary |
| `NIMBUS_TERRAFORM_BIN` | unset | deprecated generic engine override retained and identity-probed for upgrades |
| `TF_PLUGIN_CACHE_DIR` | unset | optional persistent Marketplace provider cache; unset uses a disposable cache inside each validation workspace |
| `NIMBUS_MARKETPLACE_ENDPOINT` | automatic proxy URL | explicit runner proxy endpoint for custom networking |

### 3.3 Provider/service resolution (in priority order)
1. **Path prefix**: `/aws/...`, `/azure/...`, `/gcp/...` → strip prefix, dispatch.
2. **Host header**: `aws.localhost`, `azure.localhost`, `gcp.localhost` (and `*.` subdomains) → dispatch with full path.
3. **AWS implicit** (endpoint-override SDK/CLI calls on the bare host):
   - `X-Amz-Target: DynamoDB_20120810.*` → dynamodb
   - Query param `Action=` with `x-amz-json` or form POST → sqs / sns / iam / sts (match Action name prefix)
   - `Authorization: AWS4-HMAC-SHA256 Credential=…/<region>/<service>/aws4_request` → service from credential scope
   - Path-style S3 (`/{bucket}/{key}`) as S3 fallback when none of the above match
4. **GCP gRPC**: `:path` `/google.pubsub.v1.Publisher/*` or `/google.pubsub.v1.Subscriber/*` → pubsub
5. Unmatched provider paths → `404` JSON `{"error":"unknown service","hint":"use /aws/, /azure/, /gcp/ prefixes"}`.

### 3.4 Credential passthrough
Any dummy credential is accepted without validation: AWS access keys, Azure SAS/connection strings/service principals, GCP service-account JSON/OAuth tokens. Never reject a request for bad credentials. The principal string (access key id / client id / SA email) is extracted best-effort for the audit log.

### 3.5 Core interfaces (`internal/gateway`)

```go
package gateway

type Deps struct {
    Store  *db.Store
    Docker *dockerx.Client   // nil-safe: Docker unavailable → simulated mode
    Logger *slog.Logger
    Config Config
}

// Every emulated service implements this.
type Service interface {
    Provider() string              // "aws" | "azure" | "gcp"
    Name() string                  // "s3", "sqs", "pubsub", ...
    Migrations() []db.Migration    // DDL owned by this service
    // RegisterHTTP mounts the service's emulation endpoints.
    // The mux patterns are already provider-scoped by the router
    // (e.g. an AWS service sees paths AFTER /aws stripping).
    RegisterHTTP(mux *http.ServeMux)
}

// Optional interface for resources with provider-owned state or external
// runtimes. The admin API invokes it with the authenticated request context
// before removing registry/topology state.
type ResourceDeleter interface {
    Service
    DeleteResource(ctx context.Context, typ, name string) error
}

// Optional provider-base fallback. App binds service.Name() and uses this
// only when the concrete service does not implement ResourceDeleter.
type ServiceResourceDeleter interface {
    Service
    DeleteServiceResource(ctx context.Context, service, typ, name string) error
}

// Optional interface for gRPC-capable services (GCP Pub/Sub).
type GRPCService interface {
    Service
    RegisterGRPC(s *grpc.Server)
}
```

Provider packages expose:
```go
func Services(d gateway.Deps) []gateway.Service   // internal/aws, internal/azure, internal/gcp
```

`cmd/server/main.go` composes: opens Store → applies all services' migrations → builds router → mounts admin API → serves embedded web UI → starts h2c server. Provider registration lists live ONLY in `cmd/server/registry.go` (owned by main agent during integration — subagents never edit it).

### 3.6 Middleware (gateway package, applied to all provider calls)
- **Provider authentication**: with auth enabled, external SDK HTTP/gRPC calls require a workspace-bound `X-Nimbus-Token` (or bundled proxy credential) so native cloud authorization remains untouched. Same-origin dashboard HTTP calls may use a signed login Bearer/cookie session and still pass workspace, membership, role, and service-enable checks. An explicit invalid `X-Nimbus-Token` never falls back to a cookie.
- **Audit**: every mutating call (POST/PUT/PATCH/DELETE) → row in `audit_logs`.
- **Request inspector**: EVERY provider call → row in `api_requests` (method, path, provider, service, status, latency_ms, principal, req/resp body truncated to 4KB).
- **Runtime logging**: `NIMBUS_LOG_LEVEL` filters one shared structured logger. The outer boundary assigns a request ID before routing; successful HTTP/gRPC summaries emit at DEBUG, 4xx HTTP summaries and authorization reasons at WARN, and 5xx summaries at ERROR. Process logs never include queries, credential/arbitrary headers, or bodies; only the request-correlation ID is retained.
- **Recovery**: panic → 500 JSON.
- Response recorder wrapper captures status + body.

---

## 4. Database (`internal/db`)

### 4.1 Store

```go
package db

type Migration struct { Name string; SQL string } // Name unique, e.g. "aws/001_s3"

type Store struct{ /* wraps *sql.DB + dialect */ }

func Open(cfg Config) (*Store, error)         // SQLite default; Postgres if DATABASE_URL
func (s *Store) ApplyMigrations(ms []Migration) error  // idempotent, tracked in schema_migrations(name PK, applied_at)
func (s *Store) Rebind(query string) string   // ? → $n on Postgres
func (s *Store) Dialect() string              // "sqlite" | "postgres"
```

### 4.2 Migration convention
Each service package owns `migrations.go` with `//go:embed` SQL files or inline SQL constants returned from `Migrations()`. Naming: `<provider>/<service>/<seq>_<name>` (e.g. `aws/s3/001_init`). Applied in sorted order at startup. Never edit an applied migration; add a new one.

### 4.3 Core tables (owned by `internal/db`, migration names `core/...`)

**`resources`** — generic registry, THE single enumeration point for dashboard, cost engine, and terraform export:

| col | type | notes |
|-----|------|-------|
| id | TEXT PK | `provider/service/type/name` (unique) |
| provider | TEXT | aws/azure/gcp |
| service | TEXT | s3, sqs, ... |
| type | TEXT | resource type, e.g. `bucket`, `queue`, `db_instance` |
| name | TEXT | display name |
| region | TEXT | |
| attributes | TEXT | JSON blob of full resource state |
| cost_monthly | REAL | last computed estimate (0 until cost engine runs) |
| created_at / updated_at | TEXT | RFC3339 |

```go
func (s *Store) RegisterResource(r Resource) error   // upsert
func (s *Store) DeregisterResource(provider, service, typ, name string) error
func (s *Store) ListResources(provider, service string) ([]Resource, error)
```

**Contract**: every service MUST `RegisterResource` on create and `DeregisterResource` on delete, IN ADDITION to its own service-specific tables. Service-specific tables hold operation-fidelity data; `resources` holds the uniform view.

**`audit_logs`**: id INTEGER PK AUTOINCREMENT, ts TEXT, provider, service, action (method+path), principal, detail TEXT, status INTEGER.

**`api_requests`**: id INTEGER PK AUTOINCREMENT, ts, provider, service, method, path, status INTEGER, latency_ms INTEGER, principal, request_body TEXT (≤4KB), response_body TEXT (≤4KB).

**`service_config`**: provider, service, enabled INTEGER (default 1), config TEXT JSON — PK(provider,service).

**`settings`**: key TEXT PK, value TEXT — dashboard/app settings.

### 4.4 Persistence
The DB is the source of truth. Services may cache in memory but MUST write-through on every mutation. On startup, state is already in the DB — nothing else to restore. In-memory-only caches must be rebuilt lazily from DB.

---

## 5. AWS Emulation (`internal/aws`) — reference: ministack

Endpoint style: AWS query protocol (form POST, `Action=` + `Version=`), JSON protocol (`X-Amz-Target`), REST-XML (S3). Errors in AWS XML/JSON error formats with proper HTTP codes.

| Service | Protocol | Required operations | Tables |
|---------|----------|--------------------|--------|
| **S3** | REST-XML (path + virtual-host style) | CreateBucket, DeleteBucket, ListBuckets, PutObject, GetObject, DeleteObject, ListObjectsV2, HeadObject, multipart (Create/UploadPart/Complete/Abort), versioning (enable, list versions), ACLs (canned) | `aws_s3_buckets`, `aws_s3_objects`, `aws_s3_uploads` |
| **SQS** | query | CreateQueue, GetQueueUrl, ListQueues, DeleteQueue, SendMessage, SendMessageBatch, ReceiveMessage (visibility timeout, max 10), DeleteMessage, PurgeQueue, GetQueueAttributes (ApproximateNumberOfMessages) | `aws_sqs_queues`, `aws_sqs_messages` |
| **SNS** | query | CreateTopic, ListTopics, DeleteTopic, Subscribe (sqs/http endpoints), Publish (fan-out to SQS subscriptions → enqueue), ListSubscriptions, Unsubscribe | `aws_sns_topics`, `aws_sns_subscriptions` |
| **DynamoDB** | JSON (`X-Amz-Target: DynamoDB_20120810.*`) | CreateTable (key schema, attrs), DeleteTable, ListTables, DescribeTable, PutItem, GetItem, DeleteItem, Query (partition key =, optional sort comparisons), Scan (with Limit), UpdateItem (SET basic) | `aws_dynamodb_tables`, `aws_dynamodb_items` (items as JSON) |
| **Lambda** | REST (2015-03-31 API) | CreateFunction (zip or code placeholder), ListFunctions, GetFunction, DeleteFunction, Invoke (sync) — runtimes python3.x + nodejs18+ | `aws_lambda_functions` |
| **IAM/STS** | query | CreateUser, GetUser, ListUsers, DeleteUser, CreateRole, GetRole, ListRoles, DeleteRole, PutRolePolicy, AttachRolePolicy (record only), STS AssumeRole → temp creds XML | `aws_iam_users`, `aws_iam_roles` |
| **EC2** | query | RunInstances, DescribeInstances, TerminateInstances, CreateSecurityGroup/DescribeSecurityGroups/DeleteSecurityGroup, AuthorizeSecurityGroupIngress, CreateVpc/DescribeVpcs/DeleteVpc, CreateSubnet/DescribeSubnets/DeleteSubnet | `aws_ec2_instances`, `aws_ec2_security_groups`, `aws_ec2_vpcs`, `aws_ec2_subnets` |
| **ECS** | JSON (`AmazonEC2ContainerServiceV20141113.*`) | Cluster, task-definition, service, task, and tag control-plane operations; task execution simulated | core `resources` registry |
| **EKS** | REST JSON (`/clusters...`) | Cluster, managed node-group, and add-on lifecycle | core `resources` registry; privileged, readiness-gated Docker k3s when available |
| **RDS** | query | CreateDBInstance (postgres/mysql), DescribeDBInstances, DeleteDBInstance | `aws_rds_instances` |
| **Secrets Manager** | JSON (`secretsmanager.*`) | CreateSecret, GetSecretValue, DescribeSecret, ListSecrets, DeleteSecret, PutSecretValue | `aws_secrets` |
| **CloudWatch Logs** | JSON (`logs_20140328.*`) | CreateLogGroup, DeleteLogGroup, DescribeLogGroups, CreateLogStream, PutLogEvents, GetLogEvents, FilterLogEvents (substring) | `aws_cw_log_groups`, `aws_cw_log_streams`, `aws_cw_log_events` |
| **WAFv2** | JSON (`AWSWAF_20190729.*`) | Web ACL, IP set, rule group, association, tag, and lock-token operations | core `resources` registry |

**Lambda Invoke**: Docker mode → run `public.ecr.aws/lambda/{runtime}` style container (image overridable via service config) mounting the zip. Fallback mode (no Docker) → if the function code zip contains a recognizable handler, execute via local `python3`/`node` subprocess if present, else return a simulated 200 with `{"statusCode":200,"body":"simulated invocation (no runtime available)"}` and `simulated:true` in the log stream. Always record an invocation log row.

**RDS CreateDBInstance**: Docker mode → start `postgres:16-alpine` / `mysql:8` container, expose port, store endpoint in attributes. Fallback → status `available`, endpoint `localhost:<allocated>`, attribute `"simulated": true`.

SNS→SQS fan-out is an internal call that also writes to `resource_links` (see §8).

---

## 6. Azure Emulation (`internal/azure`) — reference: miniblue

Endpoint style: Azure REST API conventions (`/subscriptions/{sub}/resourceGroups/{rg}/providers/...` ARM paths with `api-version` query) for control plane; Blob service uses the storage data-plane format (`/{container}/{blob}` with `x-ms-*` headers, comp/blocklist). Errors in ARM OData JSON format. Subscription id defaults to `00000000-0000-0000-0000-000000000000`.

| Service | Required operations | Tables |
|---------|--------------------|--------|
| **Blob Storage** | Create/List/Delete container (PUT/GET/DELETE `/{container}?restype=container`), Put Blob, Get Blob, Delete Blob, List Blobs (`?restype=container&comp=list`), Block blob upload, shared-key ignored | `azure_blob_containers`, `azure_blobs` |
| **Resource Groups** | PUT/GET/DELETE/LIST `/subscriptions/{sub}/resourcegroups[/{rg}]` | `azure_resource_groups` |
| **Key Vault** | PUT/GET vault; secrets: PUT `.../secrets/{name}`, GET `.../secrets/{name}[/{version}]`, LIST; keys: create/get/list (metadata only) | `azure_keyvaults`, `azure_kv_secrets`, `azure_kv_keys` |
| **Virtual Networks** | PUT/GET/DELETE/LIST vnets (with subnets inline), NSG: PUT/GET/DELETE with securityRules | `azure_vnets`, `azure_nsgs` |
| **Container Registry** | PUT/GET/DELETE/LIST registries, repository list (data-plane `/acr/v1/...` minimal) | `azure_registries` |
| **Azure Functions** | PUT function app, POST invoke `.../functions/{name}` HTTP trigger | `azure_function_apps` |
| **AKS** | PUT managedClusters → privileged/readiness-gated k3s via Docker; startup/readiness failure falls back to simulated `provisioningState: Succeeded` | `azure_aks_clusters` |

All control-plane resources live under a resource group; creating with a nonexistent RG auto-creates the RG (emulator leniency) and logs it.

---

## 7. GCP Emulation (`internal/gcp`) — reference: floci-gcp

Endpoint style: Google REST JSON (`/v1/...`, `{project}` path param, default project `nimbus-project`), errors in google.rpc.Status JSON. gRPC for Pub/Sub on the same port via h2c.

| Service | Required operations | Tables |
|---------|--------------------|--------|
| **Cloud Storage** | `POST /storage/v1/b` (insert bucket), GET/LIST/DELETE buckets, object upload (media + multipart), GET/DELETE/LIST objects, ACL patch (record), signed URLs (`GET /{bucket}/{object}?X-Goog-...` accepted, signature not validated) | `gcp_gcs_buckets`, `gcp_gcs_objects` |
| **Pub/Sub** | REST: topics create/get/list/delete; subscriptions create/get/list/delete; publish; pull (maxMessages); acknowledge. gRPC: implement `pubsubv1.PublisherServer` (CreateTopic, GetTopic, ListTopics, DeleteTopic, Publish) and `pubsubv1.SubscriberServer` (CreateSubscription, GetSubscription, ListSubscriptions, DeleteSubscription, Pull, Acknowledge) using genproto types | `gcp_pubsub_topics`, `gcp_pubsub_subscriptions`, `gcp_pubsub_messages` |
| **Firestore** | REST v1: createDocument, getDocument, listDocuments, patch, delete, runQuery (structured query with equality filters, orderBy, limit). Data model: documents stored as JSON with `fields` map (Firestore value-typed encoding) | `gcp_firestore_documents` |
| **Secret Manager** | `v1/projects/{p}/secrets`: create/get/list/delete; addVersion; accessVersion (`.../versions/latest:access`) | `gcp_secrets`, `gcp_secret_versions` |
| **Cloud Run** | `v2/.../services`: create/get/list/delete; revisions listed (generated revision names), URL `https://{name}-{hash}.run.app` recorded | `gcp_run_services` |
| **Cloud SQL** | `v1beta4/.../instances`: insert/get/list/delete postgres instances; Docker mode starts postgres container; fallback simulated RUNNABLE | `gcp_sql_instances` |
| **GKE** | `v1/.../clusters`: create/get/list/delete; Docker mode → privileged/readiness-gated k3s; startup/readiness failure falls back to simulated RUNNING with fake endpoint | `gcp_gke_clusters` |

Pub/Sub publish→pull semantics: messages persisted, `ackId` = message row id, ack deletes/marks acked, unacked redelivered after ackDeadline.

---

## 8. Cross-cutting contracts

### 8.1 `resource_links` table (core migration)
id INTEGER PK, from_id TEXT, to_id TEXT, link_type TEXT (`triggers`, `subscribes`, `reads`, `references`), created_at. Services record relationships (SNS→SQS subscription, Lambda→SQS event source, Function→Storage). Dashboard topology graph consumes `GET /api/v1/links`.

### 8.2 Docker wrapper (`internal/dockerx`)
```go
type Client struct{ /* nil inner when unavailable */ }
func Detect() *Client                       // checks DOCKER_HOST / /var/run/docker.sock, ping w/ 2s timeout
func (c *Client) Available() bool
// helpers: RunContainer(ctx, spec), RunK3s(ctx, name, port), WaitHealthy(ctx, id), StopRemove(ctx, id), AllocPort()
```
Every Docker-backed service: `if docker.Available() { real } else { simulated }` — simulated resources carry `"simulated": true` in attributes and behave correctly at the API level. Containerized Kubernetes is a stricter specialization: only the K3s child is privileged, its image is version-pinned, and Nimbus must wait for Docker health backed by Kubernetes `/readyz` before publishing a real endpoint. An exit, unhealthy state, or readiness timeout is logged with bounded child output, the failed child is removed, and the provider falls back to simulation. Never error merely because Docker or a working child runtime is missing.

### 8.3 Admin REST API (`internal/adminapi`) — consumed by dashboard, all JSON
```
GET  /api/v1/health                       {status, version, docker_available, uptime_s, counts per provider}
GET  /api/v1/resources?provider=&service=&q=     list from resources table
GET  /api/v1/resources/{id}               detail (attributes decoded)
DELETE /api/v1/resources                   explicit {ids:[...]} bulk delete (maximum 1,000)
DELETE /api/v1/resources/{id}             delete (dispatches to owning service lifecycle cleanup)
GET  /api/v1/links                        topology edges
GET  /api/v1/audit?limit=&offset=
GET  /api/v1/requests?limit=&offset=&provider=   request inspector feed (also SSE /api/v1/requests/stream)
GET  /api/v1/services                     all services × enabled × counts
POST /api/v1/services/{provider}/{service}/toggle
GET  /api/v1/settings  |  PUT /api/v1/settings
POST /api/v1/terraform/validate           body: raw .tfstate JSON → read-only supported/unsupported/ignored report
POST /api/v1/terraform/import             body: raw .tfstate JSON → {imported, ignored, skipped, resources, validation, logs}
GET  /api/v1/terraform/export             .tfstate-compatible JSON download
GET  /api/v1/marketplace/modules          official Registry catalog; provider/search/pagination filters
GET  /api/v1/marketplace/engines          self-reported OpenTofu/Terraform identity + versions
GET  /api/v1/marketplace/modules/{namespace}/{name}/{system} sanitized detail + preflight/cost
POST /api/v1/marketplace/custom-modules/resolve Registry URL → pinned detail + trust warnings
POST /api/v1/marketplace/validations      curated address or acknowledged custom URL + inputs → plan-only report
POST /api/v1/marketplace/validations/local multipart tar.gz module upload (≤8 MiB, 512 files, 4 MiB/file) + provider/engine/inputs → plan-only report; trust acknowledgement always required
GET  /api/v1/marketplace/validations      workspace history, optional module filter
GET  /api/v1/marketplace/validations/{id} complete redacted historical evidence
GET  /api/v1/telemetry                    opt-in state, exact aggregate preview, data policy
GET/POST /api/v1/chaos/scenarios          ordered call-count scenarios
PATCH/DELETE /api/v1/chaos/scenarios/{id} scenario lifecycle
POST /api/v1/chaos/scenarios/{id}/reset   atomically reset durable progress
GET  /api/v1/cost/summary                 {total_monthly, per_provider, per_service, per_resource[]}
GET  /api/v1/cost/export?format=csv|json
GET  /api/v1/regions                      per-provider region lists
```

Single and bulk deletion use the same workspace-scoped lifecycle. A concrete
`ResourceDeleter` handles external runtimes and custom cascades first;
otherwise the provider's `ServiceResourceDeleter` removes primary/dependent
tables. Registry rows and topology links are removed only after service
cleanup succeeds. All built-in services participate (registry-canonical
services have no secondary state); failures retain the registry row so the
operation is retryable.

### 8.4 Terraform import/export (`internal/terraform`)
- `POST /api/v1/terraform/validate`: parse tfstate v4 JSON (`resources[].instances[].attributes`, with best-effort legacy `modules[]`) without mutation; use the extensible importer registry to classify every resource block as `supported`, `unsupported`, or `ignored`, report provider/address/instance counts/reasons, and expose the Nimbus target mapping for supported resources.
- `POST /api/v1/terraform/import`: apply only mapped managed resources, creating rows in the generic `resources` table AND the owning service's primary table (or the shared region-qualified registry for compact services) so resources are live and listable through emulation APIs. Unknown types are skipped and returned as structured diagnostics; non-managed/data resources are counted as ignored. The response embeds the same validation report plus ordered attribute-free import logs. Server logs record validation/import start, skips, completion, rejection, and failure without logging state attributes or secrets.
- `GET /api/v1/terraform/export`: walk `resources`, emit tfstate v4 JSON (serial 1, lineage UUID) mapping types back; unknown/unsupported types exported as `null_resource` placeholders with attributes preserved.

### 8.4.1 Terraform module marketplace (`internal/marketplace`)

- Catalog data comes only from the public Terraform Registry API with
  `verified=true`, then passes a stricter code-owned provider/namespace
  allowlist: `aws-ia/*/aws`, `Azure/*/{azurerm,azure}`, and
  `{GoogleCloudPlatform,terraform-google-modules}/*/google`. Partner status,
  popularity, descriptions, and source URLs never grant trust. Provider
  catalogs cache for 15 minutes and may serve a labeled last-known-good result
  during a Registry outage.
- Detail responses omit Registry README content and expose only identity,
  exact versions, inputs, resource types, provider requirements, declared
  compatibility, and static cost prediction. Every submitted variable must be
  declared by that exact version; required names and primitive/collection JSON
  shapes are checked before execution.
- Users may resolve a public module page outside the curated catalog through
  `POST /api/v1/marketplace/custom-modules/resolve`. Only HTTPS URLs on
  `registry.terraform.io` with the `/modules/<namespace>/<name>/<system>` page
  shape and an AWS/Azure/GCP system are accepted. Alternate registries, VCS
  and download URLs, ports, embedded credentials, and unsupported systems are
  rejected. Query/fragment UI state is ignored and `latest` is resolved to a
  canonical exact-version URL before execution.
- Resolving custom metadata does not execute code or change the official
  catalog. An uncurated exact URL can enter the runner only when the request
  repeats matching identity/version fields and sets
  `acknowledge_untrusted_code=true`. The dashboard displays Registry
  verification separately from Nimbus curation and resets its acknowledgement
  after a module/version change.
- The runner accepts only `opentofu` or `terraform`, maps that identifier to an
  administrator-configured executable, and verifies the CLI's actual product
  identity/version before execution. Both OpenTofu and HashiCorp Terraform
  1.16.3 are bundled in the official image; Terraform is the default and may
  be overridden with an operator-verified binary. The image's `terraform -> tofu`
  Terratest compatibility symlink therefore never appears as HashiCorp
  Terraform. Reports preserve the selected engine/version and clients cannot
  submit executable paths.
- The selected plan engine generates a pinned wrapper and
  mode-`0600` JSON input file inside a mode-`0700` disposable directory, then
  runs backend-disabled `init`, `validate`, refresh-disabled/lock-disabled
  `plan`, and machine-readable plan analysis through the automatic
  authenticated proxy. In the default `auto` mode those engine commands run
  inside a bubblewrap user/PID/IPC/UTS/cgroup namespace sandbox: unprivileged
  UID 10001, read-only engine binary, Git/OpenSSH toolchain plus the POSIX
  shell and utilities needed by `git-submodule` for modules with git sources,
  and TLS/DNS binds, writes confined to the disposable workspace (including
  its default provider cache) or an operator-configured persistent plugin
  cache, a scrubbed environment, and no `/proc`.
  `NIMBUS_MARKETPLACE_SANDBOX` selects `auto`, `require`
  (fail closed), or `off`, and the report records the outcome as
  `sandbox: bubblewrap` or `sandbox: none`. There is no `apply` code path. A
  hard timeout kills the
  process group, outputs are bounded/control-character-cleaned, recognizable
  submitted string literals and complete JSON structures are redacted, and the
  directory is removed on every exit.
- Registry-declared resource blocks provide an immediate preflight. Local
  Terraform helpers do not require emulation and are excluded from the cloud
  compatibility denominator. A successful plan replaces declared counts with
  the actual planned resource graph and available size attributes before
  calling the same Terraform mapping registry and static cost model used by
  existing state/cost features. Reports contain no input values or plan
  attributes.
- Every initialized module tree receives a deterministic `sha256-tree-v1`
  digest. Redacted reports are stored per workspace for 90 days by default and
  can be listed/reopened without module inputs or plan attributes. Retention is
  parsed at startup and values below 24 hours are rejected.
- An optional `nimbus-marketplace-catalog-v1` document binds exact local
  module trees to an expiring Ed25519 signature and per-tree digest. Startup
  fails closed for an invalid/expired signature, unsafe relative source,
  symlink escape, or modified tree. `offline` exposes only signed local
  entries; `merge` layers them over the live curated Registry. The runner
  copies and rechecks a signed source before execution. Invalid modes,
  conflicting inline/file keys, orphan keys/catalogs, and an incomplete
  offline configuration stop startup.

### 8.4.2 Post-1.0 testing and calibration tools

- `internal/testgen` plus `nimbus generate terratest` performs bounded static
  Terraform schema extraction and emits review-gated, plan-only Go source plus
  metadata. Optional AI is explicit and posts schema only to an
  operator-configured HTTPS/loopback endpoint; source, values, state, and
  credentials never leave the process. Only regular `.tf` files beneath the
  resolved module root may contribute schema; source symlinks are refused
  before optional AI submission.
- `internal/terragruntadapter` plus `nimbus terragrunt run` invokes only
  Terragrunt `run --all plan|validate` through an ephemeral Nimbus. Native
  dependency mocks come from a bounded JSON contract and are accepted only
  when checked-in HCL explicitly includes `NIMBUS_TERRAGRUNT_MOCKS_FILE`.
- `internal/conformancepack` executes 1–128 endpoint-confined ordered HTTP
  steps with bounded status/header/body/JSON-Pointer/duration assertions and
  redacted variable extraction. Redirects, control/UI paths (including encoded
  variants), cookies, bearer/Nimbus credentials, hop-by-hop headers, and
  oversized expansions are refused. Packs have no command, script,
  filesystem, or arbitrary-network primitive; the CLI emits JSON and JUnit.
- `internal/inventorycollect` normalizes bounded output from official AWS,
  Azure, and GCP inventory commands into identity-only
  `nimbus-inventory-v1`; collection caps stdout at 50 MiB, stderr at 64 KiB,
  and the result at 10,000 unique validated identities. `cmd/drift` imports a
  reviewed sanitized cassette, validates its control endpoint, refuses
  redirects, replays only against Nimbus in isolation, emits digest-bound
  JSON/JUnit evidence, and fails on mismatches/skips/errors.
- `tests/fuzz` replays a maintained cross-provider HTTP protocol seed corpus
  and supports Go mutation fuzzing. Scheduled workflows run the fuzz corpus
  and replay only human-reviewed real-cloud drift cassettes.
- `internal/producttelemetry` is off by default and separate from
  Prometheus/OTLP. Explicit opt-in requires a validated destination and sends
  fixed-category aggregate counts, version/runtime, timestamps/uptime, and an
  ephemeral process ID only—never paths, payloads, names, workspaces, users,
  credentials, IPs, or hosts. Its authenticated status route is read-only.
- `internal/idpkit` plus `nimbus identity kit` emits secret-free Okta, Entra,
  or Keycloak OIDC configuration/checklists and optionally verifies exact
  discovery issuer and safe endpoints. Customer-tenant policy remains an
  external acceptance boundary.

### 8.5 Cost engine (`internal/cost`)
- Static pricing files `internal/cost/pricing/{aws,azure,gcp}.json` (embedded), shape:
  `{ "s3.bucket": {"unit":"month","usd":0.0,"notes":"first 5GB free"}, "ec2.instance:t3.micro": {"unit":"hour","usd":0.0104}, ... }`
- `Scanner`: walks `resources`, resolves pricing key `{service}.{type}` (+ optional `:size` from attributes), computes monthly estimate, updates `resources.cost_monthly`.
- Simplified model: instance-hours 730/mo, storage per-GB, serverless per-1M-requests baseline assumptions. All assumptions documented in `/docs/cost-prediction.md`. No external API calls.
- Rescan triggered on every resource mutation (cheap) and on dashboard load.

---

## 9. Frontends

Nimbus has two independent React/Vite/Tailwind deliverables. The public site
must not depend on a running emulator, and the Docker image must not copy the
public-site source or dependency tree.

### 9.1 Public site (`/apps/site`, build → `apps/site/dist`)

| Route | Page | Content |
|-------|------|---------|
| `/` | Landing | Hero, terminal demo, benefits, static 14+7+7 provider coverage, Docker quick start, GitHub/docs links. No `/api/v1` calls and no dashboard route. |
| `/docs` and `/docs/*` | Docs | Renders the explicit end-user allowlist from `docs/*.md`, imported as raw Markdown at build time. Repository-only files are neither routed nor bundled. Static hosts must provide an SPA fallback. |

The landing page and documentation chrome use `i18next`/`react-i18next` with
the shared locale codes `en`, `pt-BR`, `de`, `es`, `zh-CN`, `ja`, `fr`, `ko`,
and `ru`. Browser detection applies only when no explicit `nimbus-language`
preference exists. Canonical Markdown and command/protocol identifiers are not
machine-translated.

### 9.2 Embedded dashboard (`/apps/emulator/dashboard`, build → `dashboard/dist`)

| Route | Page | Content |
|-------|------|---------|
| `/dashboard` | Admin | Sidebar: provider switcher (AWS/Azure/GCP/All), nav: Resources, Topology, Services, Requests, Cost, Terraform, Module Marketplace, Settings. Header: health badge, language selector, dark/light toggle, Docker-available indicator |
| `/dashboard/resources` | Explorer | Filterable/sortable table of `/api/v1/resources` (provider tabs, service filter, search), row selection with select-all and confirmed bulk deletion, detail drawer (JSON attributes), and quick-create/delete actions for every registered service |
| `/dashboard/topology` | Graph | Deterministic non-overlapping layered/packed graph from `/api/v1/resources` + `/api/v1/links`; provider-colored resource cards, directional labeled relationships, incoming/outgoing inspection, pointer/touch drag, keyboard movement, per-node reset, and complete Auto layout |
| `/dashboard/services` | Config | All services grid with locally bundled DataDef AWS/Azure/GCP service marks (original colors and aspect ratios), safe neutral fallback, enable/disable toggles, default-region select, and Docker image override inputs (persisted via settings) |
| `/dashboard/requests` | Inspector | Live tail (SSE or 2s poll) of `/api/v1/requests`: method, path, status (color), latency, expandable req/resp bodies |
| `/dashboard/cost` | Cost | Total monthly counter card, per-provider donut, per-service bar, per-resource table, CSV/JSON export buttons |
| `/dashboard/terraform` | Import/Export | Drag-drop `.tfstate` upload → read-only supported/unsupported/ignored preflight → explicit supported-subset import with skipped-resource details and import log; export button downloads state JSON |
| `/dashboard/marketplace` | Module validation | Live official-vendor and signed private/offline catalogs plus acknowledged user-pasted public Registry links, cloud/search filters, pinned versions, typed inputs, product-identified bundled OpenTofu/Terraform engines, plan-only workflow, immutable module digest, historical evidence, compatibility/cost, safe logs, and downloadable report |
| `/dashboard/chaos` | Fault injection | Probabilistic rules, durable ordered call-count scenarios with reset/repeat state, and deterministic workspace clock controls |
| `/dashboard/settings` | Settings | Dark/light, refresh interval, clear request log, export audit log, license/identity/token controls, and read-only product-telemetry privacy status/payload preview |
| `/login` | Authentication | Dashboard login when authentication is enabled |

Both projects retain the warm-neutral design with first-class dark mode;
provider identity accents use the official cloud brand colors (AWS orange,
Azure blue, Google Blue). The same nine language codes/persistence contract
applies. Language controls
are accessible React menus located immediately beside theme controls, update
`<html lang>`, close on outside click or Escape, and expose radio selection
semantics. The language control and every dashboard selection field use one
shared dropdown component with checkmarked selection, grouped/disabled-option
support, outside-click and Escape closure, Arrow/Home/End/Tab keyboard behavior,
and viewport-aware portal placement; native selects and page-specific popup
implementations are not used. Dashboard shell, login, resource-management,
topology, and core Settings copy is localized; service/API/resource identifiers
and raw server errors are kept verbatim. The dashboard Vite server proxies to `:1704`; only
its build output is embedded via `internal/webui`. The public site is deployed independently.
At runtime, `/` redirects to `/dashboard` only when the `dashboard` feature is
enabled. Its initial value comes from `NIMBUS_DASHBOARD_ENABLED`; optional
Flagsmith polling can change it without a restart, and outages retain the last
known-good value. When disabled, `/` reports headless JSON and
dashboard/login/assets return `404`. `/docs*` redirects to
`NIMBUS_SITE_URL` (with a GitHub docs fallback) in both modes. Feature gates
must never control auth, authorization, licensing, migrations, deletion, or
provider correctness.

---

## 10. Documentation (`/docs/*.md`)

Canonical Markdown includes both end-user and repository-only material. The
public site is fail-closed: only installation, configuration, API, feature,
and operations guides explicitly listed in `apps/site/src/docPages.js`,
`apps/site/src/docs.js`, `apps/site/Dockerfile`, and
`apps/site/Dockerfile.dockerignore` are routed, bundled, copied, or admitted
to its Docker build context. Architecture, roadmap,
status, development, release, support-policy, and vendor-operation documents
remain repository-only. The three-way boundary and mixed-page split rule are
defined in `docs/public-documentation-policy.md` and enforced by site tests.

---

## 11. Packaging
- **Dockerfile**: `/apps/emulator/Dockerfile` is multi-stage — dashboard build, release-pinned Go server build and tests, OpenTofu inputs, checksum-pinned Terraform and Terragrunt, then an unprivileged Alpine runtime. The entrypoint supervises `nimbus-server` and the standalone emulator SDK proxy, enables authentication by default, serves the embedded dashboard, and makes bundled OpenTofu and HashiCorp Terraform 1.16.3 available to the plan-only module marketplace (Terraform is the default engine); an operator-verified Terraform executable can override the bundled one. CLI commands and Terratest orchestration are external to this server-only image. Unmodified MPL-2.0 OpenTofu, BUSL-1.1 Terraform, and Terragrunt are runtime tools with pins/checksums/notices shipped in the image. The sibling `/apps/site` is outside the Docker build context.
- **compose.yaml**: `emulator` service + optional `postgres` profile (`--profile postgres`), persistent state volume, explicitly enabled authenticated local dashboard on port `1704`, and host-loopback-only automatic SDK port `1705`.
- **README.md**: badges (MIT, Go version, Docker), ASCII architecture diagram, quick start, feature list, screenshots placeholder section, contributing.
- **LICENSE**: MIT.

---

## 12. Acceptance Criteria
1. `docker run -p 1704:1704 -p 127.0.0.1:1705:1705 <image>` starts the authenticated gateway, embedded dashboard, and automatic provider SDK proxy; `/` redirects to `/dashboard`, deep dashboard routes serve the SPA, and `/docs*` redirects to the configured public site. Setting `NIMBUS_DASHBOARD_ENABLED=0` explicitly enables emergency recovery/headless mode: `/` reports headless status and dashboard/login/assets return `404` without changing provider or admin API behavior.
2. AWS CLI (endpoint override), Azure-style REST, and gcloud-style REST/gRPC each create/list/delete representative resources through `localhost:1705` without a user-managed Nimbus token or proxy process; the proxy credential cannot access admin routes.
3. An authenticated dashboard session displays and creates AWS, Azure, and GCP
   resources in the selected workspace, and supports single/select-all delete.
4. Terraform-style apply converges for S3, Blob Storage, GCS via endpoint overrides (verified via API calls mirroring provider behavior).
5. `.tfstate` upload via API/dashboard → resources appear in emulator.
6. Cost panel shows non-zero estimate when resources exist.
7. State survives process restart with SQLite file (PERSIST_STATE=1 default).
8. Independently built public landing + docs are responsive, contain no dashboard/API dependency, and support direct `/docs/*` loads.
9. With Docker available, EKS/AKS/GKE publish non-simulated endpoints only after their privileged K3s children pass `/readyz`; failed children are removed and return usable simulated resources.
10. An external Go/Terraform Terratest suite runs against the final emulator runtime container through its published provider endpoint. The release gate creates, reads, and destroys an S3 module resource and propagates the test status; CLI orchestration is not part of the image.
11. The authenticated Module Marketplace catalog lists only allowlisted
    official AWS, Azure, and GCP publishers. A user can separately paste only a
    public Registry AWS/Azure/GCP module URL; `latest` becomes exact and an
    uncurated publisher cannot execute without a per-run trust acknowledgement.
    Selecting valid inputs and an available, product-identified OpenTofu or
    bundled (optionally operator-overridden) HashiCorp Terraform engine runs
    `init`/`validate`/refresh-disabled `plan`
    without `apply`, returns safe stage logs plus declared-or-planned
    compatibility and cost, and removes its temporary input/state directory on
    success, failure, timeout, or cancel.
12. A signed offline/private Marketplace catalog fails startup on signature,
    expiry, path, or module-tree tampering; accepted modules retain exact
    source digests and workspace-scoped validation history.
13. Stateful chaos scenarios consume concurrent matching calls atomically and
    reproduce pass-through/fault/recovery phases with reset and repeat.
14. Product usage telemetry sends nothing by default; explicit valid opt-in
    emits only the documented aggregate schema and the dashboard/status API
    exposes an exact credential-free preview.
15. Generated Terratests are plan-only and review-gated; Terragrunt exposes
    only plan/validate and cannot silently ignore requested dependency mocks;
    customer packs cannot execute commands or escape the configured endpoint.
16. Maintained fuzz seeds run in the normal gate, the opt-in 32-way
    forced-kill gate leaves no workdirs, and drift workflows distinguish an
    empty reviewed real-cloud corpus from actual parity evidence.

## 13. Subagent boundary rules
- Work ONLY in your assigned directories (see task brief). Shared files you may NOT edit: `go.mod` (add deps via `go get` only — main agent resolves), `cmd/server/*` (except Stage-1 agent), `internal/gateway/*`, `internal/db/*` (except Stage-1 agent).
- Each service/package owns its `migrations.go`; migration names prefixed `<provider>/<service>/`.
- Run `go build ./...` (at minimum `go build` your packages) and package unit tests before committing.
- Commit with clear message; never force-push; never run `git worktree prune`.
