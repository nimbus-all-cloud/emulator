# Terraform module marketplace integration

`internal/marketplace` owns the dashboard-facing catalog and the plan-only
validation runner. `internal/app` mounts it under `/api/v1/marketplace` through
the same authentication, RBAC, workspace, licensing, request-log, and mutation
audit boundary as the other extension APIs.

## API surface

- `GET /api/v1/marketplace/modules?provider=aws|azure|gcp&q=...` fetches the
  public Terraform Registry with `verified=true`, applies Nimbus's stricter
  publisher allowlist, caches each provider catalog for 15 minutes, and uses a
  stale successful catalog when a refresh fails.
- `GET /api/v1/marketplace/modules/{namespace}/{name}/{system}?version=...`
  returns sanitized module metadata, versions, inputs, declared resources,
  provider dependencies, a Nimbus compatibility preflight, and static cost
  prediction. Registry README HTML/Markdown is deliberately not proxied.
- `GET /api/v1/marketplace/engines` probes only administrator-configured
  executable candidates and returns the `opentofu`/`terraform` availability,
  product version, configured default, and bundled/override status. It never
  returns executable paths.
- `POST /api/v1/marketplace/custom-modules/resolve` accepts only an HTTPS
  `registry.terraform.io/modules/<namespace>/<name>/<system>[/<version>|latest]`
  browser link. It resolves metadata and a canonical exact-version URL without
  executing module code. Other hosts, ports, credentials, source types, and
  non-AWS/Azure/GCP systems fail closed.
- `POST /api/v1/marketplace/validations` accepts a curated module address or a
  canonical custom Registry URL, exact version, `opentofu` or `terraform`
  engine identifier, and known input values.
  Required names and basic JSON types are checked before invoking the runner.
  An uncurated module also requires `acknowledge_untrusted_code=true` on every
  request.
- `POST /api/v1/marketplace/validations/local` accepts a `multipart/form-data`
  upload of one local module as a `.tar.gz` (`module` file field) plus a
  `provider` system (`aws`, `azurerm`, or `google`), optional `namespace`
  (default `local`), `name` (default `local-module`), `engine`, and a
  `variables` JSON object string (maximum 256 entries). Unknown form fields
  fail closed and `acknowledge_untrusted_code=true` is required on every
  request; the report records the module under the placeholder version
  `0.0.0-local`.
- `GET /api/v1/marketplace/validations` lists redacted validation reports in
  the active workspace; `GET /api/v1/marketplace/validations/{id}` reopens one
  report. Input values and raw plan attributes are never persisted.

`Registry verified` means partner-reviewed and is not equivalent to
cloud-vendor-owned. Nimbus therefore admits only these provider/system and
case-insensitive namespace pairs:

| Nimbus provider | Registry system | Publisher namespace |
|---|---|---|
| AWS | `aws` | `aws-ia` |
| Azure | `azurerm`, `azure` | `Azure` |
| GCP | `google` | `GoogleCloudPlatform`, `terraform-google-modules` |

Keep this an explicit source change list. Never infer publisher trust from a
Git URL, module description, popularity, or Registry verification alone.

Pasted Registry links are an explicit user-trust exception, not an addition to
the catalog policy. Query strings and fragments are ignored, `latest` is
replaced by the version returned by Registry, and the exact canonical URL is
returned to the caller. Identity fields supplied during validation must match
that URL. Resolution is metadata-only; execution is rejected until the caller
acknowledges an uncurated publisher. The dashboard resets acknowledgement when
the selected module or version changes.

## Validation runner

The runner serializes validations to bound CPU, memory, and provider-download
pressure. It creates a mode-`0700` temporary directory and mode-`0600` JSON
input file, generates a pinned root wrapper, and automatically runs:

1. `<selected engine> init -backend=false`;
2. `<selected engine> validate -json`;
3. `<selected engine> plan -refresh=false -lock=false -out=module.tfplan`;
4. `<selected engine> show -json`, followed by Nimbus mapping and cost analysis.

Provider plugins are cached inside the disposable workspace by default and
deleted with it, so large providers cannot accumulate on the persistent data
volume. Set `TF_PLUGIN_CACHE_DIR` to opt into a reusable cache; the operator
must size that filesystem for the providers being validated (the AWS provider
v6 is about 730 MiB unpacked).

The request accepts only the fixed identifiers `opentofu` and `terraform`; it
never accepts an executable path. The server resolves those identifiers from
`NIMBUS_OPENTOFU_BIN` and `NIMBUS_HASHICORP_TERRAFORM_BIN`, executes a bounded
`version` probe, and requires the CLI to identify as the requested product.
This prevents the image's Terratest-oriented `terraform -> tofu` compatibility
symlink from being reported as HashiCorp Terraform. This is a product/version
identity check, not a provenance proof; the operator must verify the
checksum/signature of any binary they supply. Reports retain the
engine identifier and detected version. Terraform is the default; an omitted
request field follows `NIMBUS_MARKETPLACE_DEFAULT_ENGINE`.

The generated module source is fully qualified with
`registry.terraform.io`; this prevents a Terraform-compatible CLI's
shorthand-address default from silently selecting a different Registry. The module version is exact,
while provider versions remain resolved from that module's declared
constraints and are reported by `init`.

Local uploads reuse the same confined local-source path as signed catalogs.
The archive is capped at 8 MiB compressed, 512 files, and 4 MiB per extracted
file; extraction writes only regular files and directories into a fresh
mode-`0700` temporary directory and rejects absolute paths, `..` segments,
symlinks, hardlinks, and device entries. The extracted tree is digested with
the canonical `sha256-tree-v1` rules, copied into the disposable workspace,
re-digested immediately before execution, and removed after the validation
completes. The generated wrapper sources the module from `./module-source`
without a Registry version, and local inputs skip Registry metadata
type-checking (variable names are still validated syntactically).

There is intentionally no apply path. The official image supplies both
OpenTofu and HashiCorp Terraform 1.16.3 (checksum-verified at build time and
installed at `/opt/nimbus-tools/terraform`; operators may override it with
their own verified binary via `NIMBUS_HASHICORP_TERRAFORM_BIN`),
uses its automatic authenticated `nimbus proxy` endpoint, runs as UID 10001,
and removes the workspace after success, failure, cancellation, or timeout.
The default timeout is five minutes. `NIMBUS_MARKETPLACE_TIMEOUT` accepts
30 seconds through 15 minutes. `NIMBUS_TERRAFORM_BIN` remains as a deprecated,
identity-probed generic override for upgrade compatibility.
`NIMBUS_MARKETPLACE_ENDPOINT` overrides the advertised proxy URL for unusual
network topologies.

The child receives only a controlled environment plus network proxy/CA
settings. Existing cloud credentials are not inherited. On Linux, engine
execution is additionally isolated with bubblewrap: the image ships `bwrap`
and every module-driven command (`init`, `validate`, `plan`, `show`) runs in
fresh user/PID/IPC/UTS/cgroup namespaces as a mapped UID with a read-only
system view — only the engine binary, the Git/OpenSSH client toolchain used
by Terraform modules with git sources (including the POSIX shell and small
utility set required by `git-submodule`), TLS/DNS system files, the
disposable workspace, and, when configured, a persistent plugin cache are
bound; `/app`, data volumes, and the Docker socket are unreachable. Public git
sources over HTTPS use the image CA bundle; git+ssh still needs host-key and
credential material, which the sandbox does not expose. The Compose deployment
applies `seccomp/nimbus.json` (the Docker default profile plus the namespace
syscalls) because Docker's default profile blocks namespace creation without
`CAP_SYS_ADMIN`; Kubernetes keeps `RuntimeDefault`, where the sandbox depends
on node policy. The hardened Helm/raw profile selects operator-installed
gVisor `runsc` with `RuntimeDefault`. `NIMBUS_MARKETPLACE_SANDBOX` controls
the behavior: `auto` (default) retains Bubblewrap when its probe succeeds,
otherwise verified gVisor supplies the kernel boundary and disposable
confinement without a Bubblewrap fallback warning; unverified hosts warn.
`require` accepts either verified path and fails closed otherwise, while
legacy `off` disables only this sandbox selection. Mandatory default-deny
egress and cgroup v2 CPU/memory ceilings apply in every mode. Reports record
redacted runtime evidence in `sandbox` and logs. Returned command output is
size-bounded, ANSI/control characters are
removed, and recognizable submitted string literals and complete JSON
structures are redacted. Module inputs and plan attributes are never
persisted or included in structured server logs.

Plan-only remains the primary safety property for pasted modules: Nimbus
cannot create cloud resources through `apply`, and the sandbox now isolates
the module's reads and process execution as well. Do not weaken the
server-side acknowledgement or broaden the accepted Registry host without a
separate security review.

Compatibility initially counts Registry-declared resource blocks. Local
helpers (`random`, `null`, `time`, `tls`, `local`, `archive`) do not require a
Nimbus API and are excluded from the cloud-compatibility denominator. A
successful plan replaces the preflight with actual planned resources and
input-dependent static pricing.

## Signed private and offline catalogs

An operator can set `NIMBUS_MARKETPLACE_CATALOG_FILE` and either
`NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY_FILE` or
`NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY` to load a self-contained,
Ed25519-signed catalog. `NIMBUS_MARKETPLACE_CATALOG_MODE=merge` combines its
entries with live curated Registry results; `offline` serves only signed
entries and makes no Registry fallback. A catalog is accepted only when:

- the signature and key identifier match the configured trust root;
- its format, catalog ID, issuance time, and expiry are valid;
- every module address, provider, exact version, and relative source path is
  canonical and unique;
- every source directory remains below the catalog root, every module-tree
  symlink is relative and confined, and the tree matches its declared
  canonical `sha256-tree-v1` digest.

Any violation fails application startup before readiness. Local module source
is copied into the disposable runner and digested again immediately before
execution, closing the catalog-check-to-plan gap. The private signing key is
never required by the server and must not be mounted with Nimbus.

`nimbus marketplace catalog keygen --public-out ... --private-out ...` creates
new files without overwriting an existing key and writes the private key with
mode `0600`. `catalog sign`, `catalog verify`, and `marketplace digest` share
the same canonical source-tree and strict single-JSON-document rules.

Each completed validation stores its redacted report and exact source digest
under the caller's workspace. `NIMBUS_MARKETPLACE_HISTORY_RETENTION` defaults
to `2160h` (90 days) and rejects values below 24 hours. Provider plugin binaries are
outside the module-tree digest, so disconnected reproducibility additionally
requires an operator-reviewed provider mirror and dependency lock file.

## Verification

```bash
scripts/go-test-docker.sh ./internal/marketplace ./internal/app
npm --prefix dashboard test
docker build --target test -t nimbus-marketplace-test .
```

Unit tests use a fake Registry and fake engine executables. They also prove a
Terraform identity probe succeeds and an OpenTofu compatibility alias is not
misclassified. Live Registry and
provider downloads are intentionally left to the packaged runtime smoke so
ordinary unit tests remain deterministic and offline-capable.
