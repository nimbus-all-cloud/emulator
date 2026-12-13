# Infrastructure Worklog

## 2026-12-10 — Optional self-hosted Flagsmith

- Compliance anchor: Flagsmith is opt-in through `compose.flagsmith.yaml`; base Compose starts no Flagsmith services.
- Added pinned Flagsmith 2.297.1 migration, API/dashboard, and task-processor services with PostgreSQL 15.5-alpine.
- Added persistent PostgreSQL storage, health-gated startup, an internal private network, and loopback-only UI publishing.
- Added Nimbus Flagsmith environment defaults in base Compose; the overlay enables Flagsmith and supplies its internal API URL.
- Added commented local Flagsmith settings and placeholder-only secrets to `.env.example`.
- Verified `docker compose -f compose.yaml config --quiet`: passed.
- Verified `FLAGSMITH_DB_PASSWORD=config-only-db-password FLAGSMITH_DJANGO_SECRET_KEY=config-only-django-secret NIMBUS_FLAGSMITH_SERVER_KEY=config-only-server-key docker compose -f compose.yaml -f compose.flagsmith.yaml config --quiet`: passed.
- Rendered assertions confirmed no base Flagsmith services, retained `compose2swarm`, internal-only PostgreSQL, and the loopback UI binding.
- No services were started and no images were pulled during the static validation task.

## 2026-12-10 — live disposable smoke

- Started pinned Flagsmith, PostgreSQL, migrations, and task processor under the disposable `nimbus-flagsmith-smoke` Compose project.
- Issue: `internal: true` left the configured loopback UI port unreachable despite healthy containers → use a dedicated bridge network with no database port and loopback-only UI publishing.
- Verified host `GET /health` returns 200 and `/api/v1/flags/` rejects an invalid environment key with 403.
- Full remote toggle through Nimbus was not completed; focused automated tests cover the evaluator and cached toggle behavior.
- Removed all disposable containers, network, volume, and temporary smoke data.
