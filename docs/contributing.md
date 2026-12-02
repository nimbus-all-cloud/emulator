# Contributing

Nimbus is MIT-licensed and contributions are welcome. The highest-value
contribution is a **new emulated service** — this page walks you through
adding one end-to-end, then covers dev setup and the PR checklist.

---

## Dev setup

Requirements: **Go 1.27.2+**, **Node 20+ / npm** (frontend projects), Docker
optional (for Docker-backed services).

```bash
git clone <repo> && cd nimbus/apps/emulator

# Build the dashboard once (embedded into the Go binary via internal/webui)
npm --prefix dashboard install
npm --prefix dashboard run build

# Build + test everything
go build ./...
go test ./...

# Run the gateway
go run ./cmd/server        # listens on :1704, SQLite at ./data/nimbus.db
```

Useful dev loops:

```bash
# Backend only (no dashboard rebuild; webui serves a "not built" placeholder)
go run ./cmd/server

# Dashboard with hot reload (proxies API calls to :1704)
npm --prefix dashboard run dev

# Public landing/docs site (from apps/emulator/, target the sibling project)
npm --prefix ../site run dev

# Point at Postgres instead of SQLite
DATABASE_URL=postgres://nimbus:nimbus@localhost:5432/nimbus?sslmode=disable go run ./cmd/server
```

### Worktree workflow

When several changes are in flight, develop in a git worktree on a feature
branch and never touch shared files owned by other work:

```bash
git worktree add --force ../nimbus-myfeature -b myfeature main
cd ../nimbus-myfeature
# ... work, commit on branch myfeature ...
```

Rules: never force-push, never run `git worktree prune` on trees you don't
own, commit with a clear message.

## Adding a new emulated service, end-to-end

Walkthrough: a fictional AWS service `qldb`. The same shape applies to Azure
(`internal/azure`) and GCP (`internal/gcp`).

### Step 1 — Implement `gateway.Service`

Create `internal/aws/qldb.go`. Every service implements one interface:

```go
package aws

import (
    "net/http"

    "nimbus/internal/db"
    "nimbus/internal/gateway"
)

type qldbService struct{ deps gateway.Deps }

func (s *qldbService) Provider() string { return "aws" }
func (s *qldbService) Name() string     { return "qldb" }

func (s *qldbService) RegisterHTTP(mux *http.ServeMux) {
    // The mux is provider-scoped: paths here are what the client sees
    // AFTER the /aws prefix is stripped. Use Go 1.22 method patterns.
    mux.HandleFunc("POST /", s.handleQuery) // query protocol: Action=...
}
```

Services get `gateway.Deps{Store *db.Store, Docker *dockerx.Client, Logger,
Config}` — `Docker` is nil-safe; follow the fallback contract
(`if docker.Available() { real } else { simulated }`, mark simulated
resources with `"simulated": true`).

If the service needs gRPC, additionally implement:

```go
func (s *qldbService) RegisterGRPC(gs *grpc.Server) { ... }
```

`cmd/server` discovers `gateway.GRPCService` implementations automatically.

### Step 2 — Write migrations (naming + dual-dialect rules)

Each service owns its DDL, returned from `Migrations()`. Conventions
(SPEC §4.2, contract addendum A):

- **Name**: `<provider>/<service>/<seq>_<name>` — e.g. `aws/qldb/001_init`.
  Applied in sorted order at startup, tracked in `schema_migrations`.
  **Never edit an applied migration — add `002_...`.**
- **Dual dialect**: the same SQL must run on SQLite and Postgres. Use
  `TEXT/INTEGER/REAL` columns, JSON as `TEXT`, RFC3339 `TEXT` timestamps,
  `?` placeholders (the store rebinds), and switch binary/auto-increment
  clauses on `Store.Dialect()`:

```go
func (s *qldbService) Migrations() []db.Migration {
    bin := "BLOB"
    if s.deps.Store != nil && s.deps.Store.Dialect() == db.DialectPostgres {
        bin = "BYTEA"
    }
    return []db.Migration{{
        Name: "aws/qldb/001_init",
        SQL: `CREATE TABLE IF NOT EXISTS aws_qldb_ledgers (
    name TEXT PRIMARY KEY,
    region TEXT NOT NULL DEFAULT '',
    attributes TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
); ...`,
    }}
}
```

### Step 3 — RegisterResource / DeregisterResource (Addendum A)

The `resources` table is the single enumeration point for the dashboard, the
cost engine, and terraform export. The contract:

- Your **first-listed (primary) table** carries
  `name PRIMARY KEY, region, attributes JSON, created_at, updated_at` — List
  operations read from it, so terraform-imported minimal rows are immediately
  visible through your API.
- **On every create**: `deps.Store.RegisterResource(...)` with the full
  canonical attributes JSON.
- **On every delete**: `deps.Store.DeregisterResource(provider, service, type, name)`.
- Wire relationships (topic→queue, trigger→function) into `resource_links`
  with a `link_type` of `triggers` / `subscribes` / `reads` / `references`.

### Step 4 — Register the service

The provider registration lists live in exactly one file,
`cmd/server/registry.go`. Add your service to your provider's `Services()`
constructor (`internal/aws/services.go` style), which `registry.go` already
appends:

```go
// internal/aws/services.go
func Services(d gateway.Deps) []gateway.Service {
    return []gateway.Service{
        // ...
        &qldbService{deps: d},
    }
}
```

> Ordering note: services with broad catch-all mux patterns register **last**
> in their provider slice; the router resolves by longest matching pattern,
> and registration order only breaks exact ties.

### Step 5 — Tests

Follow the existing per-package pattern (`internal/aws/sqs_test.go`,
`internal/gcp/pubsub_test.go`, …): spin the service against a temp SQLite
store and exercise the real HTTP surface:

```bash
go test ./internal/aws/...        # your package's tests
go build ./... && go test ./...   # full suite before opening the PR
```

Also run one manual smoke test against a running server:

```bash
go build -o /tmp/nimbus ./cmd/server
PORT=1704 SQLITE_PATH=/tmp/smoke.db /tmp/nimbus &
curl -X POST http://localhost:1704/aws/ \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  -d 'Action=CreateLedger&Name=books'
```

### Step 6 — Update docs and metadata

- Add the service to the matrix in [Supported Services](https://github.com/nimbus-all-cloud/site/blob/main/docs/supported-services.md)
  (operations, backend mode, tables) and a curl example to
  [API Reference](https://github.com/nimbus-all-cloud/site/blob/main/docs/api-reference.md) if it introduces a new protocol shape.
- If it should import/export through terraform, add an `Importer` in
  `internal/terraform/mapper.go` and update the mapped-types table in the
  [Terraform Guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/terraform.md).
- If it needs pricing, add a `{service}.{type}[:{size}]` entry to
  `internal/cost/pricing/<provider>.json` and a row in
  [Cost Prediction](https://github.com/nimbus-all-cloud/site/blob/main/docs/cost-prediction.md).
- If it adds admin endpoints, update the single canonical
  `api/openapi.yaml`; package `api` embeds that same file for runtime serving.
- Author docs once under `../../docs/`; new files remain repository-only by
  default. Publish only end-user guidance by updating the matching allowlists
  in `apps/site/src/docPages.js`, `apps/site/src/docs.js`,
  `apps/site/Dockerfile`, and `apps/site/Dockerfile.dockerignore`. Follow the
  [public documentation policy](public-documentation-policy.md).

## PR checklist

- [ ] `go build ./...` and `go test ./...` pass
- [ ] Migrations named `<provider>/<service>/NNN_name`, dual-dialect SQL, no edits to applied migrations
- [ ] `RegisterResource` on create / `DeregisterResource` on delete; primary table follows addendum A
- [ ] Service registered via the provider package's `Services()` (never edit files owned by others; `cmd/server/registry.go` and `go.mod` are integration-owned)
- [ ] Docker-backed services degrade to simulated mode when Docker is absent (`"simulated": true`)
- [ ] Errors use the provider's wire format (AWS XML/JSON, ARM OData, google.rpc.Status)
- [ ] Canonical docs updated; public-site page manifest/build verified
- [ ] No new dependencies without discussion (prefer stdlib; open-source only)

## Getting help

Read the root [docs/project/specs/core.md](https://github.com/nimbus-emulator/nimbus/blob/main/docs/project/specs/core.md)
first — §3 (routing), §4 (database), §5–§7
(per-provider service requirements), §8 (cross-cutting contracts) are the
source of truth this documentation is generated from. The `INTEGRATION.md`
file in each `internal/*` package documents that package's exact contract.
