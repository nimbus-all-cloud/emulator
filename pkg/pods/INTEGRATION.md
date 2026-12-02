# internal/pods — INTEGRATION

Versioned, workspace-local state pods and locking. The original contract came
from SPEC-PHASE2 §2; this file documents the current 0.5 integration.

## API surface

Mounted at the app.go `PODS` marker via `pods.RegisterRoutes(root, store)`
after `store.ApplyMigrations(pods.Migrations(store.Dialect()))`:

| Route | Behavior |
|---|---|
| `GET /api/v1/pods` | List pods: name, description, size_bytes, created_at, updated_at, lock status |
| `POST /api/v1/pods` | `{name, description?}` → snapshot CURRENT state into a pod (201 create, 200 overwrite) |
| `GET /api/v1/pods/{name}?version=N` | Download current or selected immutable snapshot version (`application/gzip`, attachment) |
| `PUT /api/v1/pods/{name}` | Upload blob as new/updated pod (`push`; `?description=` optional; 400 unless gzipped SQLite image) |
| `DELETE /api/v1/pods/{name}` | Delete pod and its lock (204 / 404) |
| `POST /api/v1/pods/{name}/load?version=N` | Restore current or selected version into the active workspace. Requires caller-held lock via `X-Nimbus-Owner` header → 409 when unlocked or held by another owner. Admin-only `?force=true` bypasses |
| `POST /api/v1/pods/{name}/lock` | `{owner, ttl_s?}` (default 300 s) → acquire/extend; 409 when held by another live owner; expired locks are lazily reaped |
| `DELETE /api/v1/pods/{name}/lock` | Release; owner (`X-Nimbus-Owner`) or `?force=true` (204 / 404 / 409) |

## Snapshot format & Postgres choice

Snapshot bytes are ALWAYS a gzipped, self-contained SQLite database image,
regardless of the live store dialect:

- save on SQLite → `VACUUM INTO` a temp file (consistent, no WAL sidecars) → gzip
- save on Postgres → per-table row copy OUT into a temp SQLite file
  (columns mapped from `information_schema` to TEXT/INTEGER/REAL/BLOB), then gzip
- load on SQLite → gunzip → `ATTACH` → per-table replace in one tx (the
  terratest/snapshot.go technique, duplicated — terratest is a test helper
  and is not imported from prod code)
- load on Postgres → gunzip → per-table `DELETE` + `INSERT` in ONE
  transaction, values coerced to each target column's `information_schema`
  data type (int/float → text stringify, string → int/float parse, bytea
  passthrough, bool ↔ int)

Postgres choice made: **full per-table tx restore implemented** (not the 501
fallback). Caveat: no Postgres server is available in this environment, so
the Postgres save/load paths are code-reviewed but not executed in tests;
SQLite paths are fully covered. `pods` save/download/round-trip semantics are
identical on both dialects by construction (same portable snapshot file).

Only rows owned by the request workspace are captured and restored. Workspace,
auth-user, licensing, and migration control-plane data are never replaced.
Pod blobs, immutable versions, and locks are themselves workspace-scoped.

## Load safety

- Single-flight mutex serializes all restores (concurrent loads queue, all succeed).
- No restart needed after load: services read through db helpers, state is live.
- Lock owner identity: `X-Nimbus-Owner` while auth is off; with auth on the
  authenticated principal is authoritative.
- Lock TTL, pod version timestamps, and all other operational safety checks use
  real wall time, so freezing an emulated workspace clock cannot strand a
  lock.

## Workspace and RBAC contract

The protected extension boundary resolves authentication and the active
workspace before pod handlers run. A pod never lists, downloads, locks, loads,
or deletes data from another workspace. `?force=true` on load/unlock requires
the authenticated `admin` role; developers cannot impersonate a lock owner.
When auth is disabled, all pod operations remain in `default` and the explicit
owner header keeps the backward-compatible local workflow.

## CLI

`cmd/nimbus/pod.go` registers `nimbus pod` (registerCommand in init):

```
nimbus pod list
nimbus pod save NAME [--description D]
nimbus pod load NAME [--owner O] [--force] [--ttl S]
nimbus pod delete NAME
nimbus pod push NAME --file state.db.gz [--description D]
nimbus pod pull NAME --file out.gz
```

Global flags: `--endpoint URL` (fallback `NIMBUS_ENDPOINT`), `--token T`
(fallback `NIMBUS_TOKEN`, sent as `Authorization: Bearer`), and `--workspace`
(fallback `NIMBUS_WORKSPACE`, then `default`). `load` performs lock → load →
unlock (best-effort release on success; the lock is kept on failure for
investigation).
