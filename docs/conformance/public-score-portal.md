# Public longitudinal conformance scores

The optional public portal exposes aggregate `nimbus-conformance` v1 results at `/conformance`. It does not require a dashboard session and does not render the operational dashboard layout.

## Publication workflow

Generate the existing report with `go test ./tests/conformance/...`, then submit `tests/conformance/report.json`:

```bash
curl --fail-with-body -X POST "$NIMBUS_URL/api/v1/conformance/scores" \
  -H "Authorization: Bearer $NIMBUS_TOKEN" \
  -H "X-Nimbus-Workspace: $NIMBUS_WORKSPACE" \
  -H "Content-Type: application/json" \
  --data-binary @tests/conformance/report.json
```

The shared authentication and workspace boundary applies. The resolved principal must have the workspace administrator role. Ingestion remains available when the public portal is disabled. With authentication disabled, the existing local recovery behavior permits ingestion.

The decoder rejects unknown fields, missing required fields, malformed timestamps, unsupported providers/statuses, invalid identifiers, trailing JSON, and bodies over 2 MiB. It does not retain the submitted report.

## Public projection and retention

A record contains only:

- content ID, suite, schema version, and report generation timestamp;
- service and operation counts;
- passed, failed, and skipped counts; and
- `passed / (passed + failed) * 100`.

Skipped operations are excluded from the denominator. A report with no passed or failed operations scores zero. Canonical UTC timestamps and deterministic aggregate JSON produce a SHA-256 content ID, so submitting the same projection is idempotent even when private report details differ.

The additive global `conformance_public_scores` table has no workspace column or foreign key. Records are retained independently of Marketplace history cleanup. Workspace identity, provider/service/operation identities, reasons, Docker availability, inputs, logs, plan attributes, and module identity are neither stored nor returned.

## Public reads and rollout

- `GET /api/v1/public/conformance/scores` returns `{score, methodology}`. `score` is `null` before the first publication.
- `GET /api/v1/public/conformance/scores/history?cursor=&limit=` returns `{items, next_cursor}` in descending `generated_at` and ID order. The default limit is 25; valid limits are 1–100. Cursors are opaque and must be passed back unchanged.

Both reads are anonymous only while `public_conformance_score_portal` is enabled. Disabled reads return 404. The environment fallback is `NIMBUS_FEATURE_PUBLIC_CONFORMANCE_PORTAL=0`; generic Flagsmith polling supplies runtime changes and retains the last-known-good value during outages, otherwise remaining disabled. Other authentication and administration routes retain their existing behavior.

All new-route errors use the structured `{error: {code, message, details}}` envelope. The standalone UI hides scores and history when the API reports that the portal is disabled; there is no landing-page navigation link in the embedded dashboard.
