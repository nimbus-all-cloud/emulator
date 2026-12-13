# ADR 0002: Flagsmith as the default feature delivery

- Date: 2026-12-05
- Status: Accepted
- Supersedes: ADR 0001

## Context

ADR 0001 introduced open-source Flagsmith as an optional backend-polled
feature evaluator, keeping the process-local environment gate as the only
always-on delivery path. The decision was accepted on 2026-12-04.

The operator then decided to use Flagsmith instead of the internal
feature-flag mechanism: Flagsmith offers a toggle workflow (remote enable /
disable, no rebuild or restart) that the environment-only gate cannot express.
The replacement targets the existing `featuregate` package public seam and adds
the Flagsmith OSS backend behind it.

## Decision

Use open-source Flagsmith as the default backend feature-flag provider for the
dashboard gate. The `featuregate` package now resolves, in order:

1. an injected gate (tests only),
2. the Flagsmith OSS polled gate when `NIMBUS_FLAGSMITH_ENABLED` is enabled and
   a server environment key is configured,
3. the deterministic environment fallback (`NIMBUS_DASHBOARD_ENABLED`) when
   Flagsmith is disabled, unconfigured, or unavailable before the first
   successful remote evaluation / after failures.

The environment fallback remains the initial value and offline/emergency
recovery path; the Flagsmith gate retains the last known-good value during
outages.

## Consequences

Dashboard toggles propagate after one polling interval without rebuilding or
restarting Nimbus. Self-hosted deployments use the pinned open-source Flagsmith
image plus its PostgreSQL backing service via `compose.flagsmith.yaml`. The
environment key is a server-side SDK environment key, never an admin token or a
browser key.

Only presentation features may use this mechanism; auth, authorization,
licensing, migrations, destructive safety, provider correctness, health, and
the SDK proxy never depend on it.
