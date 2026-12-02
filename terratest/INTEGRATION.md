# terratest/ (package `nimbustest`) — INTEGRATION

## What it touches

`nimbustest` is a read-only consumer of existing packages; it changes no
core behavior:

| Dependency | Usage |
|---|---|
| `internal/app` | `app.New(app.Options{Gateway, DB, Logger})`, `ListenAndServe(l)`, `Shutdown(ctx)`, `Store()` |
| `internal/gateway` | `gateway.Config{Port, DefaultRegion}` (never reads env because both fields are set) |
| `internal/db` | `db.Config{SQLitePath}`; `Store.DB()` for `VACUUM INTO` snapshots and ATTACH-based restores |
| `internal/adminapi` | `GET /api/v1/health` (boot probe), `GET /api/v1/requests` (inspector log for `Requests()` and JUnit `<system-out>`) |
| `internal/terraform` | `POST /api/v1/terraform/import` (fixture seeding for `WithFixture*` options) |

Boot contract (SPEC-PHASE1 §1): `net.Listen("tcp","127.0.0.1:0")` →
`app.New` with `db.Config{SQLitePath: <tmpdir>/nimbus.db}` →
`go app.ListenAndServe(l)` → poll `/api/v1/health` until 200 (5s timeout).
Cleanup: record owning-test result → write JUnit if `WithJUnit` (server still
up so the request log can be fetched) → `Shutdown` (5s ctx) → delete temp
dir unless `WithKeepState`.

## Isolation model

**namespace = instance.** Every `New` gets its own ephemeral port, its own
temp-dir SQLite file, and its own request log. There are no globals or shared
caches, so `t.Parallel()` tests and multiple instances per test are safe.

## How to extend

- **New Option**: add a field to `config`, a `WithX(...) Option` in
  `instance.go`, and apply it in `New` (before boot for region-like settings,
  after `waitHealthy` for anything needing HTTP).
- **New env var**: extend `Instance.Env()`; `SetEnv` picks it up
  automatically. Keep names aligned with the `nimbus test` CLI's subprocess
  environment (SPEC-PHASE1 §2).
- **Snapshot/Restore**: implemented stdlib-only via `VACUUM INTO` (snapshot)
  and `ATTACH` + per-table copy inside one transaction (restore). If core
  later exposes a first-class backup API on `db.Store`, switch to it — the
  `Snapshot`/`Restore` signatures do not change.
- **JUnit**: report shape lives in `junit.go` (`junitTestsuite`/`junitCase`).
  Add attributes/elements there; `parseJUnit` in `instance_test.go` validates
  well-formedness and counts.

## Known limitations

- Restore replaces table **contents**; schema is assumed fixed by the
  (idempotent) migrations applied at boot — true for every Nimbus instance.
- The instance should be quiesced (no in-flight provider calls) during
  `Snapshot`/`Restore`; the store's single-connection SQLite handle
  serializes the copy itself, but concurrent writes are not waited out.
- `SetEnv` uses `t.Setenv`, which is incompatible with `t.Parallel()` in the
  same test — call `SetEnv` before `Parallel`, or pass `Env()` to a
  subprocess/TF `EnvVars` instead.
