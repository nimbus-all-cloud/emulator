# Repository layout and ownership

Nimbus is an all-in-one source repository with independently deployable
artifacts. Code that changes together is reviewed and versioned together;
runtime images still keep narrow build contexts.

## Canonical directories

| Path | Owner and purpose |
|------|-------------------|
| `apps/emulator/` | Go module, provider emulation, admin API, CLI/test runner, embedded dashboard, SDK, Terratest helpers, and tests |
| `apps/provider/` | Terraform provider Go module (`terraform-provider-nimbus`) exposing plan-time module validation as a data source |
| `apps/site/` | Public landing/documentation SPA and its curated end-user Markdown; never calls the emulator API |
| `deploy/helm/nimbus/` | Helm chart and CRDs |
| `deploy/k8s/` | Minimal raw Kubernetes manifests |
| `deploy/operator/` | Standalone operator Go module, image, RBAC, CRDs, and examples |
| `distribution/` | Air-gap, marketplace, support, and signing assets |
| `docs/` | Repository-only architecture, development, roadmap, specs, release operations, and delivery evidence |
| `examples/` | Copyable CI and Terraform/Terratest examples |
| `scripts/` | Monorepo layout, documentation, Kubernetes, and release checks |

`apps/emulator/api/openapi.yaml` is the only OpenAPI source. The emulator
embeds it for `/openapi.yaml`; distribution tooling packages the same file.

## Build boundaries

- Build `ghcr.io/nimbus-emulator/emulator` with context `apps/emulator/`. The
  dashboard is tested and compiled inside this context, then embedded in the
  Go server.
- Build `ghcr.io/nimbus-emulator/site` with context `apps/site/`. Only its
  explicit `docs/` allowlist enters the static application; repository-only
  `docs/` cannot enter the build context.
- Build `ghcr.io/nimbus-emulator/operator` with context `deploy/operator/`. It
  consumes the stable Nimbus HTTP contract and does not import emulator
  `internal` code.
- Helm, raw manifests, and air-gap packaging reference those three artifacts
  at the same release version.

The root `Makefile` is the supported entry point for cross-component setup,
tests, builds, Compose/Helm validation, and release checks. Component-local
commands may remain beside a component when they are useful independently.

## Documentation boundary

User installation, configuration, API, and operating guides are canonical in
`apps/site/docs/`. Internal design, planning, release, and maintainer material
is canonical in `docs/`. There are no generated Markdown mirror trees.

The public site enforces the user-guide allowlist in navigation, Vite imports,
Docker copy rules, and tests. See
[Public documentation boundary](../public-documentation-policy.md).

## Generated and local-only content

Never commit JavaScript dependencies, Vite output, emulator databases,
credentials, developer worktrees, toolchain archives, module caches, session
transcripts, or generated office documents. The dashboard tracks only
`dashboard/dist/.gitkeep`; Docker overlays the real Vite output before the Go
compile.

## Common commands

```bash
make setup
make test
make build
make compose-check
make helm-check
make release-check
make verify
```

## Consolidation record — 2026-09-07

The temporary three-repository experiment was reversed. The latest snapshots
of `nimbus-emulator/nimbus`, `nimbus-emulator/site`, and
`nimbus-emulator/enterprise` were consolidated into this tree without rolling
back product fixes. The separate dashboard gateway and derived enterprise
image were retired because the dashboard is embedded directly in the flagship
`nimbus/emulator` image again.

The sibling `site` and `enterprise` checkouts/remotes were deliberately not
deleted or archived during consolidation. They remain recoverable snapshots
until maintainers choose a longer-term repository and publication strategy.

Snapshot provenance used for the consolidation is recorded locally as
`nimbus` `55d7963`, `site` `64acfd9`, and `enterprise` `b74f182`; the earlier
all-in-one reference point remains available at `archive/monorepo-1.0.1`
(`6bb5efc`). The pre-consolidation Nimbus layout is also protected by
`backup/split-layout-20260907`.
