# Local Enterprise Feature Testing

This guide maps the enterprise roadmap to tests you can run without real AWS,
Azure, or GCP accounts. It covers Nimbus `1.0.1`. The implementation ledger is
[Enterprise implementation status](enterprise-implementation-status.md); the
roadmap remains the product-intent document.

## What is locally testable

| Roadmap area | Delivered source behavior | Best local proof | External limit |
|--------------|---------------------------|------------------|----------------|
| Testing and CI | Terratest helper, `nimbus test`, schema-only/review-gated generator, Terragrunt plan/validate adapter, customer conformance packs, previews, JUnit/SARIF/evidence, fuzzing, 32-way forced-kill gate, chaos and deterministic clock | Clean test image, Marketplace/UI runner, focused adapters, conformance, fuzz corpus, release-hardening workflow | Registry/module/provider downloads need internet; publishing the helper independently remains release work |
| Identity and governance | Password/OIDC/SAML/SCIM, RBAC, tokens, mappings, quotas, locks, metering, retention, SIEM, support bundle | Mock-IdP Go tests plus authenticated local runtime | A real corporate IdP and production SIEM require those systems |
| Team collaboration | Isolated workspaces, members/service permissions, versioned pods, locks | Dashboard, CLI/package tests, runtime smoke | Cross-machine sharing needs a reachable Nimbus deployment |
| Platform and scale | PostgreSQL HA, Helm, operator/CRDs, regions/partitions, air-gap assets, amd64/arm64 | Disposable two-replica Compose gate, Helm render, operator tests | A production cluster and formally disconnected customer environment are external acceptance |
| Fidelity and coverage | 77 supported service subsets, capture/cassettes/replay/diffs, reviewed fixtures, official-CLI inventory collectors, push/pull replication, customer packs, scheduled drift replay engine | Conformance, collector fixtures, cassette replay, runtime smoke | Full provider parity is ongoing; creating new real-cloud cassettes requires reviewed credentials and human sanitization approval |
| Observability and cost | Readiness, Prometheus, OTLP export, analytics, static cost, usage/chargeback, strictly opt-in anonymized product telemetry | Metrics/API/UI, local telemetry receiver test, runtime smoke, load test | OTLP/product delivery end-to-end needs a local collector |
| Extensibility | Plugin SDK/manager, durable signed webhooks, OpenAPI mocks, Firestore/KMS gRPC | Focused local gRPC/HTTP tests; live mock API | A live plugin process or webhook receiver must be supplied by the tester |
| Commercial packaging | Signed licenses, enforcement modes, bundle verification, SBOM/provenance contracts, offline Compose/Helm | Licensing/distribution tests and Community enforcement checks | Valid commercial licenses, vendor signing keys, listings, billing, private offers, and SLAs are external |

Almost all implementation logic is therefore testable locally. The notable
exceptions are third-party identity/cloud integrations, customer acceptance,
and commercial publication—not hidden emulator code paths.

## Prerequisites

The reproducible path needs:

- Docker with Compose v2;
- `curl`, `jq`, and `tar` for the packaged-runtime smoke;
- Go 1.27.2 for focused package, HA-load, and CLI tests;
- Node 20.19+ or 22.12+ only when building frontends outside Docker; and
- optionally Helm 3.17+ and `kind`/`k3d` for Kubernetes testing.

Use disposable Nimbus state for smoke, HA, load, migration, and destructive
workspace tests. The commands below use explicit test-only names. Do not point
them at a shared or production database.

## 1. Run the complete source gate

The Docker test target is the simplest supported all-in-one backend and
embedded-dashboard check; it also avoids depending on the host Go/Node
versions:

```bash
cd apps/emulator
docker build --target test -t nimbus:test .
```

It builds the dashboard, server, and CLI, then runs every emulator Go package
including the 77-service conformance suite. The independently built operator
is covered by the root `make test-operator` target. PostgreSQL-only tests are
opt-in and are covered separately below.

Build and test the independent public site from the repository root:

```bash
docker build -t nimbus/site:test apps/site
docker build -t nimbus/operator:test deploy/operator
```

Check the static deployment contracts:

```bash
docker compose -f apps/emulator/compose.yaml --profile postgres config --quiet
docker compose -f apps/emulator/tests/compose/ha.yaml config --quiet
docker compose -f apps/site/compose.yaml config --quiet
test -s apps/emulator/api/openapi.yaml
```

The completed 2026-09-13 local gate passed the full Dockerized Go suite and
77-service conformance matrix; dashboard tests (52 passed, one intentional
live-only skip) and its 87-module build; all 16 site tests and its 87-module
build; operator test/vet/build; Compose, Helm, raw-manifest, layout, docs, and
version checks; and final emulator/site/operator image builds. The final
emulator image also passed its bundled test-runner and authenticated runtime
smokes; its checked-in DynamoDB conformance pack passed 4/4 steps through the
automatic authenticated proxy with JSON/JUnit evidence. These results validate
source artifacts only; they do not publish a tag or substitute for a real
customer/cloud acceptance run.

## 2. Start an authenticated local deployment

The base Compose file forwards these common opt-in settings to Nimbus. The
values below are deliberately local-only:

```bash
cd apps/emulator
export NIMBUS_AUTH=1
export NIMBUS_DASHBOARD_ENABLED=1
export NIMBUS_ADMIN_PASSWORD='nimbus-local-only-change-me'
export NIMBUS_SCIM_TOKEN='nimbus-local-scim-change-me'
export NIMBUS_LOCAL_WEBHOOK_SECRET='nimbus-local-webhook-change-me'
export NIMBUS_SIEM_ALLOW_HTTP=1
export NIMBUS_REPLICATION_ALLOW_PRIVATE=1
docker compose --profile postgres up --build -d
curl --retry 20 --retry-connrefused -fsS \
  http://127.0.0.1:1704/api/v1/ready
```

Open `http://127.0.0.1:1704/dashboard` and sign in as `admin` with the local
password above. PostgreSQL is selected automatically by the health-gated
profile. Omit `--profile postgres` to exercise persistent SQLite instead.

The Compose pass-through was live-verified on 2026-08-31 with an authenticated
SQLite deployment: readiness, admin password login, and SCIM discovery all
accepted the exported local values.

Run the independent public site at `http://127.0.0.1:8082`:

```bash
cd ../site
docker compose up --build -d
curl -fsS http://127.0.0.1:8082/healthz
```

On both applications, open the globe button next to the theme control and
select each of the nine languages. Verify that the landing page or dashboard
shell changes immediately, the menu reports one checked language, Escape and
an outside click close it, and a reload keeps the selection. Open a second tab
on the same origin to verify storage-event synchronization. In the dashboard,
also verify localized login, Resources deletion dialogs, Topology help, and
core Settings controls; technical resource names and API error messages must
remain unchanged.

`docker compose down` stops either project without deleting its named volume.
Only use `docker compose down -v` when that state was created solely for a
disposable test.

## 3. Run the broad live-runtime test

Against the authenticated app deployment above:

```bash
cd apps/emulator
NIMBUS_SMOKE_ENDPOINT=http://127.0.0.1:1704 \
NIMBUS_SMOKE_ADMIN_PASSWORD="$NIMBUS_ADMIN_PASSWORD" \
NIMBUS_SMOKE_WORKSPACE=local-enterprise-smoke \
NIMBUS_SMOKE_DASHBOARD_ENABLED=1 \
  scripts/verify-runtime-smoke.sh
```

The named workspace must be disposable. The script creates and removes it,
then proves:

- exact version, health/readiness, 77 enabled services, dashboard deep links,
  metrics, and synchronized OpenAPI delivery;
- password login, workspace creation, scoped token creation/revocation, native
  AWS SigV4 preservation, region/partition selection, and service discovery;
- sessions, request analytics, evidence archives, resource selection/bulk
  deletion, and workspace purge;
- sanitized fidelity capture, isolated replay/diff, inventory replication,
  ownership/prune, and secret redaction; and
- quota admission/compensation, advisory locks, metering/chargeback, retention,
  signed SIEM delivery, and redacted support bundles.

Run it once with SQLite and once with the PostgreSQL profile for the strongest
single-machine functional proof.

The published image and local stack both default to the dashboard. To test the
recovery path, restart with `NIMBUS_DASHBOARD_ENABLED=0` and set
`NIMBUS_SMOKE_DASHBOARD_ENABLED=0`. Both modes run the same backend assertions.
See [Feature Delivery and Dashboard Recovery](feature-delivery.md).

## 4. Focused automated matrix

With Go 1.27.2 available, these commands isolate each roadmap group:

| Area | Command from `apps/emulator/` |
|------|----------------------|
| Terratest, CLI lifecycle, previews, generator/adapters/evidence | `go test ./terratest ./cmd/nimbus ./internal/testgen ./internal/terragruntadapter ./internal/conformancepack` |
| All service protocols and conformance | `go test ./internal/aws ./internal/azure ./internal/gcp ./tests/conformance/...` |
| Identity, OIDC/SAML mock IdPs, SCIM, RBAC | `go test ./internal/auth ./internal/app` |
| Workspaces, pods, chaos, clocks/scenarios | `go test ./internal/workspaces ./internal/pods ./internal/chaos` |
| Governance, cost, usage, SIEM, support | `go test ./internal/governance ./internal/cost` |
| Capture, replay, collectors, replication and drift CLI | `go test ./internal/fidelity ./internal/sanitize ./internal/inventorycollect ./cmd/nimbus` |
| Metrics, product telemetry, cluster notifications, load harness | `go test ./internal/observability ./internal/producttelemetry ./internal/cluster ./tests/performance` |
| Maintained provider fuzz seeds | `go test ./tests/fuzz -run FuzzProviderProtocol -count=1` |
| Combined 32-way kill/reaper gate (opt-in) | `NIMBUS_RELEASE_HARDENING=1 go test ./tests/releasehardening -run TestThirtyTwoWayForcedKillAndReap -count=1 -v -timeout=15m` |
| Plugin SDK, plugin manager, webhooks, mocks | `go test ./sdk/plugin/v1 ./internal/plugins ./internal/events ./internal/mockapi` |
| Licensing and signed bundles | `go test ./internal/licensing ./internal/distribution` |
| Kubernetes operator | `cd ../../deploy/operator && go test ./...` |
| Terraform import/export | `go test ./internal/terraform` |

To exercise persistent Docker-child lifecycle and prove both single and bulk
Dashboard deletion remove EKS, RDS, AKS, Cloud SQL, and GKE containers, expose
a Docker socket and run the opt-in regression (Function App row cleanup is
covered in the regular simulated-mode test):

```bash
NIMBUS_DOCKER_INTEGRATION=1 go test ./internal/app \
  -run TestAdminDeletionRemovesPersistentDockerContainers -count=1 -v
```

The default (Docker-independent) app suite also verifies that dashboard bulk
deletion clears nested provider state for S3, Azure Blob, GCS, Pub/Sub, and
Firestore:

```bash
go test ./internal/app \
  -run TestAdminBulkDeletionCleansProviderOwnedState -count=1 -v
```

If the host Go version is older, replace `go test` with the Dockerized release
toolchain wrapper. For example:

```bash
scripts/go-test-docker.sh ./internal/auth ./internal/app
scripts/go-test-docker.sh ./sdk/plugin/v1 ./internal/plugins ./internal/events ./internal/mockapi
```

The wrapper runs as the host UID/GID and mounts the source read/write because
Go may update generated test artifacts such as the conformance report; inspect
`git status` after a run. It keeps module/build caches under
`${NIMBUS_GO_TEST_CACHE:-$TMPDIR/nimbus-go-test-cache-UID}` and forwards the
documented load/PostgreSQL test variables.

The identity tests start local mock OIDC and SAML identity providers and
generated signing keys. The event tests start a local receiver and verify HMAC,
retry, redelivery, persistence, and isolation. Plugin tests start a local gRPC
plugin and exercise custom-provider routing, secret-header stripping, manifest
pinning, and failure policy. These are real protocol tests without external
accounts.

## 5. Dashboard walkthrough

After starting the authenticated deployment, exercise these pages:

| Page | Local check |
|------|-------------|
| `/dashboard/resources` | Quick-create resources, select individual rows, select all visible resources, bulk-delete, and inspect per-item results |
| `/dashboard/topology` | Create linked resources; verify non-overlapping dependency groups, source→target labels, incoming/outgoing details, pointer drag, keyboard movement, per-card reset, and Auto layout |
| `/dashboard/services` | Confirm all 77 services are listed with the corresponding full-color AWS/Azure/GCP service mark (and no external asset requests), then toggle a disposable service |
| `/dashboard/requests` | Send provider traffic and inspect the durable/live request stream |
| `/dashboard/observability` | Inspect volume, errors, latency, provider/service, operation, and status breakdowns |
| `/dashboard/sessions` | Create or run a test session, finish it, and download evidence |
| `/dashboard/cost` | Create priced resources and export/check the offline estimate |
| `/dashboard/terraform` | Import a disposable tfstate and export the resulting state |
| `/dashboard/marketplace` | Search live/signed publishers or paste an acknowledged public Registry link, select a pinned version/engine, run plan-only validation, inspect the immutable digest and compatibility/cost/log evidence, then reopen it from history |
| `/dashboard/chaos` | Add a 100% random error rule, then create/reset/repeat an ordered call-count scenario and verify exact healthy→fault→healed transitions; freeze/advance/reset time |
| `/dashboard/workspaces` | Create two workspaces with the same resource name, change members/services, and prove isolation |
| `/dashboard/governance` | Set a quota, trigger 429, create/release a lock, inspect usage/retention, download support evidence |
| `/dashboard/fidelity` | Capture an emulator mutation, stop, replay, inspect the diff, and promote a reviewed perfect fixture |
| `/dashboard/settings` | Inspect license state, tokens, OIDC/SAML/SCIM capabilities, group mappings, and read-only product-telemetry disabled/data-policy/payload-preview state |

The language selector is present on the login page and authenticated header.
For each locale, repeat one Resources quick-create/delete action and inspect a
Topology card to verify translated feedback and accessibility labels without
altering the underlying provider identifiers.

All dashboard selectors use the same dropdown behavior. Exercise the workspace
selector, Resources service filter, Quick Create service selector, Services
region selector, and one Settings selector: verify the current choice has a
checkmark, grouped options retain their headings, outside click and `Escape`
close the popup, `Arrow Up`/`Arrow Down` wrap, `Home`/`End` reach the boundaries,
and `Tab` continues to the adjacent control. On a short viewport, confirm the
long Quick Create menu scrolls and opens above its trigger when necessary
without being clipped by a card.

State pods are currently CLI/API managed rather than a dedicated dashboard
page. Use `nimbus pod save|list|load|push|pull` as documented in
[Nimbus for Teams](https://github.com/nimbus-all-cloud/site/blob/main/docs/teams.md).

## 6. Terraform module marketplace

Run the deterministic backend and dashboard regressions first:

```bash
cd apps/emulator
scripts/go-test-docker.sh ./internal/marketplace ./internal/app
npm --prefix dashboard test
```

With the authenticated Compose deployment from section 2 running, open
`http://127.0.0.1:1704/dashboard/marketplace` and verify:

1. The all-provider catalog contains only `aws-ia`, `Azure`,
   `GoogleCloudPlatform`, and `terraform-google-modules` namespaces; a
   Registry-verified third-party partner never appears.
2. Provider filtering, search, module selection, and exact-version selection
   refresh the detail panel without leaving the dashboard.
3. Confirm **Execution engine** lists the bundled OpenTofu and bundled
   HashiCorp Terraform products with their exact versions, Terraform being the
   default. An operator-overridden
   CLI must identify itself as Terraform to be used;
   the image's `terraform -> tofu` compatibility
   symlink must not enable it.
4. Select `aws-ia/label/aws` version `0.0.6`. It has no required inputs and is
   a compact happy-path check of the live runner.
5. **Validate with OpenTofu** runs Registry preflight, workspace, init,
   validate, plan, and plan-analysis stages. It can take several minutes on
   the first run while provider plugins download; the Compose data volume
   caches those plugins for later runs. Confirm the JSON report records
   `execution_engine: opentofu` and the detected version.
6. Optionally override the bundled Terraform: mount a verified Linux HashiCorp
   Terraform binary as described
   in the public guide, set `NIMBUS_HASHICORP_TERRAFORM_BIN`, recreate the
   container, and repeat with **HashiCorp Terraform**. The report must identify
   `terraform` and its real version. Sending `engine: terragrunt` directly to
   the API must return 400 without invoking a process.
7. Select `aws-ia/mwaa/aws` version `0.0.8` separately to inspect a mixed
   supported/unsupported Registry preflight and a non-zero mapped-resource
   estimate before deciding whether to plan it.
8. The result exposes planned actions, supported/unsupported/local resource
   rows, a clearly labeled simplified USD/month prediction, safe logs, and a
   downloadable JSON report. It must never add planned rows to Resources or
   expose an apply action.
9. Enter an unknown optional key to confirm validation fails before the selected engine.
   Stale-catalog fallback is deterministic in the Registry-client unit test;
   it can also be observed manually by making Registry unavailable after the
   15-minute in-memory cache expires.
10. Paste a public module-page URL such as
   `https://registry.terraform.io/modules/terraform-aws-modules/vpc/aws/latest`.
   Verify Nimbus resolves it to an exact-version URL, labels it as custom,
   shows Registry partner status separately from Nimbus curation, and leaves
   the official catalog unchanged. Do not execute this example solely for the
   smoke test unless you have independently reviewed and trust its source.
11. To exercise custom execution, paste an exact or `latest` Registry URL for a
   disposable AWS/Azure/GCP module you control. Confirm the validate button is
   disabled until **I own or trust this module** is selected, the acknowledgement
   resets after changing versions, and the final report retains the untrusted
   publisher warnings. The backend test separately proves a forged host and a
   missing acknowledgement are rejected before the runner starts.
12. After a run, confirm the report contains `module_digest` beginning with
   `sha256:` and `digest_algorithm: sha256-tree-v1`. Reload the page, select
   the module again, and reopen the persisted row under validation history.
   The engine/version, score, planned count, cost, and digest must match while
   no module input values appear in the history response.
13. Exercise a private/offline catalog using the keygen/sign/verify workflow
   in the public guide and `compose.catalog.yaml`. Modify one byte in a mounted
   module after signing and confirm Nimbus fails startup. Restore it, start in
   `offline` mode, and confirm only signed entries appear and pasted public
   Registry links are rejected without a network fallback.

The Registry/API tests use fake upstreams and fake OpenTofu/Terraform
executables, so they are deterministic. They cover engine allowlisting,
identity/version probes, compatibility-symlink rejection, URL
scheme/host/path/provider rejection, latest/exact parsing, canonical identity,
and the required custom-module acknowledgement without trusting third-party
code. The browser exercise is
intentionally live and proves the external Registry plus packaged image. See the public
[Terraform Module Marketplace guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/module-marketplace.md)
for API examples, publisher policy, pricing assumptions, and safety limits.

The packaged dual-engine reference run on 2026-09-11 used the optional Compose
mount boundary with a checksum-verified Terraform 1.16.2 Linux/ARM64 binary.
`aws-ia/label/aws` `0.0.6` passed all six stages in 28.2 seconds, and the report
recorded `execution_engine=terraform` plus `execution_engine_version=1.16.2`.
This is validation evidence, not redistribution or endorsement of that CLI or
module.

The deterministic signed-catalog/digest/history gate does not require the
public Registry:

```bash
scripts/go-test-docker.sh ./internal/marketplace \
  -run 'Test(ModuleSourceDigest|ValidationHistory|SignedOfflineCatalog|SignedCatalogRejects)' \
  -count=1 -v
```

See [Terraform Module Marketplace](https://github.com/nimbus-all-cloud/site/blob/main/docs/module-marketplace.md)
for the self-contained catalog payload and safe key-file commands.

## 7. Identity and directory testing

Password login, token lifecycle, and group-mapping controls are available in
the dashboard. Verify the live SCIM discovery boundary using the value exported
before Compose startup:

```bash
curl -fsS \
  -H "Authorization: Bearer $NIMBUS_SCIM_TOKEN" \
  http://127.0.0.1:1704/api/v1/scim/v2/ServiceProviderConfig | jq
```

Run `go test ./internal/auth` for a fully local OIDC/SAML/SCIM lifecycle using
mock IdPs. To test browser federation end to end, point the forwarded
`NIMBUS_OIDC_*` or URL-based `NIMBUS_SAML_*` variables at a disposable
Keycloak, Dex, or corporate test tenant and restart Compose. File-based SAML
keys/metadata require adding read-only mounts to your local Compose override.

Generate and validate the provider-specific configuration boundary without
including a client secret:

```bash
nimbus identity kit keycloak \
  --issuer http://127.0.0.1:8080/realms/nimbus \
  --client-id nimbus \
  --base-url http://127.0.0.1:1704 \
  --check-discovery --output /tmp/nimbus-keycloak.env

scripts/go-test-docker.sh ./internal/idpkit ./internal/auth
```

Use `okta` or `entra` with their tenant-specific HTTPS issuer for a real test
tenant. The kit validates exact discovery metadata and emits the callback and
checklist; it cannot validate tenant assignment, consent, conditional access,
or group policy, so retain the browser login/deprovisioning acceptance step.

## 8. Extensibility testing

The fastest complete extension gate is:

```bash
go test ./sdk/plugin/v1 ./internal/plugins ./internal/events ./internal/mockapi
```

For hands-on HTTP testing, follow [Events and Webhooks](https://github.com/nimbus-all-cloud/site/blob/main/docs/events-webhooks.md) and
[OpenAPI-generated Mocks](https://github.com/nimbus-all-cloud/site/blob/main/docs/openapi-mocks.md). With authentication enabled, add
the login session or bearer token and `X-Nimbus-Workspace` header to each
management request. The plugin guide contains a runnable loopback gRPC service;
set `insecure:true` only for that loopback/Unix-socket local workflow. Remote
plugin endpoints remain TLS-only.

## 9. Two-replica HA and load testing

The dedicated Compose file is intentionally disposable and uses PostgreSQL on
a tmpfs volume. It waits for replica A to finish fresh-schema migration before
starting replica B, matching the supported rolling-upgrade contract:

```bash
cd apps/emulator
docker compose -f tests/compose/ha.yaml up --build -d
curl --retry 20 --retry-connrefused -fsS http://127.0.0.1:18088/api/v1/ready
curl --retry 20 --retry-connrefused -fsS http://127.0.0.1:18089/api/v1/ready
scripts/verify-ha.sh http://127.0.0.1:18088 http://127.0.0.1:18089
scripts/verify-load.sh http://127.0.0.1:18088,http://127.0.0.1:18089 5000 64 750
docker compose -f tests/compose/ha.yaml down
```

The HA script verifies shared request streaming, resource visibility, metrics,
notification-driven chaos invalidation, deterministic clock propagation, and
cross-replica cleanup. The load gate asserts readiness before/after, zero
request failures, and the supplied p95 ceiling.

This exact disposable topology was verified on 2026-08-31. The HA smoke
passed, and the 5,000-request/64-concurrency load run completed with zero
failures at about 794 requests/second, p50 38.7 ms, p95 241.8 ms, and p99
298.4 ms against the 750 ms p95 ceiling.

When the host Go version is too old, run the load test through the wrapper;
`host.docker.internal` reaches the published replica ports from its container:

```bash
NIMBUS_LOAD_ENDPOINTS=http://host.docker.internal:18088,http://host.docker.internal:18089 \
NIMBUS_LOAD_REQUESTS=5000 \
NIMBUS_LOAD_CONCURRENCY=64 \
NIMBUS_LOAD_MAX_P95_MS=750 \
  scripts/go-test-docker.sh ./tests/performance \
    -run TestProviderLoadAndReadinessRecovery -v -count=1
```

## 10. Helm, operator, and air-gap testing

Without a cluster:

```bash
cd apps/emulator
helm lint ../../deploy/helm/nimbus
helm template nimbus ../../deploy/helm/nimbus \
  --set operator.enabled=true >/tmp/nimbus-operator-render.yaml
go test ./internal/distribution ./internal/licensing
cd ../../deploy/operator && go test ./...
```

For a full local Kubernetes pass, create a disposable `kind`/`k3d` cluster,
load the locally built image, install the chart with `operator.enabled=true`,
and apply `../../deploy/operator/manifests/examples.yaml`. See
[Kubernetes Operator](https://github.com/nimbus-all-cloud/site/blob/main/docs/kubernetes-operator.md).

Bundle create/verify tests use ephemeral signing and license keys entirely
locally. Building a customer-style air-gap archive requires a vendor-valid
license, prebuilt emulator/site images, and a separate distribution signing
key; see [Signed air-gap installation](https://github.com/nimbus-all-cloud/site/blob/main/docs/airgap.md). A positive commercial
runtime entitlement cannot be manufactured from the public repository because
the vendor license private key is intentionally absent.

## 11. Ordered scenarios and product-telemetry privacy

Run the deterministic state-transition and strict opt-in gates:

```bash
cd apps/emulator
scripts/go-test-docker.sh ./internal/chaos ./internal/producttelemetry ./internal/app
npm --prefix dashboard test
```

In **Chaos**, create a non-repeating S3 scenario with two pass-through calls,
one 503 call, then two pass-through calls. Issue five matching calls through
port `1705`; the statuses must be success, success, 503, success, success and
the UI must show **Completed · healed**. Reset and repeat it. Then enable
`repeat` and verify call six starts phase one again. Scenario progress is
durable and atomically consumed across PostgreSQL replicas.

With the normal Compose defaults, verify telemetry is off and empty:

```bash
curl -fsS -b /path/to/admin-cookie.jar \
  -H 'X-Nimbus-Workspace: default' \
  http://127.0.0.1:1704/api/v1/telemetry | jq \
  '.enabled == false and .destination == null and
   (.current_preview.provider_requests | length) == 0'
```

The Settings card shows the same state and exact payload preview. The unit
test starts a loopback receiver, explicitly enables telemetry, records built-in
and custom traffic/features, verifies that paths/users/workspaces/credentials
are absent, and proves counters clear only after a successful 2xx delivery.
Invalid booleans, missing endpoints, redirects, non-loopback HTTP, and invalid
intervals fail closed. Do not point a local test at a production collector.

## 12. Fuzzing and the combined forced-kill gate

Every normal source gate replays the six maintained AWS JSON/Query/REST-XML,
Azure ARM, GCP REST, and malformed-input seeds once:

```bash
scripts/go-test-docker.sh ./tests/fuzz -run FuzzProviderProtocol -count=1
```

Run an actual local mutation campaign for 30 seconds:

```bash
scripts/go-test-docker.sh ./tests/fuzz -run '^$' \
  -fuzz '^FuzzProviderProtocol$' -fuzztime=30s
```

The harness bounds method/path/header/body/reply sizes, sends mutations through
the real app/router/parsers/store at AWS, Azure, and GCP provider boundaries,
and checks that every accepted request gets a valid bounded HTTP response and
leaves readiness intact. Authentication is explicitly disabled inside the
harness so mutations reach those parsers without exposing control-plane
routes. The weekly workflow runs five minutes by default and uploads a
minimized crash corpus on failure.
Promote reviewed minimized cases into `tests/fuzz/testdata/provider-protocol/`;
never add credentials or customer payloads.

The original combined concurrency/crash-cleanup target is now opt-in and
weekly because it starts 32 emulator processes:

```bash
NIMBUS_RELEASE_HARDENING=1 \
  scripts/go-test-docker.sh ./tests/releasehardening \
    -run TestThirtyTwoWayForcedKillAndReap -count=1 -v -timeout=15m
```

It waits for all 32 isolated children, force-kills eight parents, verifies the
remaining 24 exit cleanly, stops only the validated orphan children, invokes
the public `nimbus reap`, and requires exactly eight leaked workdirs to be
removed with nothing remaining. Run it on a disposable machine with enough
file descriptors and memory. The 2026-09-12 gate completed in 2.55 seconds; a
separate 10-second mutation run completed 5,699 executions and discovered
three additional interesting inputs without a crash.

## 13. Generator, Terragrunt, and customer packs

Run their deterministic safe-boundary tests:

```bash
scripts/go-test-docker.sh \
  ./internal/testgen ./internal/terragruntadapter ./internal/conformancepack ./cmd/nimbus
```

Then use the built image on a disposable module/stack:

```bash
# Generate only; inspect both files before opting into execution.
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" \
  nimbus/emulator:1.0.1 generate terratest --module /workspace

# Plan every Terragrunt unit through one ephemeral Nimbus.
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" \
  nimbus/emulator:1.0.1 terragrunt run --root /workspace --action plan
```

AI mode is not required for the gate. Terraform source inputs must be regular
files beneath the resolved module root; external source symlinks are refused
before an AI request. If testing AI, use a disposable local
mock endpoint that returns `nimbus-terratest-suggestions-v1`; inspect the
captured request and verify it contains only the extracted schema. Never use a
production module or secret values while evaluating a new model gateway.

Validate and run the checked-in customer-pack example against the automatic
SDK proxy:

```bash
bin/nimbus conformance validate \
  --pack examples/conformance/dynamodb-lifecycle.json
bin/nimbus conformance run \
  --pack examples/conformance/dynamodb-lifecycle.json \
  --endpoint http://127.0.0.1:1705 \
  --report /tmp/nimbus-conformance.json \
  --junit /tmp/nimbus-conformance.xml
jq '.passed == 4 and .failed == 0 and
    ([.variables[]] | all(. == "[REDACTED]"))' \
  /tmp/nimbus-conformance.json
```

The pack has no shell/command primitive, cannot leave the configured origin,
cannot target Nimbus control/UI routes, and cannot set Cookie,
`X-Nimbus-Token`, bearer authorization, or hop-by-hop headers. Redirects and
oversized expanded values are refused, while report variables remain
redacted. Its report and JUnit are suitable for a customer/module acceptance
artifact.

## 14. Inventory collectors and real-cloud drift engine

Provider response normalization is fully credential-free in tests:

```bash
scripts/go-test-docker.sh ./internal/inventorycollect ./cmd/nimbus \
  -run 'Test(Inventory|Drift)' -count=1 -v
```

For a reviewed non-production account, install and authenticate exactly one
official provider CLI, run `nimbus inventory collect aws|azure|gcp`, inspect
the generated identity-only inventory, then push it to a disposable replication
source. Collection caps stdout at 50 MiB and stderr at 64 KiB, accepts at most
10,000 resources, and rejects duplicate external IDs or unsafe identity
fields. Do not run all collectors merely to satisfy a source gate.

The drift CLI is also locally testable with any reviewed sanitized cassette:

```bash
bin/nimbus drift replay --cassette /path/to/reviewed-cassette.json \
  --endpoint http://127.0.0.1:1704 --token "$NIMBUS_TOKEN" \
  --workspace local-drift --report /tmp/drift.json --junit /tmp/drift.xml
```

The weekly workflow always tests the replay engine. It claims provider drift
coverage only for reviewed JSON files in `tests/drift/cassettes/`; with none,
its artifact explicitly says no calibration data. This keeps a green workflow
from being misrepresented as real-cloud parity. The drift command requires an
absolute HTTP(S) Nimbus endpoint without credentials, query, or fragment;
redirects are disabled so its bearer token cannot be forwarded elsewhere.

## 15. What genuinely remains

The prior post-1.0 engineering list is now substantially implemented, but the
following are not delivered claims:

- **Full provider parity and deeper data planes.** Nimbus exposes 77 supported
  subsets, not complete AWS/Azure/GCP APIs. Coverage remains service-by-service
  engineering work, and the drift corpus is empty until maintainers commit
  reviewed real-cloud cassettes.
- **Independent Terratest helper publication.** The in-repository helper and
  image-native runner work, but `nimbus/terratest` still imports Nimbus internal
  packages and has not been released as a separately versioned public Go
  module. The image runner is the supported external path meanwhile.
- **Stronger untrusted module isolation and fully reproducible providers.**
  Signed catalogs pin module trees, and live/custom module execution now runs
  inside a bubblewrap namespace sandbox over the non-root disposable directory
  (verified in the packaged image); it is still not a VM/microVM boundary —
  network egress is shared and CPU/memory are not capped. A reviewed
  provider mirror/lock is required to pin provider plugins; automated
  dual-engine comparison is not yet a product surface.
- **Real tenant/customer acceptance.** Okta/Entra/Keycloak kits, official-CLI
  collectors, customer packs, Kubernetes/air-gap paths, and drift tooling are
  implemented, but a specific tenant/account/cluster/customer contract must
  still pass its own external acceptance gate.
- **Optional remote feature evaluation.** The safe static dashboard gate is
  delivered. A future Flipt adapter remains optional and must never become an
  auth/correctness or offline-startup dependency.
- **Commercial operations.** Marketplace listings and approvals,
  billing/private offers, production customer/license/catalog/bundle signing,
  formal disconnected-environment acceptance, staffed support channels, and
  contractual SLAs require external systems, private keys, people, and signed
  agreements. They cannot be completed or truthfully proven by this source
  tree alone.

Everything else formerly listed in this section now has source, automated
tests, user documentation, and a local validation path. It should still be
called source-delivered—not publicly available—until the release workflow
publishes a signed image and its external acceptance checks pass.
