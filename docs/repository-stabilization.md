# Repository stabilization record

**Status:** complete on 2026-09-13. This is an internal engineering record;
it is not a release announcement or a promise that an image has been
published.

## Purpose

Phase 0 establishes a reproducible source boundary before external beta work.
It records what was verified locally, names the canonical repository layout,
and prevents a source reorganization from being confused with Docker Hub,
GitHub Release, or customer-beta publication.

## Integration boundary

The post-1.0 source integration is represented by commit
`662c6652f429e38d564cda7b5421f0d4211b1d9a` (`NB-fd12a2 (#35)`). At the
Phase 0 review point, the checked-out branch, `master`, and `origin/master`
resolved to that same commit and the worktree was clean.

The already-shared integration commit is intentionally left intact. Splitting
or rewriting its history would make the published integration boundary less
auditable and is not part of stabilization.

## Canonical layout

| Area | Canonical owner |
|------|-----------------|
| Emulator gateway, CLI, embedded dashboard, test runner, and provider implementations | `apps/emulator/` |
| Public landing site and end-user documentation | `apps/site/` |
| Helm chart, Kubernetes manifests, and operator | `deploy/` |
| Distribution, air-gap, SBOM, and licensing assets | `distribution/` |
| Private engineering, release, and program records | `docs/` |
| Reusable CI and user examples | `examples/` |

There are no legacy top-level emulator, dashboard, or site source trees in
the canonical layout. The two historical dashboard screenshots that were once
at repository root are not tracked at this boundary and have no repository
references, so they are not a build or documentation dependency.

## Completed source gates

The following checks passed against the committed `1.0.1` source boundary on
2026-09-13:

- `make layout-check docs-check release-check compose-check helm-check manifests-check`;
- `docker build --target test -t nimbus/emulator:phase0-test apps/emulator`
  (full Go suite, embedded dashboard tests, and dashboard production build);
- `docker build -t nimbus/site:phase0-test apps/site`; and
- `docker build -t nimbus/operator:phase0-test deploy/operator`;
- a production emulator image build followed by
  `scripts/verify-test-runner.sh`, which verified the bundled Go, OpenTofu,
  Terraform compatibility alias, Terragrunt, JUnit, and evidence path;
- the real bundled Terratest S3 example through init, apply, assertion, and
  destroy; and
- an isolated authenticated packaged-runtime smoke on host port `18704`,
  including dashboard deep links, proxy-backed provider lifecycle, Terraform
  preflight/import diagnostics, sessions/evidence, and cleanup.

The exact emulator runtime and bundled-test verification commands are recorded
in [the 1.0.1 release guide](release-1.0.1.md). They remain required whenever
a new image digest is proposed; passing them does not certify a published
artifact.

## Explicit non-goals

Phase 0 does **not**:

- publish or tag an image, push an image to Docker Hub, sign an artifact, or
  create a GitHub Release;
- change repository visibility or move internal engineering records into the
  public site; or
- recruit, contact, or enroll external beta participants.

Those actions need their own approvals and use the protected release workflow.

## Next: source-side beta readiness

[The beta program guide](beta-program.md) and its issue forms define the
repository-side process for Phase 2. The program remains **prepared, not
active** until a signed beta image, clean-machine onboarding verification, and
an approved external launch decision exist.
