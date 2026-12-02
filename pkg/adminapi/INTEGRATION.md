# Admin API integration

`internal/adminapi` implements the dashboard REST API (SPEC §8.3) plus
OpenAPI/Swagger delivery.

## Mounting (`internal/app`)

One call mounts everything:

```go
root := http.NewServeMux()
adminapi.MountAll(root, adminapi.Deps{
    Store:     store,
    Docker:    dockerCli,   // nil-safe
    Logger:    logger,      // nil-safe
    ResourceDeleters: appScopedResourceDeleters,
    StartedAt: startedAt,
    ServiceCounts: map[string]int{
        "aws":   router.ServiceCount("aws"),
        "azure": router.ServiceCount("azure"),
        "gcp":   router.ServiceCount("gcp"),
    },
})
```

`MountAll` registers:

| Pattern | Handler |
|---|---|
| `/api/v1/` (prefix, stripped) | `Router(deps)` — all §8.3 endpoints below |
| `GET /openapi.yaml` | embedded OpenAPI 3.0 document |
| `GET /swagger` | self-contained offline API browser |

If only the admin mux is wanted (docs mounted elsewhere), keep the Stage-1
pattern — it is unchanged:

```go
root.Handle("/api/v1/", http.StripPrefix("/api/v1", adminapi.Router(deps)))
root.HandleFunc("GET /openapi.yaml", adminapi.OpenAPIHandler)
root.HandleFunc("GET /swagger", adminapi.SwaggerHandler)
```

## Endpoints (all relative to /api/v1, all JSON)

- `GET /health` — `{status, version, docker_available, uptime_s, providers}`
- `GET /ready` — database/migration-ledger readiness (`503` when unavailable).
- `GET /resources?provider=&service=&q=` — q is a case-insensitive substring
  match on name/type. Attributes stay a JSON string in list rows.
- `GET /resources/{id}` — id is URL-escaped `provider/service/type/name`;
  attributes decoded to a JSON object.
- `DELETE /resources` — bulk deletion with an explicit `{"ids": [...]}` body
  (1–1,000 unique IDs). Nested names are processed before parents, every item
  uses its service deleter, and the response reports `requested`, `deleted`,
  and per-item `failed` results. Empty/unscoped deletion is rejected.
- `DELETE /resources/{id}` — runs the app-scoped service lifecycle deleter
  (if any), then drops the generic registry row and its topology links, and
  writes an audit row. Without a deleter the response carries
  `"note": "generic registry only"`. A failing deleter → 500 and the row
  is kept.
- `GET /links` — `{links: [...]}` from `resource_links`.
- `GET /audit?limit=&offset=&session_id=` — default limit 100, max 1000;
  workspace-local and optionally correlated to a test session.
- `GET /requests?limit=&offset=&provider=&session_id=` — inspector feed,
  newest first and workspace-local.
- `DELETE /requests` — clears the feed.
- `GET /requests/stream` — SSE (`text/event-stream`, flushed); new
  `api_requests` rows from the shared DB pushed ~1/s until disconnect; honors
  `Last-Event-ID` and therefore works across replicas.
- `GET /analytics/requests?window=&bucket=&provider=` — bounded workspace-local
  totals, error rate, average/p95/max latency, time series, and service split.
- `GET /services` — static catalog (63 AWS + 7 Azure + 7 GCP) joined with
  `service_config.enabled` and live `resources` counts. Azure `vnet`/`acr`
  counts include rows registered under the provider packages' internal
  service strings `network`/`containerregistry`.
- `POST /services/{provider}/{service}/toggle` — flips `enabled` in
  `service_config`, returns the new `ServiceInfo`, audits the change.
- `GET /settings` / `PUT /settings` — PUT merges the JSON object body
  (per-key upsert) and returns the full view. Values that are JSON text are
  returned as native JSON.
- `GET /regions` — `{regions, default, partitions, selection_headers}`; first
  region entry is the default and the headers are `X-Nimbus-Region` /
  `X-Nimbus-Partition`.

The application also mounts the persisted test-session extension under the
same authenticated/workspace-scoped `/api/v1` boundary:

- `GET/POST /sessions` — list or start sessions.
- `POST /sessions/cleanup` — remove expired terminal sessions.
- `GET/PATCH/DELETE /sessions/{id}` — inspect, finish/cancel, or delete.
- `GET /sessions/{id}/requests|audit|topology` — correlated evidence views.
- `GET /sessions/{id}/evidence` — tar-gzip manifest, requests, audit,
  topology, SARIF, and JUnit archive.

Provider calls carrying `X-Nimbus-Session` are recorded with that ID by the
HTTP/h2c and gRPC middleware. Session IDs and lookup are scoped by
`X-Nimbus-Workspace`; the header is correlation metadata, never an authority
to cross a workspace boundary.

Terraform (`/api/v1/terraform/*`), cost (`/api/v1/cost/*`), session, and
governance (`/api/v1/governance/*`) endpoints are owned by other packages and
mount through the application extension mux / `Deps.Extra` boundary.
Governance routes inherit `ProtectRoot` authentication/workspace/RBAC/audit;
provider quotas, locks, and metering are separately installed as HTTP/gRPC
interceptors plus a transaction-local resource-registry admission hook.
Fidelity routes (`/api/v1/fidelity/*`) use the same protected extension mux;
`internal/fidelity` also installs a provider capture interceptor after
governance and before chaos, plus a lifecycle worker for HA-leased pull
replication.

`GET /metrics` is mounted directly by `internal/app` (outside `/api/v1`) when
metrics are enabled; it is not part of the authenticated admin router.

## Provider-agent hooks

### App-scoped lifecycle deletion

```go
type ResourceDeleter interface {
    gateway.Service
    DeleteResource(ctx context.Context, typ, name string) error
}

type ServiceResourceDeleter interface {
    gateway.Service
    DeleteServiceResource(ctx context.Context, service, typ, name string) error
}
```

`internal/app` discovers this optional interface on each registered service
and passes bound method values through `Deps.ResourceDeleters`. A concrete
`ResourceDeleter` takes precedence; otherwise the embedded AWS/Azure/GCP base
uses `ServiceResourceDeleter` to clear workspace-scoped primary/dependent
tables. This keeps cleanup isolated per app instance and preserves the
request's authenticated workspace. EKS, RDS, AKS, Azure Functions, Cloud SQL,
and GKE use the concrete contract to remove persistent children before their
provider state. Registry-canonical built-ins use the fallback as a no-op before
canonical cleanup. A cleanup error leaves the registry row intact for retry.

`RegisterDeleter` remains a mutex-guarded compatibility hook for integrations
that predate the app-scoped contract; a `Deps.ResourceDeleters` entry takes
precedence.

### Service enable/disable

`adminapi.IsEnabled(store, provider, service) bool` reads
`service_config.enabled` (default true; fail-open on nil store/error).
The gateway should consult it before dispatching a provider call and answer
`403 {"error":"service disabled"}` when false. (Wired by the main agent.)

## OpenAPI maintenance

`api/openapi.yaml` is the only source. Package `api` embeds it and
`adminapi.OpenAPIYAML` remains a compatibility alias for internal callers.
After editing, run:

```bash
go test ./internal/adminapi
```

`/swagger` embeds `internal/adminapi/swagger.html`: inline CSS/JS only (no
CDN, offline-safe), includes a minimal YAML parser covering the subset used
by openapi.yaml (block maps/sequences, quoted/flow scalars). Keep the YAML
within that subset: no anchors, no block scalars (`|`/`>`), 2-space indents.
