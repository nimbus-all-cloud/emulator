# Fidelity integration

`internal/fidelity` owns sanitized capture/replay/diff and versioned inventory
replication. `internal/app` is the sole composition root: it applies
`Migrations()`, constructs one `Engine`, mounts `RegisterRoutes`, installs the
provider interceptor after auth/governance and before chaos, starts the pull
scheduler, and closes the engine during shutdown.

## Package boundaries

- `internal/sanitize` is the only accepted body/header/query/attribute
  sanitization implementation. CLI sanitization is defense in depth; every
  append/import/push path sanitizes again here before persistence.
- `internal/internalcall` marks trusted in-process replay. It cannot be
  produced from an HTTP header and bypasses only the unavailable original
  Nimbus credential, not workspace/governance/chaos/inspector behavior.
- `internal/terraform` exports `HydrateResourceContext` and
  `RemoveHydratedResourceContext`; replication must use those functions so
  mapped families maintain native tables and the generic registry together.
- `db.Store.DeregisterResourceIDContext` is the exact-ID delete seam used by
  source-owned pruning and preserves resource observers.
- `workspaces.Delete` purges all eight `fidelity_*` tables, including reviewed
  fixtures.

## Durable ownership rules

`fidelity_replica_resources` is authoritative for a source's ownership. A
fingerprint is calculated from the sanitized canonical inventory resource.
Unchanged owned items are skipped. A local or differently owned resource is a
conflict unless the source explicitly uses `overwrite`, which transfers the
mapping only after hydration succeeds. Prune is evaluated only after a fully
validated successful document and only against mappings for that source.

Deleting a source deletes mappings and run history but keeps resource rows.
This prevents a control-plane delete from becoming an unexpected cloud-state
bulk delete.

## Pull-worker contract

The scheduler scans enabled due pull sources. `acquireSource` performs a
database compare-and-set on a 30-second lease; active push and pull work renews
that lease every 10 seconds, and the current process cannot re-enter its own
active lease. Renewal stops and joins before release so a stale worker cannot
extend a later operation. URL preflight and the actual dial both enforce the
approved IP, redirects are disabled, and authorization values are looked up
from `NIMBUS_REPLICATION_AUTH_*` only for the duration of the request.

Do not expose `AuthorizationEnv` through a public response. Store methods use
an explicit internal reveal flag only for update/fetch execution; public
source reads return `AuthorizationConfigured` alone.

## Replay contract

Replay accepts stopped captures only and never uses the capture source URL.
The default target is a freshly created disposable workspace. Cleanup runs on
every exit path. Exact request replay is skipped for omitted/truncated
payloads. Comparison records one bounded `fidelity_diffs` row per interaction
and preserves mismatches as evidence rather than treating them as transport
failure. Failure to persist any replay outcome is itself retained on the run
and makes that run fail.

## Fixture promotion contract

`PromoteReplay` accepts only a completed run with `total > 0`, every outcome
matched, and zero mismatches, skips, errors, or run error. The caller must set
`reviewed=true` and have workspace-manager authority. The generated
`nimbus-conformance-fixture-v1` document deliberately excludes workspace,
actor, database IDs, timestamps, and durations while preserving sanitized
request/response evidence and stable source capture/replay identifiers.

Fixtures are unique by workspace/name and workspace/run, persist in
`fidelity_fixtures`, and are included in workspace deletion. Any format change
requires a new explicit fixture version and deterministic export tests.

## Extension checklist

When changing the cassette or inventory contract:

1. add a new explicit format version rather than silently reinterpreting v1;
2. update server validation and resanitization tests;
3. update `apps/emulator/api/openapi.yaml` and
   `apps/site/docs/fidelity.md` from the repository root;
4. cover SQLite and PostgreSQL migrations/lease behavior;
5. verify workspace purge and source-only prune; and
6. pass dashboard/site builds, the full Go/vet gate, and authenticated
   packaged-runtime smoke.
