# ADR 0001: Optional Flagsmith feature delivery

- Date: 2026-12-04
- Status: Superseded by ADR 0002

## Context

The dashboard gate was a process-local startup snapshot, so changing it
required a restart. Operators want an accessible toggle without making a remote
service mandatory for the self-contained emulator.

## Decision

Use open-source Flagsmith as an optional backend-polled evaluator. Preserve the
existing environment gate as the initial value and offline fallback. Cache the
last successful remote value, evaluate it for each dashboard request, and keep
Flagsmith disabled by default. Provide an opt-in Compose overlay with pinned
images and persistent storage.

## Consequences

Dashboard changes propagate after one polling interval without rebuilding or
restarting Nimbus. Flagsmith adds optional operational infrastructure and a
PostgreSQL backup responsibility. Failures do not prevent startup or interrupt
provider/admin behavior; they retain the last known-good presentation value.
Only presentation features may use this mechanism.
