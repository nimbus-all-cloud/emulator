# Feature migration plan: Flagsmith OSS default delivery

**Date:** 2026-12-04 (updated 2026-12-10)
**Status:** Implemented; focused race tests, build/vet, Compose validation, and self-host health smoke passed.
**Scope:** Replace process-local-only dashboard flag delivery with open-source Flagsmith OSS (default) while preserving the dashboard default-on, environment recovery behavior, and all non-presentation functionality.

## Decision record / assumptions

`docs/feature-delivery.md` is the operator guide; ADR 0002 (`docs/adr/0002-flagsmith-default-feature-delivery.md`) is the decision record.

- `featuregate.Dashboard` remains the sole key and its wire name is exactly `dashboard`; no auth, authorization, licensing, migrations, destructive safety, provider correctness, health, readiness, or SDK proxy behavior may depend on it.
- Flagsmith OSS is the default provider (`NIMBUS_FLAGSMITH_ENABLED` default `1`). Backend-only server-side evaluation uses a server/environment SDK key, never a browser/client key or an admin API token.
- `NIMBUS_DASHBOARD_ENABLED` remains the deterministic local fallback/initial value and defaults to `1`. Its existing boolean parsing and invalid-value startup error remain unchanged; environment edits themselves remain restart-scoped.
- If Flagsmith is enabled but the server key is empty, Nimbus falls back to the env gate (graceful, no broken startup).
- A successful remote evaluation overrides the environment fallback without rebuild/restart. Before the first success, use the parsed environment value. After a success, timeouts, HTTP/client errors, malformed responses, and Flagsmith outages retain the last known-good value; never reset to `true` or `false` merely because polling failed.
- Polling is eventually consistent (default 30 seconds, bounded/configurable). There is no identity targeting, percentage rollout, entitlement, or per-request remote network call in this migration.
- Self-host image pinned in `compose.flagsmith.yaml`; confirm version/license from official Flagsmith sources before claiming externally.

## Configuration and interfaces

- Retain `featuregate.Gate` with `Enabled(Key) bool` and `app.Options.Features` injection so existing static tests/consumers remain valid.
- Add a backend `FlagsmithGate` implementing `Gate`, constructed by `NewFlagsmithGate(Config, *slog.Logger)`. Keep its HTTP evaluator behind a small unexported interface such as `Evaluator.Evaluate(context.Context, Key) (bool, error)` for deterministic fake-client tests.
- Give `FlagsmithGate` bounded lifecycle methods `Start(context.Context)` and `Close() error`; cache immutable key/value snapshots atomically and have `app` stop only the gate it owns during graceful shutdown. Injected test gates are not closed by `app`.
- Introduce env-backed `Config`: `NIMBUS_FLAGSMITH_ENABLED` (default `1` per ADR 0002), `NIMBUS_FLAGSMITH_SERVER_KEY` (environment SDK key; empty uses the environment fallback), `NIMBUS_FLAGSMITH_URL` (default hosted API base, overridable for self-host), `NIMBUS_FLAGSMITH_POLL_INTERVAL` (default `30s`), and `NIMBUS_FLAGSMITH_TIMEOUT` (default `5s`). Reject malformed intervals/timeouts clearly; missing key and remote network failure must not reject startup.
- Change `webui.Options.DashboardEnabled` from a startup boolean to a per-request callback such as `DashboardEnabled func() bool`, supplied by `features.Enabled(featuregate.Dashboard)`. Keep `/` provider-request precedence and existing enabled/disabled route contracts. Update `App.FeatureEnabled` comments/banner wording so they describe the current value and startup banner respectively.

## Delivery waves

### Wave 1 — backend

1. Preserve `Set`, `Static`, `Defaults`, `FromEnv`, and `Gate`; add environment configuration parsing plus the cached/polling `FlagsmithGate` using the official supported Go integration or bounded HTTP API client selected after source review. Avoid a mandatory runtime dependency when disabled.
2. Compose the default gate in `app.New`: parse env first, return static gate when Flagsmith is disabled, otherwise start the remote poller from that fallback. Wire shutdown without goroutine leaks.
3. Evaluate the dashboard gate on each UI request rather than capturing `features.Enabled` once. Do not add flags around auth middleware, APIs, migrations, provider routing, or data operations.
4. Update stale package/app comments from immutable-startup behavior to static-env versus polled-remote behavior.

### Wave 2 — self-host infrastructure

1. Add an opt-in `compose.flagsmith.yaml` overlay with pinned open-source Flagsmith and required database services, health/dependency ordering, persistent volume, private service networking, and no mandatory exposure beyond the local administration port documented for initial setup. Do not make base `compose.yaml` require Flagsmith.
2. Wire emulator `NIMBUS_FLAGSMITH_*` values in the overlay; keep the server key in the operator's untracked `.env`/secret store and never commit a real key. Preserve base dashboard recovery and existing Compose behavior when the overlay is absent.
3. Add placeholder-only settings to `.env.example`. Keep this wave Compose-only unless a separate Helm/raw-Kubernetes requirement is approved; do not silently expand deployment scope.

### Wave 3 — documentation

1. Rewrite `docs/feature-delivery.md` with the ADR, architecture, setup, creating the `dashboard` boolean flag, enabling/disabling it, poll delay, exact fallback/outage semantics, backup/TLS/network/authentication guidance, and emergency recovery (`NIMBUS_FLAGSMITH_ENABLED=0` plus `NIMBUS_DASHBOARD_ENABLED` at restart).
2. Update current architecture/spec documentation that calls the gate immutable (`docs/architecture.md`, `docs/frontend-separation.md`, and relevant `docs/project/specs/core.md` sections) without rewriting historical release notes.
3. Preserve the user's existing `Makefile` and `README.md` edits; do not modify those files for this feature. Use the canonical feature-delivery guide for operator instructions.

## Verification

- **Unit:** env defaults/overrides/invalid values; disabled mode performs no network calls; missing key/config errors; `dashboard` mapping and unknown-key false; initial env fallback; successful on/off refresh; malformed/timeout/HTTP failures before and after first success; last-known-good retention; poll cancellation/close; concurrent reads/race safety.
- **App/UI:** two fake-gate states verify root redirect/headless JSON, dashboard/login/assets 404 behavior, `/docs` behavior, and provider-root precedence. A mutable fake gate toggled against the same running app proves no rebuild/restart; auth, health/readiness, admin/provider APIs, and SDK proxy continue in both states.
- **Commands:** focused `go test ./pkg/featuregate ./pkg/app ./pkg/webui`, then focused `go test -race` for the same packages, the normal full Go suite, and `docker compose -f compose.yaml -f compose.flagsmith.yaml config` (with placeholder secrets) plus existing `make compose-check`.
- **Self-host smoke:** with a disposable local Flagsmith stack and test key, start with remote unavailable to prove env-fallback startup, toggle `dashboard` off/on and observe each change within the configured poll interval without recreating Nimbus, stop/restart Flagsmith to prove last-known-good behavior, and verify backend/auth/API health throughout. Remove disposable resources afterward.
- **Scope audit:** review status/diff and confirm no user Makefile/README edits, conformance output, credentials, or unrelated files were changed. No commit under this planning task.

## Risks / exit criteria

Avoid stale-cache races, per-request latency, secret logging, polling goroutine leaks, and accidental auth gating. Remote unavailability must never prevent Nimbus startup. Delivery is complete only when dynamic on/off and both outage phases are demonstrated, disabled-mode behavior remains unchanged, deployment/docs are reproducible, and all focused/full checks pass or unrelated failures are explicitly reported.
