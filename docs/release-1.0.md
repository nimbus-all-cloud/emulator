# Nimbus 1.0 Release and Upgrade Guide

Nimbus `1.0.0` is the first stable release line. It promotes the enterprise
identity, governance, fidelity, distribution, and deployment work delivered
through the 0.x phases, and adds stable extensibility plus the final AWS
P4–P5 breadth tranche.

## Release inventory

- 77 registered services: 63 AWS, 7 Azure, and 7 GCP;
- a versioned public out-of-process plugin SDK and dynamic service discovery;
- durable events and signed, retryable webhooks;
- persistent OpenAPI 3.x generated mocks;
- explicit reviewed replay-to-conformance-fixture promotion;
- official Firestore gRPC compatibility and a Nimbus KMS gRPC compatibility
  API alongside the existing HTTP behavior;
- a 77-service conformance matrix with 300 passing operations, no failures,
  and four documented Docker-only skips;
- version `1.0.0` across health output, CLI, OpenAPI, dashboard/site packages,
  Helm, raw manifests, and image examples.

The detailed change record is in the repository [CHANGELOG](../CHANGELOG.md)
and the exact acceptance contract is in
[`docs/project/specs/releases/1.0.md`](project/specs/releases/1.0.md).

## Upgrade from 0.6

1. Back up the SQLite file or PostgreSQL database and any license/config
   secrets.
2. Pull the `1.0.0` image, or build it from the `apps/emulator/` context.
3. Stop the 0.6 process and start exactly one 1.0 replica first. Nimbus applies
   additive database migrations during startup.
4. Verify `/api/v1/ready`, `/api/v1/health`, `/api/v1/license`, the dashboard,
   and a representative provider request.
5. For PostgreSQL/HA deployments, roll out the remaining replicas only after
   the first is ready.

The upgrade does not rename or delete existing provider tables, resource
registry rows, users, tokens, workspaces, pods, chaos rules, sessions,
governance state, or fidelity captures. New plugin, event, webhook, mock, and
fixture tables are additive. The default remains open and backward compatible:
auth, plugins, commercial enforcement, chaos, and external integrations are
opt-in.

Use the immutable image tag in production:

```bash
docker run --name nimbus -p 1704:1704 \
  -v nimbus-data:/app/data \
  nimbus/emulator:1.0.0
```

For Compose, set `NIMBUS_IMAGE=nimbus/emulator:1.0.0`. For Helm, set
`image.tag=1.0.0` and keep the chart and application versions aligned.

## Compatibility notes

- The gateway still listens on one port and preserves existing HTTP, h2c, and
  gRPC routes.
- The 22 new AWS services expose documented, canonical local-development
  subsets; they do not claim complete AWS API parity.
- Region, AWS partition, workspace, service-toggle, Terraform registry, and
  pricing behavior apply to the new AWS registrations.
- Firestore uses the official `google.firestore.v1.Firestore` protobuf API.
  AWS has no public KMS gRPC protocol, so Nimbus exposes the documented custom
  `nimbus.aws.kms.v1.KMS` service for local integrations only.
- Plugin API `nimbus.plugin/v1` remains compatible throughout Nimbus 1.x.
- Webhook delivery is at least once; receivers must deduplicate delivery IDs.

## Source release verification

The final source gate passed on 2026-08-31:

- the complete Go test, vet, build, focused race, dashboard, public-site,
  conformance, OpenAPI, Helm, Compose, shell, and Linux cross-build matrices;
- a clean Docker test target and a `1.0.0` production image;
- the full authenticated packaged-runtime smoke on both SQLite and PostgreSQL
  16; and
- an in-place `0.6.0` to `1.0.0` SQLite upgrade that preserved an existing S3
  resource while applying the new additive extension migrations.

The PostgreSQL gate also created and served a persistent OpenAPI mock and
confirmed the event/webhook, mock, and conformance-fixture tables. Detailed
evidence and counts are maintained in the
[enterprise implementation status](enterprise-implementation-status.md).

## Rollback

Stop 1.0 before restoring a pre-upgrade database snapshot and the 0.6 image.
Do not run two release lines against the same database during rollback.
Because 1.0 migrations are additive, a short-lived binary rollback may still
start against the upgraded database, but snapshot restoration is the supported
way to guarantee the exact prior state.

Docker Hub/marketplace publication, customer-specific production sign-off,
and staffed commercial response commitments are external release operations;
they are not represented as completed by the source release.
