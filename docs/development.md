# Development

This page covers the supported build platforms, toolchain requirements, and
how to update dependencies safely.

Run Go and emulator-specific commands from `apps/emulator/` unless a command
explicitly says to run from the repository root.

On a fresh checkout, install both frontend dependency trees from the root with
`make setup`. The root `Makefile` then exposes the routine `test`, `build`,
`compose-check`, `release-check`, and aggregate `verify` targets.

---

## Supported build platforms

Nimbus builds and runs on:

- **Linux** — `amd64` and `arm64`
- **macOS** — Intel (`amd64`) and Apple Silicon (`arm64`)

The Go backend is compiled with `CGO_ENABLED=0` (the default in the
Dockerfile; `modernc.org/sqlite` is a pure-Go SQLite, so no C toolchain is
needed). A `CGO_ENABLED=0` binary contains no architecture-specific code
paths, and the embedded dashboard is static assets — so the same sources
build identically on every platform. The public site is a separate static
artifact; see [Public Site and Embedded Dashboard](frontend-separation.md).

To cross-compile locally:

```bash
# e.g. build an arm64 binary from an amd64 machine
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./cmd/server
```

## Toolchain requirements

| Tool    | Minimum version              | Notes                                   |
|---------|------------------------------|-----------------------------------------|
| Go      | 1.25.14 (per `apps/emulator/go.mod`) | security-pinned release toolchain |
| Node.js | 20.19+ or 22.12+ (LTS 22 recommended) | Vite 8 engine requirement       |
| npm     | 10+                          | ships with Node 22                      |
| Docker  | any recent (optional)        | only for image builds / Docker-backed services |

## Docker base images

The Dockerfile uses only **multi-arch official images** (each publishes
`linux/amd64` and `linux/arm64` manifests):

- `node:22-alpine3.24` — embedded dashboard build
- `golang:1.27.2-alpine` — backend build
- `alpine:3.24` — runtime

See the README for building multi-arch images with `docker buildx`.

## Dashboard delivery modes

Source execution, the published image, Compose, Helm, and raw manifests keep
the dashboard enabled by default:

```bash
cd apps/emulator
NIMBUS_DASHBOARD_ENABLED=1 go run ./cmd/server
# another terminal
npm --prefix dashboard run dev

# or exercise the embedded production build and Docker-backed services
docker compose --profile postgres up -d --build
```

Compose defaults `NIMBUS_DASHBOARD_ENABLED=1`. Use `0` only to test emergency
recovery/headless behavior. See [Feature Delivery and Dashboard Recovery](feature-delivery.md)
for route behavior, optional Flagsmith runtime toggles and outage fallback, and
the two-mode test matrix.

Runtime logging defaults to `NIMBUS_LOG_LEVEL=INFO`. Use DEBUG while diagnosing
request routing and ERROR when validating low-noise production output. Logging
configuration is parsed once before `app.New`; invalid values must fail before
the database opens. Keep DEBUG summaries metadata-only—never add query strings,
headers, Terraform state, or request/response bodies to process logs.

## Updating dependencies

Policy: track **latest stable security-compatible releases** without moving
past the toolchain declared in `apps/emulator/go.mod`. A dependency update is complete only
after source, race, image, `govulncheck`, and filesystem vulnerability gates
pass.

### Go modules

```bash
# See what would change
go list -u -m all

# Bump one module (or all direct deps)
go get example.com/mod@vX.Y.Z
go get -u ./...        # cautious: may select versions requiring newer Go

# Always finish with:
go mod tidy
go build ./... && go vet ./... && go test ./...
```

If `go mod tidy` or the build fails with `requires go >= 1.2x`, either update
the pinned compiler through the release process or select the newest module
version supported by the current toolchain:

```bash
curl -s https://proxy.golang.org/<module>/@v/list   # candidate versions
curl -s https://proxy.golang.org/<module>/@v/<ver>.mod | grep '^go '
```

Security baseline for `1.0.1` (2026-09-01):

- Go is pinned to `1.25.14` in `apps/emulator/go.mod` and the emulator Dockerfile.
- Docker access uses the supported, versioned `github.com/moby/moby/client`
  and `github.com/moby/moby/api` modules. Do not reintroduce the deprecated
  `github.com/docker/docker` root module.
- gRPC is `v1.83.2`; OpenTelemetry core/exporters are `v1.46.0` and
  `otelhttp` is `v0.71.0`; `golang.org/x/{crypto,net,text}` are on the
  security-reviewed Go 1.27-compatible line.
- `github.com/russellhaering/goxmldsig` is `v1.6.0` for SAML signature
  validation. `modernc.org/sqlite` remains `v1.36.1` until a separately tested
  storage-driver upgrade is approved.

Run the source-aware scanner after every module change:

```bash
go install golang.org/x/vuln/cmd/govulncheck@v1.7.0
govulncheck ./...
```

### npm packages

```bash
# Embedded dashboard (from apps/emulator/)
npm --prefix dashboard outdated
npm --prefix dashboard install <pkg>@latest
npm --prefix dashboard test
npm --prefix dashboard run build

# Public landing/docs site (from repository root)
npm --prefix apps/site outdated
npm --prefix apps/site install <pkg>@latest
npm --prefix apps/site test
npm --prefix apps/site run build
```

Verify both results before committing. The dashboard build must contain only
operational routes and is embedded by `apps/emulator/Dockerfile`; the public
`apps/site/dist/` build must support direct loads of `/docs/*` through the host's
SPA fallback.

### Dashboard browser e2e

A Playwright smoke test drives the real dashboard in headless Chrome against a
locally built emulator server — login, Quick Create an S3 bucket, delete it:

```bash
npm --prefix apps/emulator/dashboard run build   # required once: embeds dist
npm --prefix apps/emulator/dashboard run test:e2e
```

It uses `playwright-core` with the system Chrome (no browser download), skips
cleanly when Chrome is absent, and honors `E2E_CHROME=/path/to/browser` for a
custom binary. CI runs it in the `frontends` job after the dashboard build.

## Release verification

The Docker test target is the reproducible backend/dashboard gate:

```bash
docker build --target test -t nimbus:test apps/emulator
```

For focused package tests on a host with an older Go installation, use the
pinned Docker toolchain wrapper instead of changing the host toolchain:

```bash
apps/emulator/scripts/go-test-docker.sh ./internal/auth ./internal/app
```

See [Local enterprise feature testing](local-enterprise-testing.md) for the
roadmap-wide command matrix and the disposable two-replica PostgreSQL profile.

PostgreSQL-only integration cases are opt-in so the normal unit suite stays
self-contained. Point each variable at a disposable PostgreSQL database, then
run the owning packages:

```bash
NIMBUS_TEST_POSTGRES_MIGRATION_URL='postgres://...' go test ./internal/db -run Postgres
NIMBUS_TEST_POSTGRES_CONCURRENT_URL='postgres://...' go test ./internal/db -run PostgresConcurrent
NIMBUS_TEST_POSTGRES_PROVIDER_MIGRATION_URL='postgres://...' go test ./internal/workspaces -run Postgres
NIMBUS_TEST_POSTGRES_APP_URL='postgres://...' go test ./internal/app -run WorkspaceIsolation
NIMBUS_TEST_POSTGRES_GOVERNANCE_URL='postgres://...' go test ./internal/governance -run PostgresConcurrentQuotaAdmission
NIMBUS_TEST_POSTGRES_FIDELITY_URL='postgres://...' go test ./internal/fidelity -run PostgresFidelity
```

After building and starting a disposable release image with auth enabled, run
the packaged workflow below. It requires `curl`, `jq`, and `tar`; it
intentionally creates and deletes the named workspace.

```bash
NIMBUS_SMOKE_ENDPOINT=http://127.0.0.1:1704 \
NIMBUS_SMOKE_ADMIN_PASSWORD="$NIMBUS_ADMIN_PASSWORD" \
NIMBUS_SMOKE_WORKSPACE=release-smoke \
apps/emulator/scripts/verify-runtime-smoke.sh
```

The smoke script checks the exact release version, 77-service catalog,
dashboard routes and OpenAPI document, logs in, and mints a
workspace/service-scoped token. It sends native S3 and ECR requests without
overwriting SigV4, correlates them to a persisted terminal test session,
validates every file in the evidence archive, and bulk-deletes the resulting
selection. It then proves governance quota compensation, owner locks,
metering, retention, signed SIEM delivery, and support-bundle redaction before
running sanitized S3 capture, isolated replay/diff, push replication and prune.
Finally it deletes the workspace and proves its token was revoked.

To exercise recovery mode, restart the container with
`NIMBUS_DASHBOARD_ENABLED=0` and run with
`NIMBUS_SMOKE_DASHBOARD_ENABLED=0`. All remaining assertions are identical,
which prevents presentation mode from reducing backend coverage.

For a 1.0 release, also render the operator-enabled chart and run the external
load/recovery gate against the packaged image:

```bash
helm lint deploy/helm/nimbus
helm template nimbus deploy/helm/nimbus --set operator.enabled=true >/tmp/nimbus.yaml
apps/emulator/scripts/verify-load.sh http://127.0.0.1:1704 10000 64 750
apps/emulator/scripts/verify-ha.sh http://127.0.0.1:18088 http://127.0.0.1:18089
```

The public-site build must include every slug in `apps/site/src/docPages.js`;
user guides are canonical in `apps/site/docs/` and are imported directly.

Current frontend pins and their rationale:

- `tailwindcss` is pinned to **3.4.x** on purpose. Tailwind v4 changes the
  config/CSS-import model and renames utilities we use (e.g. `shadow-sm`);
  migrate only with a visual pass over the dashboard.
- `vite` 8 and `@vitejs/plugin-react` 6 require Node `^20.19 || >=22.12`.
- `react`/`react-dom` 19 and `react-router-dom` 7 are drop-in upgrades for
  our usage (`createRoot`, `<BrowserRouter>`, hooks only — no removed APIs).

Commit each project's `package.json` and `package-lock.json` together. Never
commit `dashboard/dist/` or `apps/site/dist/`; release automation rebuilds both.
