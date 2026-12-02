# SPEC-FIDELITY — Sanitized capture/replay and live replication (Nimbus 1.0)

This document is the implementation contract for the third approved Nimbus
1.0 slice. It extends `docs/project/specs/core.md` without weakening existing workspace, auth,
quota, audit, SQLite/PostgreSQL, or frontend-separation guarantees.

**Status:** Delivered and release-gated on 2026-08-29. Exact verification
evidence is retained in
[`docs/enterprise-implementation-status.md`](../../enterprise-implementation-status.md).

## 1. Non-negotiable safety rules

- A recording is workspace-local. Requests, responses, diffs, inventories,
  source cursors, and runs never cross the selected workspace.
- Cloud/Nimbus authorization, cookies, signing keys, security tokens, signed
  query parameters, and secret-like JSON/form/XML fields are removed before a
  body can be sent to or persisted by Nimbus. The server sanitizes imported
  data again; CLI-side sanitization is defense in depth.
- Binary/unknown bodies are represented by SHA-256, byte count, and
  `omitted=true`; they are never persisted. JSON/form/XML/text is bounded to
  64 KiB per side and carries an explicit truncation flag.
- The real-cloud capture proxy permits only GET/HEAD by default. Mutating real
  cloud calls require the explicit `--allow-mutations` flag.
- Replay targets Nimbus only. It never sends a recorded request back to the
  real cloud. The default creates and then purges a disposable replay
  workspace; in-place replay requires an explicit option.
- Pull replication requires HTTPS except loopback. Private/link-local targets
  are denied unless `NIMBUS_REPLICATION_ALLOW_PRIVATE=1`; special-purpose,
  unspecified, and multicast ranges remain denied. Redirects are never
  followed. Authorization values come from a named environment variable and
  are not stored in the database.
- Replication strips secret values from attributes. Pruning removes only
  resources still owned by that replication source; it never deletes local or
  another source's resources.

## 2. Durable model (`internal/fidelity`)

Additive dual-dialect migrations, all timestamps on wall time:

- `fidelity_captures`: id/workspace/name/description/status/source,
  provider/service/method/path filters, ignored/unordered JSON-pointer lists,
  creator and start/stop timestamps.
- `fidelity_interactions`: ordered sanitized request/response envelope,
  payload hashes/sizes/omission/truncation, source and capture timestamp.
- `fidelity_replay_runs`: source capture, isolated/target workspace, aggregate
  pass/mismatch/skip/error counts and lifecycle.
- `fidelity_diffs`: one result per interaction with expected/actual status,
  body hashes, normalized difference JSON, latency, and outcome.
- `fidelity_replication_sources`: push or pull inventory-v1 source, provider,
  write-only authorization environment reference, interval, prune/conflict
  policy, HA lease/retry state, and last outcome.
- `fidelity_replication_runs`: discovered/imported/updated/skipped/conflicted/
  pruned/error counts and bounded item errors.
- `fidelity_replica_resources`: source ownership of hydrated registry/native
  rows, external ID, fingerprint, and last-seen timestamp.

Workspace deletion must purge all seven tables.

## 3. Capture and cassette API

Routes inherit the shared `/api/v1` auth/workspace/RBAC/audit boundary:

```text
GET/POST  /api/v1/fidelity/captures
GET/DELETE /api/v1/fidelity/captures/{id}
POST      /api/v1/fidelity/captures/{id}/stop
GET/POST  /api/v1/fidelity/captures/{id}/interactions
GET       /api/v1/fidelity/captures/{id}/export
POST      /api/v1/fidelity/captures/import
POST      /api/v1/fidelity/captures/{id}/replay
GET       /api/v1/fidelity/replays
GET       /api/v1/fidelity/replays/{id}
GET       /api/v1/fidelity/replays/{id}/diffs
```

An active emulator capture is a provider interceptor installed after
authentication/governance and before chaos/service dispatch. Filters are
provider, service, method, and Go `path.Match` pattern; empty means any.
External interactions use the same sanitizer/validator and sequence ledger.
Export/import uses versioned `nimbus-cassette-v1` JSON and never includes
workspace ownership or credentials from another deployment.

## 4. Replay and diff

Replay is synchronous and bounded to 500 interactions per run. By default it:

1. creates `replay-<random>` with no external member;
2. rebuilds provider-prefixed requests from sanitized envelopes;
3. dispatches them through the real Nimbus router with an unforgeable
   in-process trusted context, preserving governance/chaos/inspector behavior
   but bypassing the unavailable original cloud credential;
4. skips requests whose payload was omitted or truncated when exact replay is
   impossible;
5. compares exact status plus normalized body and selected safe response
   headers; JSON object key order is ignored, caller JSON pointers may be
   ignored, and configured array pointers compare as unordered canonical sets;
6. persists one bounded diff per interaction and aggregate score; and
7. purges the disposable workspace even after a mismatch/error.

JSON differences use RFC 6901 pointers and `missing`, `unexpected`, or
`changed` kinds. Non-JSON text compares normalized line endings. Binary
expected responses compare SHA-256 only. A mismatch is evidence, not a failed
HTTP replay request; the run itself is `completed` unless dispatch/storage
failed.

## 5. Real-cloud capture CLI

```text
nimbus capture --upstream URL --provider aws --service s3 \
  --endpoint NIMBUS --token TOKEN --workspace NAME --name CASSETTE \
  [--listen 127.0.0.1:4567] [--allow-mutations]
```

The local reverse proxy preserves native cloud authentication upstream,
sanitizes both sides locally, and posts only the safe envelope to the capture.
SIGINT/SIGTERM stops the capture before shutdown. TLS verification stays on;
HTTPS is required except for loopback development targets, and upstream base
URLs containing user information, query strings, or fragments are rejected.

## 6. Live inventory replication

Routes:

```text
GET/POST  /api/v1/fidelity/replication/sources
GET/PUT/DELETE /api/v1/fidelity/replication/sources/{id}
POST      /api/v1/fidelity/replication/sources/{id}/sync
POST      /api/v1/fidelity/replication/sources/{id}/inventory
GET       /api/v1/fidelity/replication/sources/{id}/runs
```

The versioned payload is:

```json
{
  "format": "nimbus-inventory-v1",
  "generated_at": "RFC3339",
  "resources": [{
    "external_id": "provider-stable-id",
    "provider": "aws",
    "service": "s3",
    "type": "bucket",
    "name": "example",
    "region": "us-east-1",
    "attributes": {}
  }]
}
```

Push sources accept the body from an authenticated collector. Pull sources
fetch it immediately or every 60–86,400 seconds with a database lease so only
one replica runs a source. Active work renews its 30-second lease every 10
seconds and joins the renewal worker before release. `authorization_env` must match
`NIMBUS_REPLICATION_AUTH_[A-Z0-9_]+`; its value is read only at request time.
Failures retain the prior mirror and retry with bounded exponential backoff.

`conflict_policy=skip` (default) leaves an existing unowned/differently-owned
resource unchanged and reports a conflict. `overwrite` explicitly hydrates
it and transfers ownership. Mapped Terraform resource families update their
native primary table plus the generic registry; other registered types remain
registry-visible and are reported `registry_only`. A successful complete
inventory may prune missing source-owned rows when `prune=true`; an invalid or
partial inventory never prunes.

The CLI exposes `nimbus replicate source list|create|sync|delete` and
`nimbus replicate push SOURCE --file inventory.json` using the normal
endpoint/token/workspace environment fallbacks.

## 7. Dashboard, docs, and gate

`/dashboard/fidelity` provides capture lifecycle/export/replay, run score and
diff inspection, and replication source/run management. Secrets are never
rendered. The canonical guide lives at `docs/fidelity.md`, is imported by
the independent public site, and all routes/schemas are in both byte-identical
OpenAPI document.

The slice is delivered only after sanitizer leak tests, cassette round-trip,
isolated replay/cleanup and JSON diff tests, push/pull/prune/conflict tests,
HA lease tests on PostgreSQL, dashboard/site builds, full Go/vet/build, and an
authenticated packaged-image smoke all pass.
