# internal/cost — Integration

Cost engine per SPEC §8.5. Stdlib only; no external API calls.

## Mounting (cmd/server)

```go
import "nimbus/internal/cost"

// after the db.Store is opened and migrations applied:
cost.RegisterRoutes(mux, store)   // mux is the root *http.ServeMux
```

This mounts:

- `GET /api/v1/cost/summary` — runs a fresh `Scan` and returns the `Breakdown`
  JSON: `{total_monthly, per_provider, per_service, per_resource[]}`.
  `per_service` keys are `"provider/service"` (e.g. `aws/s3`).
- `GET /api/v1/cost/export?format=csv|json` — same data as a file download
  (`Content-Disposition: attachment`). CSV header:
  `provider,service,type,name,monthly_usd,notes`. `format` defaults to `json`;
  anything else is a 400.
- `GET /api/v1/cost/state-files?provider=aws|gcp|azure&bucket=BUCKET` — lists the
  latest version of every object in an emulated object store bucket/container
  (`{provider, bucket, objects: [{key, size, updated_at}]}`), so callers can
  discover which Terraform state files are available before estimating. Unknown
  providers and missing required params are 400.
- `POST /api/v1/cost/estimate-state` — body `{"sources":[{"provider","bucket","key"}]}`.
  Reads each `.tfstate` object from `aws_s3_objects`, `gcp_gcs_objects`, or
  `azure_blobs` (latest version, delete markers ignored), parses it with the
  terraform parser, prices every supported managed resource, and returns
  `{breakdown, state_files: [{provider, bucket, key, bytes, resources,
  skipped, monthly}]}`. Resources with no pricing entry report `monthly: 0`
  and a `no pricing entry` note; unmapped or non-managed resource blocks and
  unfetchable objects are reported in `skipped` (per source) rather than
  failing the request. At least one source is required and a request is capped
  at 10 state files of 10 MiB each.

Terraform-state estimation (SPEC §8.5, "cost center"): this is a read-only
counterpart to the terraform import endpoint. It never touches the resources
registry, the owning service's primary tables, or the `cost_monthly` column —
callers upload real state to the object stores and price it without mutating
Nimbus state. The mapping from state resource types to `provider/service/type`
reuses the same `terraform.Importer` registry as import, so support coverage
is identical.

Rescan-on-mutation (SPEC §8.5): any service that creates/deletes a resource
may call `cost.Scan(store)` — it is a single table walk plus one UPDATE per
row and safe to run inline. `cost_monthly` on each resources row is refreshed
by every Scan, so the admin resources listing reflects the latest estimate.

## Pricing model

Static tables live in `pricing/{aws,azure,gcp}.json` (embedded via embed.FS),
loaded lazily on first Scan or explicitly via `cost.LoadPricing()` (idempotent).
Key resolution, most specific first:

```
{service}.{type}:{size} → {service}.{type} → {type}:{size} → {type}
```

`:size` comes from resource attributes (EC2 `instanceType`, RDS `Engine`,
GCP SQL `databaseVersion`, generic `sku`/`size`/`DBInstanceClass`), lowercased,
with `_`/`-`/`.` prefix fallback (e.g. `POSTGRES_15` matches `:postgres`).

Units → monthly USD:

| unit              | conversion                                            |
|-------------------|-------------------------------------------------------|
| `month`           | usd as-is                                             |
| `hour`            | usd × 730 h/mo                                        |
| `gb-month`        | usd × GB from attributes (`AllocatedStorage` et al), default 5 GB |
| `million-requests`| usd × 1 (1M requests/mo baseline)                     |

All output figures are float64 rounded to 4 decimals.

## Assumptions (mirrored in every entry's `notes`)

- Public on-demand list prices, single region per provider
  (us-east-1 / East US / us-central1); Linux only.
- Instances assumed running 730 h/mo; storage volumes default to 5 GB when
  not discoverable from attributes; serverless assumes 1M requests/mo.
- Excluded on purpose: data transfer/egress, NAT/VPN gateways, EBS/disk
  storage, free-tier discounts beyond what notes state, spot/reserved
  pricing, taxes.
- Resources with no pricing entry report `monthly: 0` and a
  `no pricing entry` note — they never fail the scan.

## Extending pricing

```go
cost.RegisterExtraPricing("aws", map[string]cost.Price{
    "ec2.instance:t3.large": {Unit: cost.UnitHour, USD: 0.0832, Notes: "override"},
})
```

Extra entries override built-ins, add new services/providers, and survive
`LoadPricing()` reloads. GCP ships both service-qualified keys
(`storage.bucket`, `pubsub.topic`, `firestore.collection`,
`secretmanager.secret`, `run.run_service`, `sql.sql_instance`,
`gke.gke_cluster`) and type-only fallbacks, since the GCP service package
lands after this engine.

## Tests

`go test ./internal/cost/...` seeds one resource per provider
(aws/s3 bucket, aws/ec2 t3.micro, azure/aks cluster, gcp/sql postgres),
asserts non-zero total, per-provider split summing to total,
`cost_monthly` persistence, pricing overrides, and CSV export format.

The Terraform-state coverage seeds realistic state files into the real
`aws_s3_objects`, `gcp_gcs_objects`, and `azure_blobs` tables, then asserts
the aggregated `Breakdown` matches the pricing tables, that neither the
resources registry nor a primary table is mutated, and that missing objects,
unknown providers, and invalid state JSON are reported per-source instead of
failing the request.
