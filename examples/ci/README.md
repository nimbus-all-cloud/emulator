# CI Templates for Nimbus

Copy-paste-ready pipeline definitions that run your existing test suite
against an **ephemeral, in-process Nimbus** instead of real cloud accounts.
The published emulator image is the complete runner: no cloud credentials,
Nimbus checkout, host Go/OpenTofu installation, or sidecar service is needed.
GitHub Actions and Jenkins need Docker; GitLab runs the image directly.

Every template follows the same three-step shape:

1. **Pull** the pinned `ghcr.io/nimbus-emulator/emulator` image (prefer an
   immutable digest in production CI).
2. **Test** under the built-in wrapper: `docker run ... IMAGE test --module
   /workspace --junit /workspace/junit.xml -- <your test command>`.
   The wrapper boots Nimbus on `127.0.0.1:0` with a temp-dir SQLite store,
   exports the endpoint environment (`AWS_ENDPOINT_URL`, `AWS_REGION`,
   `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY`, `AZURE_ENDPOINT`,
   `GCP_ENDPOINT`, `NIMBUS_ENDPOINT`, `NIMBUS_STATE_DIR`) to your test
   process, streams its output through, and propagates its exit code.
3. **Publish** `junit.xml` and `nimbus-evidence.tar.gz` as CI-native evidence.

## Templates

| File | Platform | Evidence mechanism |
|---|---|---|
| `packages/setup-nimbus-action` | GitHub Actions (Action) | Direct Action (`uses: nimbus-emulator/nimbus/packages/setup-nimbus-action@v1`) with auto health checks & exported env |
| `github-actions.yml` | GitHub Actions | `actions/upload-artifact` + `dorny/test-reporter` (JUnit) |
| `github-preview.yml` | GitHub Actions pull requests | Shared workspace/session, dashboard comment, tar.gz evidence, close-time teardown |
| `gitlab-ci.yml` | GitLab CI / CLI | `artifacts:reports:junit` (renders in MRs and the Tests tab) |
| `circleci-config.yml` | CircleCI | `store_test_results` (JUnit) + `store_artifacts` (Evidence archive) |
| `bitbucket-pipelines.yml` | Bitbucket Pipelines | Native `reports: junit` + artifacts archiving |
| `Jenkinsfile` | Jenkins | `junit` step (JUnit plugin) + archived artifact |

## Shared pull-request previews

`github-preview.yml` targets an already deployed, authenticated Nimbus rather
than starting an ephemeral process. Configure `NIMBUS_ENDPOINT` and an admin
`NIMBUS_ADMIN_TOKEN` as repository secrets. Each PR gets a stable `pr-N`
workspace and session URL. Synchronize events replace only that workspace;
closing the PR deletes it and all scoped provider state, tokens, sessions,
requests, and audit rows.

The create step may seed `testdata/preview.tfstate`, writes a mode-0600 env
file containing a short-lived developer token, and starts `nimbus proxy` so
cloud SDK signatures remain untouched while workspace/session headers are
injected. The admin token is scoped to the control steps and is never exposed
to the repository's test command. Fork PRs do not receive GitHub secrets and
therefore need an explicitly approved maintainer workflow or a separate
unprivileged preview policy.

## Adapting a template to your repo

1. **Nimbus image.** Replace `ghcr.io/nimbus-emulator/emulator:1.1.0` with the
   tag approved by your organization and pin its immutable digest for
   reproducibility. The image carries Go, Git/SSH, OpenTofu, and the Nimbus
   test engine; Terratest remains selected by your module's `go.mod`.
2. **Your test command.** Everything after `--` runs with the endpoint env
   vars set. Go suites: `go test ./... -v`. Python: `pytest tests/`. Shell
   smoke tests: `bash scripts/smoke.sh`. Any command that respects
   `AWS_ENDPOINT_URL` / `AZURE_ENDPOINT` / `GCP_ENDPOINT` (or the provider
   endpoint overrides — see `docs/testing.md`) works unchanged.
3. **Artifacts.** `--junit junit.xml` writes one `<testcase>` per emulated
   API request (failures on HTTP status ≥ 400), so you get per-request
   evidence even from non-Go tools. Point your platform's JUnit publisher at
   the same path. `--evidence` adds the session manifest, request/audit logs,
   topology diff, SARIF, and JUnit in one tar-gzip. If your test command emits
   its own JUnit file, publish both (most reporters accept a glob).
4. **Timeouts and cleanup.** `nimbus test --timeout 30m` (default) kills
   runaway children with exit code 124. Ephemeral state is deleted on exit;
   `nimbus reap` sweeps state leaked by force-killed runs if your CI
   hard-kills jobs.
5. **Terratest suites.** Go tests using `nimbus/terratest` (`nimbustest.New`)
   boot their own per-test instances and do not need the CLI wrapper at all —
   but running them under `nimbus test --junit` still adds request-log
   evidence. See `docs/testing.md`.
6. **Dependency cache.** The first run downloads the Go modules and provider
   plugins selected by your repository. Cache `GOMODCACHE`, `GOCACHE`, and
   `TF_PLUGIN_CACHE_DIR`, or point OpenTofu at an approved mirror for
   restricted networks. Do not put credentials in the image or evidence
   archive.

For a source-only environment without Docker, build
`cmd/nimbus` once and invoke the same `nimbus test --module ...`
contract directly. The image path is the default because it tests the exact
published runtime and needs no host toolchain.

## Conformance in CI

To gate on the emulator's own API conformance, add:

```bash
go test ./tests/conformance/...   # refreshes report.json and docs/conformance.md
```

Ops that require a Docker daemon (real RDS/AKS/Cloud SQL containers) are
skipped with a reason on Docker-less runners; the simulated paths always run.
