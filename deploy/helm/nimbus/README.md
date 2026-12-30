# Nimbus Helm chart

Deploys the [Nimbus](https://github.com/nimbus-emulator/nimbus) unified
AWS/Azure/GCP emulator gateway and admin dashboard on Kubernetes. A single
container serves the dashboard, the admin API, and the provider gateway on
port `1704`; state lives in embedded SQLite on a PersistentVolumeClaim, or in
an external PostgreSQL for horizontally scaled, stateless replicas.

## Prerequisites

- Kubernetes 1.25+
- Helm 3.10+
- A default StorageClass when `persistence.enabled=true` (the default)
- External PostgreSQL 14+ when `postgres.external.enabled=true`
- Operator-installed gVisor `runsc` RuntimeClass when `marketplace.hardenedRuntime.enabled=true`

## Install

The chart is currently distributed from this repository (an OCI-published
chart is planned); install from a checkout:

```bash
git clone https://github.com/nimbus-emulator/nimbus.git
helm install nimbus nimbus/deploy/helm/nimbus -n nimbus --create-namespace
```

Then reach the dashboard through a port-forward:

```bash
kubectl -n nimbus port-forward svc/nimbus 1704:1704
# open http://localhost:1704/dashboard
```

The generated initial `admin` password is printed once in the pod logs on a
fresh install (`kubectl -n nimbus logs deploy/nimbus | grep -i password`).

## Uninstall

```bash
helm uninstall nimbus -n nimbus
```

The PVC is retained by default; delete it manually to wipe state:
`kubectl -n nimbus delete pvc -l app.kubernetes.io/instance=nimbus`.

## Key values

| Value | Default | Purpose |
|-------|---------|---------|
| `image.repository` / `image.tag` | `ghcr.io/nimbus-emulator/emulator` / chart `appVersion` | Emulator image |
| `replicaCount` | `1` | Pod replicas — keep `1` with embedded SQLite |
| `persistence.enabled` | `true` | SQLite PVC (disabled automatically with external PostgreSQL) |
| `persistence.size` | `1Gi` | PVC size |
| `postgres.external.enabled` | `false` | Use external PostgreSQL; pods become stateless |
| `postgres.external.url` | `""` | Connection URL (chart-managed Secret, or bring your own via `existingSecret`) |
| `autoscaling.enabled` | `false` | HPA — **requires** `postgres.external.enabled=true` |
| `service.type` / `service.port` | `ClusterIP` / `1704` | Gateway service |
| `ingress.enabled` | `false` | Ingress with optional TLS; terminate TLS here for remote access |
| `dashboard.enabled` | `true` | Set `false` only for an emergency headless rollback |
| `logging.level` | `INFO` | Runtime verbosity |
| `marketplace.historyRetention` | `2160h` | Marketplace validation evidence retention |
| `marketplace.catalog.*` | empty | Optional self-contained signed catalog (private/offline) |
| `marketplace.hardenedRuntime.enabled` | `false` | Opt in to operator-installed gVisor `runsc` plus pod `RuntimeDefault` seccomp |
| `license.existingSecret` / `license.enforcement` | `""` / `off` | Signed tier license; `warn` then `enforce` for commercial rollouts |
| `airgap.enabled` | `false` | Disconnected profile: forces pull-policy `Never` and license enforcement |
| `operator.enabled` | `false` | Also install the namespace-scoped Nimbus operator (`ghcr.io/nimbus-emulator/operator`) |
| `usageTelemetry.enabled` | `false` | Strictly opt-in anonymized usage telemetry |
| `env` / `extraVolumes` / `extraVolumeMounts` | `[]` | Extra environment and mounts (catalogs, SAML metadata, trust material) |

The full set with inline documentation is in [`values.yaml`](values.yaml).

## Topology notes

- **Embedded SQLite (default):** one replica, state on the PVC. Do not scale
  out — enable external PostgreSQL first.
- **External PostgreSQL:** stateless replicas, safe for `replicaCount > 1` and
  HPA. See [scaling.md](https://github.com/nimbus-all-cloud/site/blob/main/docs/scaling.md).
- **Exposure:** Nimbus is a testing tool speaking plain HTTP. Keep the Service
  cluster-internal; when exposing it, terminate TLS at the Ingress and
  restrict access. See [kubernetes-operator.md](https://github.com/nimbus-all-cloud/site/blob/main/docs/kubernetes-operator.md)
  for the operator-managed alternative.

## Upgrading

```bash
helm upgrade nimbus nimbus/deploy/helm/nimbus -n nimbus
```

The Deployment rolls automatically; SQLite state persists on the PVC and
PostgreSQL state is untouched. Check the [CHANGELOG](../../../CHANGELOG.md)
before crossing minor versions.
