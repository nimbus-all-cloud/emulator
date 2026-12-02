# internal/terraform — tfstate import/export (SPEC §8.4)

## Mounting (cmd/server, main agent)

```go
import "nimbus/internal/terraform"

terraform.RegisterRoutes(mux, store, logger) // logger is optional; slog.Default is the fallback
```

This mounts:

- `POST /api/v1/terraform/validate` — body: raw `.tfstate` JSON. Performs no
  writes and classifies each resource block as `supported`, `unsupported`, or
  `ignored`, including its module-aware address, provider, instance count,
  reason, and Nimbus target mapping where supported.
- `POST /api/v1/terraform/import` — body: raw `.tfstate` JSON (v4; legacy flat
  `modules[]` accepted best-effort). Response:
  `{imported, ignored, skipped, resources, validation, logs}`. Unknown types
  are skipped and reported, never fatal; `logs` is an ordered, attribute-free
  diagnostic stream intended for clients and the dashboard.
- `GET /api/v1/terraform/export` — tfstate v4 JSON download
  (`Content-Disposition: attachment; filename="nimbus.tfstate"`,
  serial 1, fresh lineage UUID, terraform_version "1.6.0").

## Behavior notes

- Each mapped managed resource is hydrated twice: (a) upsert into the generic
  `resources` registry via `db.Store.RegisterResource` with the full attributes
  JSON; (b) minimal upsert (name, region, attributes, created_at, updated_at,
  plus `resource_group` for `azure_keyvaults`) into the owning service's
  primary table (contract addendum A). Re-import is idempotent.
- Mapped types live in the extensible `RegisterImporter` registry. Validation
  and import consult that exact same registry, so the preflight cannot drift
  from the importer when new mappings are added.
- `terraform.ResourcesFromState(st)` returns the same mapped `db.Resource`
  rows Import would hydrate (and the `SkippedResource` list), without touching
  the store. It is the read-only counterpart used by the cost engine
  (`internal/cost`) to price a state file read from an emulated object store
  without mutating Nimbus state. The attribute→name/region mapping is shared
  with import via `mapResource`, so import and estimate cannot diverge.
- Import entry points: `Import(store, st)`, `ImportContext(ctx, store, st)`,
  `ResourcesFromState(st)`, `ValidateState(st)`.
- Data-source (`mode != "managed"`) blocks are ignored on import.
- Structured server logs cover validation, import start, skipped resources,
  completion, rejected files, and failures. Only workspace, file size,
  counts, Terraform addresses/types, and reasons are logged; resource
  attributes and state secrets are never included.
- Export walks the `resources` table; resources whose provider/service/type
  has no registered mapping are emitted as `null_resource` with attributes
  preserved (plus `nimbus_id`/`nimbus_provider`/`nimbus_service`/`nimbus_type`).
- SQL is dual-dialect: `?` placeholders through `db.Store.Rebind`;
  `ON CONFLICT(name) DO UPDATE` runs on both SQLite and Postgres.
  No new migrations — only existing tables are written.

## Sample

```sh
curl -s -X POST --data-binary @terraform.tfstate \
  http://localhost:1704/api/v1/terraform/validate
curl -s -X POST --data-binary @terraform.tfstate \
  http://localhost:1704/api/v1/terraform/import
curl -sOJ http://localhost:1704/api/v1/terraform/export
```
