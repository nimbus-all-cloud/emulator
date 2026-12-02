# Nx integration

Nx orchestrates every build, test, validation, version, and publish flow in the
repository. The Makefile is a thin convenience wrapper that delegates to the
same task graph, so `make verify` and `npx nx run nimbus:verify` are equivalent.

## Workspace layout

| Project                         | Source root                 | Builds            |
| ------------------------------- | --------------------------- | ----------------- |
| `emulator`                      | `apps/emulator`             | Go binary, `ghcr.io/nimbus-emulator/emulator:<version>` Docker image (dashboard embedded) |
| `dashboard`                     | `apps/emulator/dashboard`   | Vite/vanilla frontend |
| `site`                          | `apps/site`                 | Static site, `ghcr.io/nimbus-emulator/site:<version>` Docker image |
| `operator`                      | `deploy/operator`           | Go binary, `ghcr.io/nimbus-emulator/operator:<version>` Docker image |
| `nimbus` (root)                 | repo root                   | Aggregator targets (`verify`, `release`) |

Projects are defined by explicit `project.json` files; there are no Nx plugins.
All targets are `nx:run-commands` execution over the project's own toolchain
(`go`, `npm`, `docker buildx`).

## Targets

The emulator exposes the full pipeline. Run one-off or aggregated:

```bash
npx nx run emulator:validate        # go build/test/vet/fmt, dashboard build/test,
                                    # version gate, compose gate, then build the
                                    # local image and run the smoke battery
npx nx run emulator:docker:build    # multi-arch (amd64+arm64) image, no push
npx nx run emulator:publish         # buildx --push amd64+arm64, provenance + SBOM
npx nx run site:publish
npx nx run operator:publish
npx nx run nimbus:release           # verify + publish every image
```

The root `verify` aggregator mirrors the original Make `verify` (layout, docs,
version, tests, builds, compose, helm, manifests). The root `release`
aggregator is `verify` plus every `publish`.

## Nx commands

`npx nx` is used directly; the root `package.json` also exposes `npm run nx`.
Because the frontends use Vite 7+, the workspace requires Node 20+ (the CI and
local gate use Node 22).

```bash
npx nx show projects                 # list projects
npx nx show project emulator --json  # target inventory
npx nx graph                         # interactive project graph
npx nx run-many -t test --projects=emulator,dashboard,site,operator
npx nx affected -t test              # run only for changed projects
```

## Caching

Caching is local-only (no Nx Cloud). Completed targets store their outputs in
`.nx/cache` (gitignored). Read-only and idempotent targets cache by default;
all Docker `docker:build`, `docker:build:local`, `docker:verify`, `publish`,
and version-mutation targets are marked non-cacheable so images and releases
always run fresh.

## Version management

`scripts/release/verify-version.sh` is the canonical consistency gate across
every version surface (VERSION files, package.json files, Go constant, Chart
appVersion, image references, README).

`scripts/release/bump-version.sh <major|minor|patch|1.2.3>` bumps every surface,
re-runs the gate, and aborts on any mismatch:

```bash
npx nx run emulator:version:patch     # 1.0.1 -> 1.0.2 (all surfaces)
npx nx run emulator:version:minor     # 1.0.x -> 1.1.0
npx nx run emulator:version:major     # 1.x.y -> 2.0.0
npx nx run emulator:version           # alias for version:patch
bash scripts/release/bump-version.sh 1.0.1   # explicit version
```

`npx nx release` (version generator in `tools/nx/release-version.mjs`) is
wired as a wrapper around the same bump script; the canonical release flow is
documented in [container-release.md](container-release.md).

## Publish pipeline

`publish` targets require registry authorization (GHCR by default) and push
an amd64+arm64 image index with `--provenance` and `--sbom`:

```bash
echo "$GHCR_PAT" | docker login ghcr.io -u <github-user> --password-stdin
npx nx run emulator:publish   # ghcr.io/nimbus-emulator/emulator:<version> + :latest
```

In CI, `.github/workflows/emulator-release.yml` is the entry point over
`emulator:publish`: it runs the emulator gates, the multi-architecture and
local image builds, and the packaged-image smoke battery before publishing,
gated by the `release-production` environment. It triggers on manual
dispatch (`publish=true`) or on a push to `master`/`main` that bumps
`apps/emulator/VERSION`. See
[container-release.md](container-release.md#emulator-only-release-workflow).

Digests are printed on success:

```bash
docker buildx imagetools inspect ghcr.io/nimbus-emulator/emulator:1.1.0
```

## Troubleshooting

- `Failed to process project graph` references a missing project: every project
  named in `project.json` `implicitDependencies`, `release.projects`, or
  `dependsOn` must exist. The frontends are explicit projects (not inferred).
- Frontend `Cannot find package 'i18next'`: run `make setup` (root deps absent).
- Multi-arch builds require the Docker BuildKit driver; `docker buildx build`
  with the legacy builder fails on `linux/arm64`.
- Node 18 or 19 (`ERR_MODULE_NOT_FOUND: styleText`): the workspace requires
  Node 20+; install a current Node for Vite 7.