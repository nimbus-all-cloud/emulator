# CI Templates for Nimbus

Copy-paste-ready pipeline definitions that run an existing Terratest suite
against a Nimbus emulator service instead of real cloud accounts. The emulator
image is server-only; Go and Terraform/OpenTofu run on the CI job image.

Every template follows the same shape:

1. Start the pinned `ghcr.io/nimbus-emulator/emulator` image with
   `NIMBUS_AUTH=0` and `NIMBUS_PROXY_ENABLED=0` (prefer an immutable digest in
   production CI).
2. Wait for `/api/v1/health`, then run `go test -count=1 -v ./...` with
   `AWS_ENDPOINT_URL`, a local region, dummy credentials, and
   `AWS_EC2_METADATA_DISABLED=true` in the test environment.
3. Publish any JUnit output produced by your chosen Go test reporter.

## Templates

| File | Platform |
|---|---|
| `packages/setup-nimbus-action` | GitHub Actions with automatic health checks and exported endpoint environment |
| `github-actions.yml` | GitHub Actions service container |
| `github-preview.yml` | GitHub Actions pull requests against a shared authenticated deployment |
| `gitlab-ci.yml` | GitLab CI service container |
| `circleci-config.yml` | CircleCI secondary container |
| `bitbucket-pipelines.yml` | Bitbucket Pipelines service |

## Shared pull-request previews

`github-preview.yml` targets an already deployed, authenticated Nimbus rather
than starting a service container. Configure `NIMBUS_ENDPOINT` and an admin
`NIMBUS_ADMIN_TOKEN` as repository secrets. Each PR gets a stable `pr-N`
workspace and session URL. Closing the PR deletes the workspace and its scoped
state. Fork PRs do not receive GitHub secrets and require an explicitly approved
maintainer workflow or a separate unprivileged preview policy.

## Adapting a template to your repo

1. Pin the emulator image to the version or immutable digest approved by your
   organization.
2. Install the Go version and Terraform/OpenTofu version required by your module.
3. Point each provider at the emulator. The included templates demonstrate the
   AWS endpoint; see `docs/testing.md` for Azure and GCP environment variables.
4. Cache `GOMODCACHE`, `GOCACHE`, and `TF_PLUGIN_CACHE_DIR`, or point the provider
   installer at an approved mirror for restricted networks. Do not store real
   cloud credentials in CI configuration.

Tests using `nimbus/terratest` (`nimbustest.New`) can instead boot their own
per-test in-process instances and do not need a service container.

## Conformance in CI

To gate on the emulator's own API conformance, add:

```bash
go test ./tests/conformance/...   # refreshes report.json and docs/conformance.md
```

Operations that require a Docker daemon (real RDS/AKS/Cloud SQL containers) are
skipped with a reason on Docker-less runners; simulated paths always run.
