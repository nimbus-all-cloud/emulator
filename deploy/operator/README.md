# Nimbus Kubernetes operator

`nimbus-operator` is maintained in the Nimbus monorepo and released as the
dedicated `ghcr.io/nimbus-emulator/operator` image. It uses the Kubernetes
REST API directly, so the controller has no Kubernetes client dependency and
remains an independently testable Go module.

Install the four CRDs, create the credentials secret, and start the
namespace-scoped controller:

```bash
kubectl apply -f deploy/operator/manifests/crds.yaml
kubectl create secret generic nimbus-operator-credentials \
  --from-literal=endpoint=https://nimbus.example.com \
  --from-literal=token="$NIMBUS_ADMIN_SESSION"
kubectl apply -f deploy/operator/manifests/operator.yaml
kubectl apply -f deploy/operator/manifests/examples.yaml
```

The bearer value must identify a Nimbus administrator. A signed admin session
can select every workspace; a `nim_` API token remains bound to its own
workspace by design and can reconcile only that workspace's snapshots/chaos.
Use an external secret controller and rotate the value rather than committing
it to YAML.

The controller reconciles every ten seconds by default
(`NIMBUS_OPERATOR_RESYNC`):

- `NimbusInstance` server-side-applies a Deployment and Service. Kubernetes
  owner references remove them with the custom resource. Its optional
  `spec.logLevel` accepts `DEBUG`, `INFO`, `WARN`, or `ERROR` and defaults to
  `INFO`.
- `NimbusWorkspace` creates/updates/deletes a Nimbus workspace.
- `NimbusSnapshot` saves a state pod and may load it with the explicit admin
  force path.
- `NimbusChaosRule` creates/updates/deletes a workspace-local chaos rule and
  stores its Nimbus rule ID in status.

All resources use a finalizer and publish a `Ready` condition plus
`observedGeneration`. The controller is namespace-scoped and needs only the
Role in `operator.yaml`; deploy one per namespace when teams need independent
control planes.
