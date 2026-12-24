# Feature delivery and dashboard recovery

Nimbus ships its operational dashboard in the emulator image. The `dashboard`
feature is controlled at runtime with open-source Flagsmith OSS by default
(ADR 0002). Nimbus still works without Flagsmith: the environment gate remains
the deterministic offline fallback, initial value, and emergency recovery path.

## Decision — updated 2026-12-05 (ADR 0002)

Flagsmith OSS is the default remote feature-delivery provider. It is evaluated
by the Go backend only, never by browser JavaScript. Feature delivery controls
presentation only: authentication, authorization, licensing, migrations,
health, destructive-operation safety, provider correctness, and the SDK proxy
must never depend on a feature flag.

`NIMBUS_DASHBOARD_ENABLED` remains the offline fallback and preserves its
existing boolean contract. Accepted values are case-insensitive `1`, `true`,
`yes`, `on`, `0`, `false`, `no`, and `off`. An invalid explicit value stops
startup with the variable name and invalid value.

## Configuration

| Variable | Default | Purpose |
|----------|---------|---------|
| `NIMBUS_DASHBOARD_ENABLED` | `1` | Initial value and emergency offline fallback |
| `NIMBUS_FLAGSMITH_ENABLED` | `1` | Enable Flagsmith-backed dashboard delivery (default) |
| `NIMBUS_FLAGSMITH_SERVER_KEY` | empty | Flagsmith **server/environment SDK key**; required for remote evaluation |
| `NIMBUS_FLAGSMITH_URL` | `https://edge.api.flagsmith.com/api/v1` | Flagsmith API base URL (self-hosted: e.g. `http://flagsmith:8000/api/v1`) |
| `NIMBUS_FLAGSMITH_POLL_INTERVAL` | `30s` | Delay between refreshes |
| `NIMBUS_FLAGSMITH_TIMEOUT` | `5s` | Maximum duration of each Flagsmith request |

The server key is not a Flagsmith administrative API token. Keep it in runtime
configuration, do not embed it in the dashboard, and do not print it in logs.
If Flagsmith is enabled but the server key is empty, Nimbus falls back to the
environment gate so startup and operation are not broken.

### Evaluation and outage behavior

- Before the first successful Flagsmith response, Nimbus uses
  `NIMBUS_DASHBOARD_ENABLED`.
- A successful response replaces the cached value. The next browser request
  uses it; no Nimbus rebuild or restart is required. Allow one poll interval
  plus the request timeout for a toggle to take effect.
- If a refresh times out, returns an error, or returns malformed data, Nimbus
  retains the last known-good value. A missing `dashboard` flag leaves the
  cached value unchanged.
- If Flagsmith is enabled but unreachable/misconfigured (for example missing
  server key), Nimbus uses the environment fallback rather than failing startup.
- Disabling Flagsmith (`NIMBUS_FLAGSMITH_ENABLED=0`) returns control to
  `NIMBUS_DASHBOARD_ENABLED` after a Nimbus restart/recreate.

When the dashboard is on, `GET /` redirects to `/dashboard`, and
`/dashboard*`, `/login`, and embedded assets serve the SPA. When off, `/`
returns headless JSON and those dashboard routes return `404`. `/docs/*`,
health/readiness, metrics, OpenAPI, admin/provider APIs, and the SDK proxy
remain available in both modes. Existing browser sessions may retain loaded
client assets; route availability is not a security boundary.

## Self-host with Docker Compose

From this directory:

```bash
cp .env.example .env
# Set FLAGSMITH_DB_PASSWORD and FLAGSMITH_DJANGO_SECRET_KEY to strong,
# independent local secrets in .env.
docker compose -f compose.yaml -f compose.flagsmith.yaml up -d
```

Open the Flagsmith administration UI at `http://127.0.0.1:8000` (or the
configured `FLAGSMITH_PORT`) and create the initial administrator, a project,
and an environment. Create the boolean feature `dashboard` and each
`dashboard_side_menu_*` key registered in `docs/INTERFACES.md`, initially
enabled, then copy that environment's **Server-side Environment Key** into
`NIMBUS_FLAGSMITH_SERVER_KEY` in `.env`. This is an SDK environment key, not an
admin API token. Each side-menu key independently controls its own menu item
and direct dashboard route; existing Topology, Terraform, and Marketplace
module flags remain separate.

Recreate Nimbus after changing its environment:

```bash
docker compose -f compose.yaml -f compose.flagsmith.yaml up -d --force-recreate --no-deps emulator
```

Toggle `dashboard` or any individual `dashboard_side_menu_*` key in Flagsmith
and wait for the next poll. Side-menu changes appear in the dashboard after its
next feature refresh or browser focus without recreating Nimbus. The base
`compose.yaml` does not start or require Flagsmith; omit the overlay for an
environment-only installation.

For internet-exposed deployments, put Flagsmith behind TLS and appropriate
network access controls, restrict its administration UI, back up its
PostgreSQL volume, and test restoration. Keep Nimbus-to-Flagsmith traffic on a
private network or TLS endpoint. Review Flagsmith upgrades before deploying
them; the supplied images are pinned rather than tracking `latest`.

## Emergency recovery

To bypass Flagsmith and force headless mode:

```dotenv
NIMBUS_FLAGSMITH_ENABLED=0
NIMBUS_DASHBOARD_ENABLED=0
```

Recreate/restart Nimbus. To restore the dashboard without Flagsmith, use
`NIMBUS_DASHBOARD_ENABLED=1` instead. Nimbus state and provider/admin APIs do
not depend on the Flagsmith containers.

## Verification

Test the same running Nimbus process in all three states:

1. Start with Flagsmith unavailable and verify the environment fallback.
2. Toggle `dashboard` off and on and verify `/` changes after polling, without
   restarting Nimbus; verify health and an authenticated API route throughout.
3. Stop Flagsmith after a successful refresh and verify the last known-good
   value remains effective.

Run the focused concurrency tests with:

```bash
go test -race ./pkg/featuregate ./pkg/webui ./pkg/app
```
