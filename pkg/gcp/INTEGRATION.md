# GCP emulation — integration notes (`internal/gcp`)

Entry point: `gcp.Services(d gateway.Deps) []gateway.Service` (services.go).

## Services (SPEC §7)

| Name (`Service.Name()`) | Emulates | Primary table | Registry `type` | Notes |
|---|---|---|---|---|
| `pubsub` | Pub/Sub | `gcp_pubsub_topics` | `topic`, `subscription` | REST **and** gRPC (see below) |
| `firestore` | Firestore | `gcp_firestore_documents` | `collection` | REST v1; runQuery: equality/comparison filters, orderBy, limit |
| `secretmanager` | Secret Manager | `gcp_secrets` | `secret` | versions + `:access` (incl. `latest`) |
| `run` | Cloud Run | `gcp_run_services` | `run_service` | v2; generated `https://{name}-{hash}.run.app` URLs + revisions |
| `sql` | Cloud SQL | `gcp_sql_instances` | `sql_instance` | v1beta4 (`/sql/v1beta4/...` and `/v1beta4/...`); Docker postgres:16-alpine, simulated fallback (`"simulated": true`) |
| `gke` | GKE | `gcp_gke_clusters` | `gke_cluster` | container v1; privileged/readiness-gated Docker `rancher/k3s:v1.34.1-k3s1`, simulated fallback |
| `storage` | Cloud Storage | `gcp_gcs_buckets` | `bucket` | JSON API + `/upload/...` media/multipart + signed-URL catch-alls |

Registration order: storage is last because it owns the broad signed-URL /
path-style patterns `GET|PUT|DELETE /{bucket}/{object...}` (the gateway
router resolves by longest mux pattern, so `/v1/...` and `/storage/v1/...`
always win regardless).

GKE uses the shared `dockerx.RunK3s` lifecycle. The child alone is privileged,
the image can be overridden through `NIMBUS_K3S_IMAGE`, and the resource is
marked `simulated:false` only after its in-container `/readyz` healthcheck is
healthy. Failed children are logged, removed, and returned as simulated GKE
resources with a fake endpoint.

GKE implements `gateway.ResourceDeleter`, so admin/dashboard single and bulk
deletion stop and remove the K3s child and clear the workspace-scoped
`gcp_gke_clusters` row before the canonical registry entry is removed. A
teardown failure is reported and leaves the resource retryable.

Cloud SQL implements the same app-scoped lifecycle for its PostgreSQL child
and `gcp_sql_instances` row.

The embedded GCP base implements the provider fallback for every other
table-backed type. Dashboard single/select-all deletion cascades GCS objects,
Pub/Sub subscriptions/messages (including child registry/link state),
Firestore collection documents, and Secret Manager versions, and clears Cloud
Run primary rows before canonical registry cleanup.

## gRPC wiring (Pub/Sub)

`pubsubService` implements `gateway.GRPCService`:

```go
func Services(d gateway.Deps) []gateway.Service // includes pubsub
// cmd/server: collect gateway.GRPCService implementations and pass them to
// gateway.NewServer(cfg, handler, grpcServices) — NewServer calls
// RegisterGRPC(*grpc.Server) on each.
```

`RegisterGRPC` registers `pubsubv1.PublisherServer` (CreateTopic, GetTopic,
ListTopics, ListTopicSubscriptions, DeleteTopic, Publish) and
`pubsubv1.SubscriberServer` (CreateSubscription, GetSubscription,
ListSubscriptions, DeleteSubscription, Pull, Acknowledge,
ModifyAckDeadline; everything else falls through to the embedded
Unimplemented servers).

### gRPC dependency choice (contract note)

We import `google.golang.org/genproto/googleapis/pubsub/v1` pinned to
`v0.0.0-20240814211410-ddb44dafa142`. At that version the package is
already a thin **alias** over `cloud.google.com/go/pubsub/apiv1/pubsubpb`
(which `go get` pulled in as `cloud.google.com/go/pubsub v1.41.0`), and —
critically — its `go` directive is ≤ 1.22. The current `genproto@latest`
(v0.0.0-2026…, parent-module layout) requires Go ≥ 1.23 and triggers a
toolchain download, which is blocked in this sandbox (GOSUMDB off). So:
genproto alias package it is — the exact import path SPEC §2 mandates —
with pubsubpb underneath. No protoc codegen involved.

## Semantics worth knowing

- **Pub/Sub**: publish persists one message row per subscription of the
  topic (messages published before any subscription exists are dropped,
  matching real Pub/Sub). `ackId` = message row id (SPEC §7). `pull`
  leases messages until `now + ackDeadlineSeconds` (subscription setting,
  default 10s); expired leases are redelivered. Acknowledge deletes rows.
  Subscription create auto-creates a missing topic (emulator leniency,
  logged). Subscription↔topic edges are recorded in `resource_links`
  (`subscribes`).
- **Errors**: all REST errors are google.rpc.Status JSON
  `{"error":{"code":int,"message":...,"status":"NOT_FOUND"|...}}`.
- **Project**: `nimbus-project` default; `-`/empty segments normalized.
- **Credentials**: never validated (SPEC §3.4).
- **Addendum A**: every first-listed table carries
  `name/region/attributes/created_at/updated_at`; list ops select from
  these tables and overlay row columns onto stored attributes, so minimal
  terraform-imported rows (name-only) serialize as canonical resources.
- **Migrations**: `gcp/<service>/001_init`, dual-dialect (BLOB↔BYTEA,
  `INTEGER PRIMARY KEY AUTOINCREMENT`↔`SERIAL` via `db.Store` helpers).

## go.mod additions

`google.golang.org/genproto` (parent, indirect via the pubsub submodule
pin), `google.golang.org/genproto/googleapis/api` (upgraded),
`google.golang.org/genproto/googleapis/rpc` (upgraded),
`google.golang.org/protobuf` v1.34.2 (upgraded), `cloud.google.com/go/pubsub`
v1.41.0 (pubsubpb aliases). All added via `go get`/`go mod tidy` only.
