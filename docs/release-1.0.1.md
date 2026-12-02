# Nimbus 1.0.1 Patch Release Guide

Nimbus `1.0.1` preserves the 1.0 API and database contracts while hardening the
stable 1.x line. It focuses on safe Terraform imports, reliable
container-backed Kubernetes resources, complete dashboard deletion, accurate
runtime diagnostics, and repeatable publication gates. Its operational
defaults now use gateway port `1704`, require dashboard authentication in the
official image whenever that UI is enabled, expose provider tools through an
automatic loopback SDK proxy on port `1705`, and serve the embedded dashboard
by default from the flagship image.

## What changed

- **Safe Terraform imports:** `/api/v1/terraform/validate` and the dashboard
  classify every module-aware state address before mutation. Unknown provider
  types such as `github_repository` are reported and skipped without rendering
  a blank page. Import results include an attribute-free diagnostic log; server
  logs record counts and addresses, never state values.
- **Working local Kubernetes children:** EKS, AKS, and GKE share a privileged
  child-only K3s runtime pinned to `rancher/k3s:v1.34.1-k3s1`. Nimbus waits for
  the in-container `/readyz` healthcheck and removes failed children before
  returning a simulated fallback.
- **Complete resource cleanup:** dashboard single and select-all deletion now
  invokes provider lifecycle cleanup. Dependent state is removed and EKS, RDS,
  AKS, Azure Functions, Cloud SQL, and GKE Docker children are stopped and
  removed before their registry entries disappear.
- **Accurate storage diagnostics:** the startup banner reports the active
  PostgreSQL dialect when Compose auto-detection selected PostgreSQL.
- **Security-maintained build:** release source builds are pinned to Go
  `1.25.14`; Docker lifecycle code uses the supported versioned Moby client/API
  modules, and security-reviewed gRPC, OpenTelemetry, SAML, and `x/*`
  dependencies replace vulnerable lines. Runtime Alpine packages are upgraded
  during builds and the site uses unprivileged NGINX `1.30.4-alpine3.24`. No
  provider API changed.
- **Release safety:** current version surfaces are synchronized and the public
  repository now has CI, dependency/security automation, contribution assets,
  and a manual protected signed-image release workflow.
- **Canonical gateway endpoint:** the server, image, Compose, Kubernetes,
  Helm, operator, OpenAPI, tests, and published examples now default to port
  `1704`. An explicit `PORT` or host-port mapping can still be used when an
  existing environment must temporarily retain another port.
- **Secure one-command container:** the image defaults `NIMBUS_AUTH=1` and
  supervises `nimbus proxy` on container port `1705`. Compose binds that SDK
  port to host loopback. A random process-only developer credential authorizes
  provider calls in `default` but is rejected by dashboard/admin API routes;
  SQS/Lambda-generated URLs advertise the proxy endpoint.
- **All-in-one dashboard delivery:** a backend-owned, immutable startup gate
  defaults the image, source, Compose, Helm, and raw Kubernetes manifest to the
  embedded dashboard. Recovery headless mode blocks dashboard/login/assets
  only; APIs, auth, proxy, test
  runner, migrations, and enterprise behavior remain active. Invalid explicit
  booleans stop startup, and the runtime smoke covers both modes.
- **Built-in module tests:** supplying `test` to the same image dispatches to
  the existing ephemeral runner instead of the persistent server. The runtime
  includes Go 1.27.1 and OpenTofu 1.12.6 (`tofu` plus a `terraform`
  compatibility alias), validates the mounted module directory, keeps state
  elsewhere, transparently opens only its loopback test instance, and emits
  JUnit/session evidence. The dashboard, when locally enabled, provides the
  command but no remote arbitrary-code endpoint.

See the [Terraform guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/terraform.md) for the validation/import response
shape and the [changelog](../CHANGELOG.md) for the complete patch record.

## Upgrade from 1.0.0

1. Back up the SQLite file or PostgreSQL database and export any license or
   deployment secrets.
2. Pull the immutable `nimbus/emulator:1.0.1` image (prefer the published
   digest), or build it from `apps/emulator/Dockerfile`.
3. Stop the `1.0.0` process. Start one `1.0.1` replica against the existing
   state and wait for `/api/v1/ready`.
4. Publish authenticated gateway port `1704`; for local provider clients also
   publish `127.0.0.1:1705:1705`. Set
   `NIMBUS_ADMIN_PASSWORD` before first boot or capture the generated password
   from the initial log.
5. Verify `/api/v1/health` reports `1.0.1`, `/` redirects to `/dashboard`, and
   run a representative provider read/write/delete flow through port `1705`.
   Then verify login and a dashboard deep link.
6. For PostgreSQL/HA, update remaining replicas only after the first replica
   is ready and request feeds are healthy.

No destructive migration is required. Do not run two release lines against
the same SQLite file. For PostgreSQL, use a controlled rolling upgrade and keep
the backup until application and deletion smoke checks pass.

## Local verification

Validate source versioning and both Compose modes:

```bash
scripts/release/verify-version.sh 1.0.1

cd apps/emulator
docker compose up --build
curl -fsS http://localhost:1704/api/v1/health
curl -fsS http://127.0.0.1:1705/api/v1/health

# Repository Compose explicitly enables the complete local dashboard.
test "$(curl -s -o /dev/null -w '%{http_code}' \
  http://localhost:1704/dashboard)" = 200

# Dashboard/admin API is protected; provider traffic is transparent on 1705.
test "$(curl -s -o /dev/null -w '%{http_code}' \
  http://localhost:1704/api/v1/resources)" = 401
aws configure set aws_access_key_id nimbus --profile nimbus
aws configure set aws_secret_access_key nimbus --profile nimbus
aws configure set region us-east-1 --profile nimbus
aws --profile nimbus --endpoint-url http://127.0.0.1:1705 \
  s3 mb s3://nimbus-release-smoke
aws --profile nimbus --endpoint-url http://127.0.0.1:1705 s3 ls

docker compose down
docker compose --profile postgres up --build
curl -fsS http://localhost:1704/api/v1/ready
```

An older ignored `apps/emulator/.env` may explicitly contain
`NIMBUS_AUTH=0`; change or remove that override and recreate the container
before evaluating the authenticated default.

Source builds require Go `1.25.14+`. Docker-based gates use the exact release
toolchain even when the host does not have Go installed.

Validate source and frontends from the repository root:

```bash
docker build --target test -t nimbus/emulator:1.0.1-test apps/emulator
docker build -t nimbus/emulator:1.0.1 apps/emulator
apps/emulator/scripts/verify-test-runner.sh nimbus/emulator:1.0.1
apps/emulator/scripts/verify-terratest-example.sh nimbus/emulator:1.0.1
docker build -t nimbus/site:1.0.1 apps/site
docker build -t nimbus/operator:1.0.1 deploy/operator

npm --prefix apps/emulator/dashboard test
npm --prefix apps/emulator/dashboard run build
npm --prefix apps/site test
npm --prefix apps/site run build

# Run verify-runtime-smoke.sh once against the default dashboard, then restart
# with NIMBUS_DASHBOARD_ENABLED=0 and set this assertion switch:
NIMBUS_SMOKE_DASHBOARD_ENABLED=0 \
NIMBUS_SMOKE_ADMIN_PASSWORD="$NIMBUS_ADMIN_PASSWORD" \
  apps/emulator/scripts/verify-runtime-smoke.sh

cd apps/emulator
go install golang.org/x/vuln/cmd/govulncheck@v1.7.0
govulncheck ./...
```

For the feature-by-feature enterprise walkthrough, including SSO, SCIM,
workspaces, chaos, pods, governance, fidelity, HA, and air-gap packaging, use
[Local Enterprise Testing](local-enterprise-testing.md).

## Historical verification evidence — 2026-09-04

The local source release gate is complete:

- every Go package, 77-service conformance (300 passed operations, zero
  failures, five Docker-only skips), vet/build, and focused race checks pass;
- dashboard tests report 22 passed plus one intentional live-only skip; all
  12 public-site subtests and both production builds pass;
- the final image exposes the pinned Go/OpenTofu toolchain and runs the real
  Terratest S3 example through `nimbus test`, including provider refresh,
  apply, assertion, evidence capture, and destroy;
- authenticated packaged-runtime smoke passes on SQLite and PostgreSQL,
  including mixed supported/unsupported Terraform import and complete cleanup;
- the image-default dashboard deep-link contract and explicit recovery-headless
  route contract pass independently without changing backend assertions;
- real Docker regressions pass K3s readiness plus persistent EKS/RDS/AKS/Cloud
  SQL/GKE deletion without leaving child containers;
- two PostgreSQL replicas pass shared-state/feeds/clocks/chaos and 5,000
  requests at 815.0 requests/second with 240.7 ms p95;
- an existing PostgreSQL `1.0.0` deployment with three resources upgrades to
  `1.0.1`, rolls back to `1.0.0`, and returns to `1.0.1` without state loss;
- arm64 and amd64 emulator/site images build as non-root and Trivy reports zero
  fixed HIGH/CRITICAL findings; `govulncheck`, npm audits, and Gitleaks are
  clean.

This evidence validates source readiness. It does not claim a Docker Hub push,
signature, public tag, marketplace approval, or production customer signing.

The subsequent source-boundary and packaging-gate review is recorded in
[Repository stabilization](repository-stabilization.md). That record likewise
does not authorize publication; a specific immutable candidate must still pass
the protected release workflow before external use.

## Rollback

Stop all `1.0.1` replicas, restore the pre-upgrade database snapshot, and
restart the exact `1.0.0` image digest. Although the patch does not intentionally
add a destructive migration, snapshot restoration is the supported way to
guarantee the prior state. Stop and remove K3s/database/function child
containers created only for the failed validation run before restarting.

## Publication boundary

The repository workflow validates release candidates without publishing by
default. Docker Hub pushes, keyless signatures, source tags, and GitHub release
creation occur only after `publish=true` and approval of the protected
`dockerhub-production` environment. Marketplace approval, customer signing,
billing, and staffed support are separate external operations.
