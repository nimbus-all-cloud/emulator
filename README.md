# Nimbus Emulator

[![CI](https://github.com/nimbus-all-cloud/emulator/actions/workflows/ci.yml/badge.svg)](https://github.com/nimbus-all-cloud/emulator/actions/workflows/ci.yml)
[![Security](https://github.com/nimbus-all-cloud/emulator/actions/workflows/security.yml/badge.svg)](https://github.com/nimbus-all-cloud/emulator/actions/workflows/security.yml)
[![Release](https://img.shields.io/github/v/release/nimbus-all-cloud/emulator)](https://github.com/nimbus-all-cloud/emulator/releases)
[![License: MIT](https://img.shields.io/github/license/nimbus-all-cloud/emulator)](LICENSE)

![Nimbus dashboard overview](docs/dashboard.png)

Nimbus is an all-in-one local AWS, Azure, and GCP emulator. This repository is
again the single source of truth for the gateway, operational dashboard,
public site, testing tools, Kubernetes delivery, and release packaging.

The target release is `1.2.1`, currently in **internal validation** with no
active beta enrollment. Signed multi-architecture emulator images and verified
CLI archives are published. Cohort activation remains gated by RR-5 through
RR-7. Use the immutable release instructions in
[the onboarding guide](docs/BETA-COHORT-ONBOARDING.md); the quickstart below
builds from a local source checkout.

The main emulator image (`ghcr.io/nimbus-all-cloud/emulator`) includes:

- 77 emulated services: 63 AWS, 7 Azure, and 7 GCP;
- the authenticated operational dashboard on port `1704`;
- an automatic provider SDK proxy on host-loopback port `1705`;
- the `nimbus` CLI and built-in Terraform/Terratest runner;
- an AWS/Azure/GCP Terraform module marketplace with a curated official
  catalog, signed private/offline catalogs, user-supplied Registry links,
  immutable source digests, validation history, automated plan-only
  compatibility validation, and cost prediction;
- plan-only Terragrunt orchestration, review-gated Terratest generation,
  customer conformance packs, official-cloud inventory normalization, and
  reviewed-cassette drift calibration;
- SQLite persistence by default and optional PostgreSQL;
- Terraform state validation/import/export, workspaces, snapshots, chaos,
  cost, observability, governance, fidelity, and identity features.

See the [full emulator overview and emulator comparison](docs/emulator-overview-and-comparison.md)
for architecture, operations, limitations, and a sourced comparison with
LocalStack, MiniStack, miniblue, and floci-gcp.

## Start locally from source

Use this quickstart only for local source-based validation from a repository
checkout:

```bash
cp .env.example .env
# Set NIMBUS_ADMIN_PASSWORD in .env.
docker compose up -d --build
# Or use shared PostgreSQL:
docker compose --profile postgres up -d
```

Open <http://localhost:1704/dashboard> and sign in as `admin`. If a password
was not set on a new database, find the generated one with
`docker compose logs emulator`. `NIMBUS_ADMIN_PASSWORD` only bootstraps an
empty auth database; on an existing database it is ignored and a warning is
logged. To change the admin password from the environment, set both
`NIMBUS_ADMIN_PASSWORD` and `NIMBUS_ADMIN_PASSWORD_RESET=1`, recreate the
container once, then remove the reset flag.

Nimbus starts all 77 registered services. Port `1704` is the authenticated
dashboard/control plane and direct provider gateway. Port `1705` is the
automatic, provider-only SDK proxy and is bound to host loopback by Compose.

Configure the AWS CLI once and use the proxy. Profiles live in
`~/.aws/credentials` (keys) and `~/.aws/config` (region, output). Set up the
`nimbus` profile interactively with `aws configure --profile nimbus`, or
non-interactively:

```bash
aws configure set aws_access_key_id nimbus --profile nimbus
aws configure set aws_secret_access_key nimbus --profile nimbus
aws configure set region us-east-1 --profile nimbus
aws --profile nimbus --endpoint-url http://127.0.0.1:1705 \
  s3 mb s3://nimbus
```

To update the profile later, re-run the same `aws configure set` command (or
`aws configure --profile nimbus` for an interactive prompt); each entry is
overwritten in place. Check the current values with
`aws configure list --profile nimbus`.

A `401` from `1704` means the provider client reached the protected control
plane. Point ordinary local SDK/CLI calls at `1705`. For remote or non-default
workspaces, create a scoped token in **Settings → API Tokens** and run
`nimbus proxy` near the client.

The image mounts `/app/data` for SQLite state and defaults to UID `10001`.
Mount `/var/run/docker.sock` when container-backed Lambda, Functions, Cloud
Run, RDS/Cloud SQL, EKS, AKS, or GKE runtimes are required; otherwise Nimbus
uses simulated fallbacks.

## Dashboard delivery

`dashboard/` is built with Vite and embedded into the Go server during the
Docker build. It is enabled by default. `NIMBUS_DASHBOARD_ENABLED=0` is an
emergency recovery/headless switch only; it does not bypass authentication or
turn off APIs.

Quick Create is authorized by the signed dashboard session and selected
workspace after login. No API token is required inside the dashboard; provider
SDKs and CLIs continue to use the automatic proxy or `X-Nimbus-Token`.

Use the globe button beside the light/dark control to choose English,
Português (Brasil), Deutsch, Español, 中文（简体）, 日本語, Français, 한국어, or
Русский. Nimbus selects a supported browser language on the first visit and
stores an explicit choice in local browser storage as `nimbus-language`; the
same preference is reused by the independently deployed public site when both
applications share an origin. Cloud service names, resource identifiers, API
errors, commands, and protocol payloads are intentionally not translated.

Every selection menu in the dashboard uses the same accessible React dropdown
as the language selector. Menus show the current choice with a checkmark,
support grouped and disabled options, close on outside click or `Escape`, and
support `Arrow Up`, `Arrow Down`, `Home`, `End`, and focus-safe `Tab`
navigation. Popups are rendered above clipped cards and repositioned within
the viewport, with identical light/dark styling across every dashboard page.

The **Services** grid uses the corresponding AWS, Azure, and Google Cloud SVG
marks sourced from DataDef instead of generic dots. All assets are included in
the emulator image, retain their original colors and aspect ratios, and never
load from a third-party host at runtime. Provider API variants without a
separate published mark use the closest official service or product-family
icon; unknown future services or failed assets safely fall back to a neutral
cloud glyph.
See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for attribution and the
applicable provider icon guidelines.

The **Topology** page arranges recorded resource relationships into stable,
non-overlapping dependency groups. Select a card to inspect incoming and
outgoing relationships. Drag cards with a mouse or touch, focus them and use
the arrow keys, double-click one card to reset it, or choose **Auto layout** to
restore the complete layered view. Dashed cards are independent resources for
which no relationship has been recorded.

An image rebuild does not alter the environment saved in an existing
container. If the root URL returns endpoint-status JSON, remove any
`NIMBUS_DASHBOARD_ENABLED=0` override and recreate the service:

```bash
NIMBUS_DASHBOARD_ENABLED=1 NIMBUS_AUTH=1 \
  docker compose up -d --build --force-recreate --no-deps emulator
```

This replaces only the service container; named state volumes remain intact.

## Runtime logging

Set `NIMBUS_LOG_LEVEL` to `DEBUG`, `INFO`, `WARN`, or `ERROR` (`INFO` is the
default), then recreate the container because logging configuration is an
immutable startup setting:

```bash
NIMBUS_LOG_LEVEL=DEBUG docker compose up -d --force-recreate --no-deps emulator
docker compose logs -f emulator
```

INFO reports normal lifecycle and operational events. DEBUG additionally
records structured successful HTTP/gRPC request summaries. WARN keeps warnings,
4xx request summaries, and actionable provider authorization denials; ERROR
keeps errors and server-side 5xx summaries only. Every response receives the
request ID shown in its corresponding log entry. Summaries intentionally
exclude query strings, arbitrary headers other than the request ID, and
request/response bodies.
Invalid values fail startup instead of silently selecting another level. If
you use ERROR for the first authenticated start, also set
`NIMBUS_ADMIN_PASSWORD`; the generated bootstrap password is a warning and is
therefore intentionally hidden at ERROR.

For frontend hot reload:

```bash
NIMBUS_AUTH=0 go run ./cmd/server
npm --prefix dashboard ci
npm --prefix dashboard run dev
```

Vite listens on <http://localhost:5173> and proxies API/provider requests to
the gateway on `1704`.

## Terraform module marketplace

Open <http://localhost:1704/dashboard/marketplace> to search the live
Terraform Registry catalog for modules published by the explicitly allowlisted
AWS IA, Microsoft Azure, and Google Cloud/HashiCorp namespaces. Nimbus requires
both Registry verification and an approved vendor namespace; other verified
partners are excluded.

Select a pinned version, provide required values and optional JSON inputs, then
choose an execution engine and start validation. The image bundles both
OpenTofu and HashiCorp Terraform 1.16.3, with Terraform as the default engine;
an operator-supplied CLI that identifies itself as Terraform can override the
bundled binary. The chosen engine and automatic authenticated proxy run
`init`, `validate`, and a refresh-disabled `plan` in a disposable directory.
Nimbus never runs `apply`.
The result includes planned actions, per-resource Nimbus compatibility, a
static monthly USD prediction, redacted step output, and a downloadable JSON
report. Successful and failed reports are retained per workspace (90 days by
default), and each records the immutable `sha256-tree-v1` digest of the exact
module source used. The dashboard can reopen prior reports without retaining
submitted variable values. The initial validation may take several minutes
while the module and provider plugins download. Provider plugins are cached
inside the disposable validation workspace by default and removed with it;
set `TF_PLUGIN_CACHE_DIR` to retain them for faster repeat validations, and
size that filesystem for large providers (`hashicorp/aws` v6 is about 730 MiB
unpacked).

To validate a module you own or independently trust that is not in the curated
catalog, paste its public `https://registry.terraform.io/modules/...` page into
the link field. Nimbus accepts only AWS, Azure, and Google Cloud module pages,
resolves `latest` to an exact version, displays publisher verification, and
requires an explicit trust acknowledgement before every plan. Custom modules
remain plan-only. Engine commands run inside a bubblewrap namespace sandbox
when available (the default `auto` mode), confining module and provider code
to the disposable workspace (including its default provider cache), engine
binary, any operator-configured persistent plugin cache, and TLS/DNS files as
an unprivileged UID; the validation report records whether the sandbox was
active. The sandbox does not filter network egress or cap CPU/memory. Do not
provide production credentials.

To override the bundled HashiCorp Terraform binary, set
`NIMBUS_HASHICORP_TERRAFORM_HOST_BIN` to a verified, architecture-matching
Linux executable and add `-f compose.terraform.yaml` after `-f compose.yaml`.
The override mounts it read-only at `/opt/nimbus-tools/terraform`; Nimbus
verifies its product/version before enabling the option.

For reviewed private or disconnected modules, create an Ed25519-signed
self-contained catalog and start the Compose catalog overlay:

```bash
mkdir -p private-catalog
nimbus marketplace catalog keygen \
  --public-out private-catalog/public.key --private-out private-catalog/private.key

# After preparing/signing catalog.json and its relative source directories:
NIMBUS_MARKETPLACE_CATALOG_HOST_DIR="$PWD/private-catalog" \
  docker compose -f compose.yaml -f compose.catalog.yaml up -d
```

Nimbus refuses readiness when signature, expiry, path confinement, symlink, or
source digest validation fails. `offline` mode has no Registry fallback;
`merge` mode combines the signed catalog with curated live entries. Keep the
private signing key outside the mounted catalog after signing. A disconnected
provider run additionally needs a reviewed plugin mirror and dependency lock.

See the [Terraform Module Marketplace guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/module-marketplace.md)
for accepted publishers, custom-link formats, API examples, cost assumptions,
safety behavior, and limitations.

## Module testing with Terratest

The emulator image is server-only and does not execute mounted repository code.
Run your existing Terratest suite with Go and Terraform/OpenTofu installed, start
Nimbus as a service container, and set `AWS_ENDPOINT_URL` (or the equivalent
Azure/GCP endpoint) to that service. See `examples/ci/` for GitHub Actions,
GitLab, CircleCI, Bitbucket, and Jenkins templates.

For a complete local example, run
`scripts/verify-terratest-example.sh nimbus/emulator:dev` after `make
docker-build`. The script starts the final image, exports dummy provider
credentials, runs the S3 Terratest suite, and removes the container afterward.

See the public [testing guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/testing.md) for dependency-mock,
fixture, JUnit/evidence, AI-provider, inventory, and drift workflows.

## Product telemetry privacy

Product-usage telemetry is independent of operational Prometheus/OTLP and is
strictly disabled by default. Enabling it requires
`NIMBUS_USAGE_TELEMETRY=1`, a safe HTTPS endpoint (loopback HTTP is accepted
only for local testing), and an interval from 5 minutes to 168 hours. It sends
only fixed-category aggregate provider/feature counters, version/runtime,
period/uptime, and an ephemeral random process ID. It never sends request
paths or payloads, service/resource/workspace/user names, credentials, IPs, or
hostnames. Redirects are refused.

Authenticated users can inspect the exact current payload and policy under
**Settings → Product usage telemetry** or `GET /api/v1/telemetry`. Both are
read-only; only a deployment operator can opt in at startup.

## Develop and verify

Run from this directory unless noted:

```bash
npm --prefix dashboard ci --no-audit --no-fund
npm --prefix dashboard test
npm --prefix dashboard run build
go test ./...
go vet ./...
go build ./...
docker build --target test -t nimbus/emulator:test .
docker build -t nimbus/emulator:local .
```

The repository root also provides `make setup` and `make verify` for the
emulator, site, operator, Helm chart, Compose files, and documentation.

## Key configuration

| Variable | Default | Purpose |
|----------|---------|---------|
| `PORT` | `1704` | Dashboard/control-plane listen port |
| `NIMBUS_LOG_LEVEL` | `INFO` | Runtime verbosity: `DEBUG`, `INFO`, `WARN`, or `ERROR` |
| `NIMBUS_DASHBOARD_ENABLED` | `1` | Set `0` only for recovery/headless mode |
| `NIMBUS_AUTH` | `1` in Docker | Protect dashboard, admin API, and provider gateway |
| `NIMBUS_ADMIN_PASSWORD` | generated on first start | Bootstrap `admin` password |
| `NIMBUS_ADMIN_PASSWORD_RESET` | `0` | With `NIMBUS_ADMIN_PASSWORD` set, apply it to the existing `admin` account on the next restart |
| `NIMBUS_PROXY_ENABLED` | `1` in Docker | Supervise the provider SDK proxy with the server |
| `NIMBUS_PROXY_LISTEN` | `0.0.0.0:1705` | Proxy listen address inside the container |
| `NIMBUS_PROXY_WORKSPACE` | `default` | Workspace selected by the automatic proxy |
| `NIMBUS_MARKETPLACE_TIMEOUT` | `5m` | Plan-only module validation timeout (30s–15m) |
| `NIMBUS_MARKETPLACE_SANDBOX` | `auto` | Run Marketplace engines in a bubblewrap namespace sandbox; `require` fails closed, `off` disables |
| `NIMBUS_MARKETPLACE_DEFAULT_ENGINE` | `terraform` | Default Marketplace choice: `opentofu` or `terraform` |
| `NIMBUS_OPENTOFU_BIN` | `tofu` | Trusted OpenTofu executable name/path |
| `NIMBUS_HASHICORP_TERRAFORM_BIN` | `/opt/nimbus-tools/terraform` in the image | Trusted HashiCorp Terraform executable name/path; overrides the bundled binary |
| `NIMBUS_TERRAFORM_BIN` | unset | Deprecated generic executable override retained for existing deployments |
| `NIMBUS_MARKETPLACE_ENDPOINT` | automatic proxy URL | Override the runner's emulator proxy endpoint |
| `NIMBUS_MARKETPLACE_HISTORY_RETENTION` | `2160h` | Redacted workspace validation-report retention; minimum `24h` |
| `TF_PLUGIN_CACHE_DIR` | unset (disposable per-validation cache) | Persist provider plugin downloads for reuse; the filesystem must hold the providers you validate |
| `NIMBUS_MARKETPLACE_CATALOG_FILE` | unset | Signed catalog document mounted into the emulator |
| `NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY_FILE` | unset | Trusted Ed25519 public-key file for the signed catalog |
| `NIMBUS_MARKETPLACE_CATALOG_MODE` | `merge` | `merge` signed entries with live curation or use strict `offline` mode |
| `NIMBUS_USAGE_TELEMETRY` | `0` | Explicitly opt in to aggregate product telemetry |
| `NIMBUS_USAGE_TELEMETRY_ENDPOINT` | unset | Safe HTTPS telemetry collector endpoint |
| `NIMBUS_USAGE_TELEMETRY_INTERVAL` | `24h` | Aggregate delivery interval (5m–168h) |
| `NIMBUS_USAGE_TELEMETRY_TOKEN` | unset | Optional collector bearer token; never exposed by status APIs |
| `DATABASE_URL` | unset | PostgreSQL DSN; unset uses SQLite |
| `SQLITE_PATH` | `./data/nimbus.db` | SQLite database location |
| `NIMBUS_ENABLE_ALL_SERVICES` | `1` | Enable the complete registered service catalog |
| `NIMBUS_K3S_IMAGE` | tested K3s pin | Optional private/air-gap mirror for EKS/AKS/GKE |
| `NIMBUS_SITE_URL` | repository docs fallback | Public documentation origin |

See the [public user guides](https://github.com/nimbus-all-cloud/site/blob/main/docs/), [root README](README.md),
and [internal development guide](docs/development.md).
