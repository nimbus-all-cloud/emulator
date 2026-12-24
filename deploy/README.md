# Deploying Nimbus on Kubernetes

Nimbus ships a **Helm chart** (`helm/nimbus`, recommended), **raw manifests**
(`k8s/`), and an optional namespace-scoped **Kubernetes operator** with four
v1alpha1 CRDs.

## Helm (recommended)

```bash
helm install nimbus deploy/helm/nimbus \
  --set image.tag=1.0.1
```

Defaults: one replica, embedded SQLite on a 1 Gi PVC, ClusterIP service,
readiness on `/api/v1/ready`, liveness on `/api/v1/health`, and a non-root
security context. The all-in-one dashboard is enabled by default. Disable it
only for an emergency recovery run with:

```bash
helm upgrade --install nimbus deploy/helm/nimbus \
  --set image.tag=1.0.1 \
  --set dashboard.enabled=false
```

This sets `NIMBUS_DASHBOARD_ENABLED=0`; authentication and authorization still
apply because the value controls presentation only. See
[`helm/nimbus/values.yaml`](helm/nimbus/values.yaml) for every knob and
`helm/nimbus/templates/NOTES.txt` for the post-install summary.

### Log verbosity

The chart defaults `logging.level` to `INFO`. Select `DEBUG`, `INFO`, `WARN`,
or `ERROR`; the template rejects unsupported values before deployment:

```bash
helm upgrade --install nimbus deploy/helm/nimbus \
  --set image.tag=1.0.1 \
  --set logging.level=DEBUG
kubectl logs -f deployment/nimbus
```

Changing the value updates `NIMBUS_LOG_LEVEL` and rolls the pod. DEBUG request
summaries exclude query strings, headers, and bodies. For a first authenticated
start at ERROR, supply `auth.adminPassword` or `auth.existingSecret`; the
generated-password bootstrap warning is correctly filtered at that level.

### Product telemetry (strict opt-in)

Product-usage telemetry is disabled by default and is independent of
Prometheus/OTLP. To opt in, configure a safe HTTPS collector; put an optional
bearer token in a Secret rather than inline values:

```bash
kubectl create secret generic nimbus-telemetry \
  --from-literal=token='collector-token'
helm upgrade --install nimbus deploy/helm/nimbus \
  --set usageTelemetry.enabled=true \
  --set usageTelemetry.endpoint=https://telemetry.example.com/v1/nimbus \
  --set usageTelemetry.token.existingSecret=nimbus-telemetry
```

The template refuses an enabled configuration without an endpoint. The
authenticated Settings page and `GET /api/v1/telemetry` show the exact
aggregate payload/policy but cannot opt the deployment in. See the
[observability guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/observability.md).

### Signed private/offline module catalog

Mount the reviewed catalog, public key, and relative module source trees from
a PVC (or another read-only volume) and use a values file such as:

```yaml
marketplace:
  historyRetention: 2160h
  catalog:
    file: /etc/nimbus-catalog/catalog.json
    publicKeyFile: /etc/nimbus-catalog/public.key
    mode: offline
extraVolumes:
  - name: module-catalog
    persistentVolumeClaim:
      claimName: nimbus-module-catalog
extraVolumeMounts:
  - name: module-catalog
    mountPath: /etc/nimbus-catalog
    readOnly: true
```

Install with `-f private-catalog-values.yaml`. Helm rejects missing,
conflicting, or orphaned key/catalog values and refuses `offline` without a
catalog. Nimbus then verifies the Ed25519 signature, expiry, path confinement,
symlink policy, and every source-tree digest before readiness. Provider plugin
mirrors and dependency locks remain separate requirements for disconnected
plans; see the [Marketplace guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/module-marketplace.md).

### Hardened Marketplace runtime (gVisor)

After a cluster operator installs and verifies the gVisor `runsc` RuntimeClass,
opt in with:

```bash
helm upgrade --install nimbus deploy/helm/nimbus \
  --values deploy/helm/nimbus/values-marketplace-hardened.yaml
```

This sets `marketplace.hardenedRuntime.enabled=true`, selects
`runtimeClassName: runsc`, and applies pod-level `RuntimeDefault` seccomp while
retaining non-root execution, no privilege escalation, and all capabilities
dropped. Nimbus does not install a RuntimeClass or runtime provisioning
workload. Inconsistent custom seccomp settings are rejected. Marketplace
validation additionally requires delegated cgroup v2 CPU/memory controllers,
accessible `/dev/net/tun`, and compatible namespace node policy. See
[`docs/marketplace/runner-hardening.md`](../docs/marketplace/runner-hardening.md)
for prerequisites and verification. Static/template checks are automated;
live gVisor validation requires a prepared cluster.

### Public documentation link

The image contains the gated operational dashboard, while the landing/docs
site is deployed separately. Point documentation redirects (and enabled
dashboard documentation links) at that deployment:

```bash
helm upgrade --install nimbus deploy/helm/nimbus \
  --set publicSiteURL=https://www.nimbus.example
```

This sets `NIMBUS_SITE_URL`; `/docs/*` redirects to the corresponding public
route. Leave it empty to use the GitHub documentation fallback.

### Shared PostgreSQL (horizontally scalable)

Replicas are only stateless when state lives in Postgres
([scaling guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/scaling.md)):

```bash
kubectl create secret generic nimbus-database \
  --from-literal=database-url='postgres://nimbus:s3cret@postgres:5432/nimbus?sslmode=require'

helm install nimbus deploy/helm/nimbus \
  --set postgres.external.enabled=true \
  --set postgres.external.existingSecret=nimbus-database \
  --set replicaCount=3 \
  --set autoscaling.enabled=true
```

With `postgres.external.enabled=true` the chart skips the PVC, wires
`DATABASE_URL` from the Secret (`postgres.external.url` inline or
`existingSecret`/`existingSecretKey`), and drops the `Recreate` strategy.
With embedded SQLite, keep `replicaCount: 1` — the chart forces
`strategy: Recreate` so rollouts never run two writers on the RWO volume.

### Signed license and enforcement

Enforcement is `off` by default for backward-compatible upgrades. Mount the
license, start with `warn`, then switch to `enforce` after checking status
([licensing guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/licensing.md)):

```bash
kubectl create secret generic nimbus-license --from-file=license.json=./license.json
helm upgrade nimbus deploy/helm/nimbus \
  --set license.existingSecret=nimbus-license \
  --set license.enforcement=warn
```

The chart mounts it, sets `NIMBUS_LICENSE_FILE` and the selected policy; check
`GET /api/v1/license` for effective features, cap, grace and read-only state.

### Signed air-gap profile

After loading images from a verified offline bundle:

```bash
helm upgrade --install nimbus ./nimbus-1.0.1.tgz \
  --set image.tag=1.0.1 --set airgap.enabled=true \
  --set license.existingSecret=nimbus-license
```

Air-gap mode requires the Secret, forces `imagePullPolicy: Never`, enforcement
and `NIMBUS_OFFLINE=1`. Apply an enclave-specific NetworkPolicy for the exact
internal PostgreSQL/IdP/SIEM/OTLP dependencies you allow. See
[Signed air-gap installation](https://github.com/nimbus-all-cloud/site/blob/main/docs/airgap.md).

## Raw manifests (no Helm)

```bash
kubectl apply -f deploy/k8s/pvc.yaml -f deploy/k8s/service.yaml \
  -f deploy/k8s/deployment.yaml
```

Ships `Deployment` + `Service` + `PersistentVolumeClaim` (single replica,
SQLite) with the dashboard enabled. For operator-installed gVisor, replace the
last argument with `deploy/k8s/deployment-marketplace-hardened.yaml`; it selects
`runsc` and `RuntimeDefault` without adding runtime provisioning.
Change `NIMBUS_DASHBOARD_ENABLED` to `0` only for an emergency recovery/headless run.
Set `NIMBUS_LOG_LEVEL` in `k8s/deployment.yaml` to change verbosity, and edit
the same manifest to uncomment the `DATABASE_URL` /
`NIMBUS_LICENSE_FILE` env blocks for Postgres or licensing.

## Operator (optional)

The chart installs the CRDs and can start the controller in the release
namespace:

```bash
helm upgrade --install nimbus deploy/helm/nimbus \
  --set operator.enabled=true \
  --set operator.credentials.existingSecret=nimbus-operator-credentials
```

The existing Secret must contain `endpoint` and `token`. The operator
reconciles `NimbusInstance`, `NimbusWorkspace`, `NimbusSnapshot`, and
`NimbusChaosRule` resources, publishes conditions/status, and uses finalizers
for Nimbus-side cleanup. A multi-replica `NimbusInstance` must reference a
PostgreSQL Secret. Raw CRDs, RBAC/deployment, and examples live in
[`operator/`](operator/).

See [Kubernetes Operator](https://github.com/nimbus-all-cloud/site/blob/main/docs/kubernetes-operator.md) for install,
credentials, CRD contracts, RBAC, and current v1alpha1 limits.
