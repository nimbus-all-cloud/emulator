# Feature delivery and dashboard recovery

This repository-private decision record defines the dashboard startup gate and
the boundary for a possible future Flipt integration.

## Decision — updated 2026-09-07

Nimbus again ships one flagship emulator image with its operational dashboard
compiled into the Go binary. The dashboard is a product advantage, not a
separate derived artifact.

| Runtime | Dashboard default |
|---------|-------------------|
| `ghcr.io/nimbus-emulator/emulator:<version>` | On |
| Direct source execution | On when unset |
| `apps/emulator/compose.yaml` | On |
| Helm chart and raw Kubernetes manifests | On |
| `nimbus test` | Independent; no UI is started for ephemeral module tests |

`NIMBUS_DASHBOARD_ENABLED=0` remains an emergency recovery/headless switch.
It is not an authorization, confidentiality, license, or correctness boundary.

## Runtime contract

`apps/emulator/internal/featuregate` evaluates values once during `app.New`.
Accepted values are case-insensitive `1`, `true`, `yes`, `on`, `0`, `false`,
`no`, and `off`. An invalid explicit value stops startup with the variable
name and invalid value.

When the dashboard is on:

- `GET /` redirects to `/dashboard`;
- `/dashboard*`, `/login`, and embedded content-hashed assets serve the SPA;
- authentication and RBAC protect dashboard/admin/provider operations.

When the dashboard is off:

- `GET /` returns JSON with `mode: "headless"` and
  `dashboard_enabled: false`;
- `/dashboard*`, `/login*`, and `/assets/*` return a dashboard-disabled `404`;
- `/docs/*` still redirects to `NIMBUS_SITE_URL` or the repository user guides;
- health, readiness, metrics, Swagger/OpenAPI, admin/provider APIs, automatic
  SDK proxy, migrations, licensing, and `nimbus test` continue normally.

Feature delivery must never control authentication, authorization, license
enforcement, database migrations, destructive-operation safety, or provider
correctness.

## Local development

```bash
cd apps/emulator
cp .env.example .env
docker compose --profile postgres up -d --build
```

For hot reload:

```bash
cd apps/emulator
NIMBUS_AUTH=0 go run ./cmd/server
npm --prefix dashboard run dev
```

## Release verification

Every release must test both presentation paths against the same backend:

1. Build the final emulator image and verify the default root redirect,
   dashboard deep link, login flow, API health, and automatic SDK proxy.
2. Restart the same image with `NIMBUS_DASHBOARD_ENABLED=0` and verify the
   headless JSON/route contract while backend tests continue to pass.
3. Verify the image contains no public landing-page source or documentation;
   those belong only to `apps/site`.

The recovery path exists so an operator can isolate a presentation regression
without losing state or provider APIs. It does not justify publishing an
untested dashboard.

## Flipt position

Flipt is not a runtime dependency. A mandatory flag service would add another
container, startup dependency, persistence choice, authentication surface,
upgrade path, and failure mode to a self-contained emulator, especially for
offline installs.

A future optional adapter may implement the existing `featuregate.Gate`
interface after a separate design/security/license review. Requirements:

1. Run Flipt as a separately pinned Compose/Helm service, never in browser
   JavaScript or the Nimbus process.
2. Evaluate flags in the backend and never expose an administrative token to
   the dashboard.
3. Keep a bounded cache and deterministic local fallback for outages.
4. Never place authentication, data safety, migrations, licensing, or provider
   correctness behind a remote flag.
5. Protect Flipt with TLS/authentication, back up its storage, review telemetry,
   and revalidate its current server/SDK licenses before adoption.

Until that review is approved, environment-backed gates are the only supported
implementation.
