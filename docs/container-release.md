# Container image release operations

This is the private maintainer runbook for publishing Nimbus from the
all-in-one repository. End users should follow the public quick start under
`apps/site/docs/quickstart.md` instead.

## Published images

One source tag produces three independently deployable images, published to
the GitHub Container Registry (GHCR):

| Image | Build context | Purpose |
|-------|---------------|---------|
| `ghcr.io/nimbus-emulator/emulator` | `apps/emulator/` | Gateway, provider emulators, dashboard, SDK proxy, and built-in test runner |
| `ghcr.io/nimbus-emulator/site` | `apps/site/` | Static landing page and public usage documentation |
| `ghcr.io/nimbus-emulator/operator` | `deploy/operator/` | Kubernetes reconciliation controller |

The dashboard is not a separate image. It is compiled from
`apps/emulator/dashboard/` and embedded into the emulator image.

## Registry strategy

GHCR is the primary public registry: it needs no paid organization, the
packages attach to the `nimbus-emulator/nimbus` repository, anonymous pulls
work once each package is public, and the keyless Cosign flow is unchanged.

## One-time GitHub setup

1. In the GitHub repository, create an environment named
   `release-production` and require maintainer approval. Both
   `release.yml` and `emulator-release.yml` gate their publish jobs on this
   environment. Note: required reviewers need a billing plan that supports
   environment protection rules on private repositories; on the free private
   plan create the environment without reviewers and add the reviewer once
   the repository is public.
3. No registry secrets are needed for GHCR: the publish jobs log in with the
   workflow `GITHUB_TOKEN` (`packages: write` permission).
3. Keep the release workflows' `id-token: write` permission enabled so Cosign
   can create keyless signatures tied to the GitHub Actions identity.
4. Private repositories consume GitHub Actions minutes. If runs fail to
   start with "recent account payments have failed or your spending limit
   needs to be increased", fix Billing & plans first — public repositories
   get free standard runners.

Do not store registry passwords or signing private keys in the repository.

## After the first publish

GHCR auto-creates each package on the first push, but creates it **private**.
After the first successful publish, flip each package to public and connect
it to the repository (Packages → package settings, or with a maintainer PAT):

```bash
for pkg in emulator site operator; do
  gh api -X PATCH "/orgs/nimbus-emulator/packages/container/${pkg}" \
    -f visibility=public
done
```

Changing package visibility requires a personal access token; the workflow
`GITHUB_TOKEN` cannot do it.

When the repository itself goes public, also enable **Settings → Security →
Private vulnerability reporting** (free on public repositories, unavailable
while private without Advanced Security). `SECURITY.md` names GitHub private
advisories as the reporting channel, so the feature must be on before
launch.

## Local release candidate validation

From a clean repository checkout:

```bash
scripts/release/verify-version.sh 1.1.0
make verify

docker build --target test -t nimbus/emulator:1.1.0-tests apps/emulator
docker build -t nimbus/emulator:1.1.0-candidate apps/emulator
docker build -t nimbus/site:1.1.0-candidate apps/site
docker build -t nimbus/operator:1.1.0-candidate deploy/operator

docker compose -f apps/emulator/compose.yaml --profile postgres config --quiet
docker compose -f apps/site/compose.yaml config --quiet
helm lint deploy/helm/nimbus
helm template nimbus deploy/helm/nimbus >/dev/null
```

Run the packaged emulator checks with the candidate image:

```bash
apps/emulator/scripts/verify-dashboard-default.sh nimbus/emulator:1.1.0-candidate
apps/emulator/scripts/verify-log-levels.sh nimbus/emulator:1.1.0-candidate
apps/emulator/scripts/verify-test-runner.sh nimbus/emulator:1.1.0-candidate
apps/emulator/scripts/verify-terratest-example.sh nimbus/emulator:1.1.0-candidate
```

The local `-candidate`/`-tests` tags are throwaway and never pushed; the
published coordinates are always the `ghcr.io/nimbus-emulator/*` names.

## Publish workflow

The `.github/workflows/release.yml` workflow is manual and has two modes:

1. Run it with `publish=false`. The workflow verifies versions, Compose and
   Helm assets, builds all images, and exercises the packaged emulator.
2. Review the validation result and repository diff.
3. Run it again from `master`, `main`, or a `release/*` branch with the same
   version and `publish=true`.
4. Approve the `release-production` environment prompt.

The publish job builds `linux/amd64` and `linux/arm64`, pushes semantic tags
plus `latest`, records build provenance and SBOM metadata, keyless-signs the
immutable digests, creates SPDX JSON attachments, tags the exact source commit,
and creates the GitHub release with a digest manifest. It then builds the
production dashboard and runs `scripts/release/build-cli-binaries.sh` to
cross-compile the `nimbus` CLI and `nimbus-server` for linux/darwin ×
amd64/arm64, keyless-signs the SHA256SUMS file with
`cosign sign-blob --bundle`, and attaches the tarballs, checksums, and bundle
to the GitHub release. The `validate` job runs the same binaries script on
every release candidate so the publish path never hits a surprise.

Verify a downloaded CLI asset with:

```bash
cosign verify-blob \
  --bundle nimbus_<version>_SHA256SUMS.txt.bundle \
  --certificate-identity-regexp "^https://github.com/nimbus-emulator/nimbus/.github/workflows/release.yml@" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  nimbus_<version>_SHA256SUMS.txt
shasum -a 256 -c nimbus_<version>_SHA256SUMS.txt --ignore-missing
```

## Emulator-only release workflow

The `.github/workflows/emulator-release.yml` workflow publishes just the
emulator image, without touching the site or operator images and
without creating GitHub releases or source tags (those remain owned by
`release.yml`). It triggers two ways:

1. Manually via `workflow_dispatch` with the `publish` input. With
   `publish=false` it runs as a build/test/validate dry run only.
2. Automatically when a push to `master` or `main` changes
   `apps/emulator/VERSION`. A version bump on the default branch means
   "release the emulator", so publishing is implicit for these runs.

The workflow runs four jobs in order:

1. `test` — checks out the source, runs `scripts/release/verify-version.sh`,
   executes the emulator nx gates (`test`, `vet`, `fmt:check`,
   `version:check`, `compose:check`), builds the containerized Docker `test`
   stage, and — whenever a publish will follow — fails fast if the git tag
   `v<version>` already exists.
2. `build` — runs `npx nx run emulator:docker:build` (multi-architecture
   `linux/amd64`+`linux/arm64` buildx build, no push) and
   `npx nx run emulator:docker:build:local` (local `nimbus/emulator:<version>`
   / `:dev` image).
3. `validate` — runs `npx nx run emulator:docker:verify`, the packaged-image
   smoke battery (dashboard default, log levels, test runner, Terratest
   example, authenticated runtime smoke) against `nimbus/emulator:dev`.
4. `publish` — runs only for `publish=true` dispatches and VERSION-bump
   pushes. It is gated by the `release-production` environment approval and
   invokes `npx nx run emulator:publish`, which reuses
   `scripts/nx/publish-emulator.sh`: buildx `--push` of `<version>` and
   `latest` to GHCR with provenance and SBOM attestations and keyless Cosign
   signing of the immutable digest. The pushed image reference and digest
   are printed at the end of the job log.

The workflow serializes per ref (`emulator-release-${{ github.ref }}`,
`cancel-in-progress: false`) so a publish is never cancelled mid-push.

## Post-publish verification

Replace `1.1.0` below with the released version:

```bash
docker pull ghcr.io/nimbus-emulator/emulator:1.1.0
docker pull ghcr.io/nimbus-emulator/site:1.1.0
docker pull ghcr.io/nimbus-emulator/operator:1.1.0

docker image inspect ghcr.io/nimbus-emulator/emulator:1.1.0 --format '{{.RepoDigests}}'
```

Verify the keyless signature on the immutable digest:

```bash
cosign verify ghcr.io/nimbus-emulator/emulator@<digest> \
  --certificate-identity-regexp "^https://github.com/nimbus-emulator/nimbus/.github/workflows/release.yml@" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Verify that the GitHub release contains all three SPDX documents and
`release-digests.txt`. Then exercise the public quick start with the immutable
emulator tag and check `/api/v1/health`, `/dashboard`, and the loopback SDK
proxy on port `1705`.

Publishing is never performed by ordinary CI. A source merge or tag alone
does not push an image — with one deliberate exception: pushing an
`apps/emulator/VERSION` bump to `master` or `main` triggers the
`emulator-release.yml` publish path. Even then, every publish (manual or
VERSION-triggered) still requires approval of the protected
`release-production` environment, and the full multi-image
`release.yml` workflow keeps its explicit `publish=true` input.
