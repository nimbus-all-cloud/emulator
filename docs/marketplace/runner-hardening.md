# Marketplace runner hardening

Contract date: 2026-12-17. Egress, resource, isolation-evidence, and audit controls are mandatory and have no feature-flag disablement. `NIMBUS_MARKETPLACE_SANDBOX=off` remains a legacy Bubblewrap/gVisor selection bypass only; it never disables M1/M2 network or cgroup enforcement.

## Egress policy

Each validation derives exact destination host/port rules from the Nimbus endpoint, `registry.terraform.io:443`, an optional configured provider mirror, and comma-separated exact DNS names in `NIMBUS_MARKETPLACE_EGRESS_ALLOW`. Additional names use HTTPS port 443; wildcards, URLs, ports, CIDRs, and IP literals are rejected. The derived loopback Nimbus endpoint is the only IP-literal exception.

The Go HTTP/HTTPS CONNECT proxy resolves allowed names on each connection, rejects private, loopback, link-local, multicast, and other non-global destinations, and dials validated IPs while retaining the original HTTP Host and TLS SNI. Redirects receive a fresh policy decision. Nimbus replaces inherited proxy variables and sets HTTP, HTTPS, and Git proxy configuration explicitly.

The validation report's `egress` field records the policy mode, redacted host/port allow rules, enforcement state, and capability diagnostics. Direct egress and namespace forwarding must both be established before `Enforced` is true.

The runtime image pins `slirp4netns=1.3.3-r0` and `nftables=1.1.6-r1`. Every module stage enters a fresh Bubblewrap network namespace within the run. The namespace first enables loopback and installs an nftables output policy of DROP, allowing only loopback, established replies, and TCP to the Slirp gateway's run-scoped proxy port. Slirp attaches to the actual namespace child PID reported by Bubblewrap and must signal readiness before the engine starts. Direct DNS and other outbound protocols/ports remain blocked.

A derived loopback Nimbus URL is rewritten to the reserved `nimbus.marketplace.internal` alias to prevent client localhost proxy bypass; the proxy maps only that alias and derived port back to loopback. After firewall setup, a nested user namespace runs the engine as UID/GID 10001 with all capabilities dropped, preventing nftables tampering. Helper setup, early exit, readiness, and cleanup failures fail the stage. Missing user-namespace or accessible `/dev/net/tun` support fails closed.

Live privileged Linux container checks PASS for allowed proxy traffic, denied direct gateway traffic, and denied firewall-tamper attempts in network-only and full Bubblewrap modes. The container's production-UID run remains NOT-RUN because its TUN/namespace privilege boundary is unavailable to that UID; no strong production-UID runtime claim is made.

## Resource ceilings

`NIMBUS_MARKETPLACE_RUN_CPU_LIMIT` defaults to `1` positive core; `NIMBUS_MARKETPLACE_RUN_MEMORY_LIMIT` defaults to `1Gi` and accepts positive bytes or Ki/Mi/Gi/Ti quantities. `NIMBUS_MARKETPLACE_CGROUP_ROOT` defaults to `/sys/fs/cgroup` and must identify a clean delegated cgroup v2 root with both CPU and memory controllers.

A unique per-run cgroup receives `cpu.max` and `memory.max` before execution. Linux `CgroupFD` places each init, validate, plan, and show process atomically in that group, with descendants inherited. Cleanup uses `cgroup.kill` and removes the group. Missing delegation, write failures, invalid limits, and cleanup failures fail validation closed.

The report's `resources` field records configured ceilings, exact cgroup values, enforcement/capability state, and cleanup outcome. It contains no cgroup path or module input. Both the delegated root and `nimbus-marketplace` parent enable CPU/memory controllers before the run child is created. A privileged disposable Linux container verified atomic process membership and exact `cpu.max`/`memory.max` contents. Out-of-memory termination remains NOT-RUN.

## Kubernetes gVisor profile (M3)

The supported strong runtime is an **operator-installed gVisor `runsc` RuntimeClass**. Install and verify gVisor using the cluster/vendor procedure before deploying Nimbus. Nimbus does not ship a RuntimeClass, gVisor installer, privileged DaemonSet, or automatic runtime provisioning; Kata is outside this profile.

The ordinary Helm defaults remain unchanged. Opt in with the supplied profile:

```bash
helm upgrade --install nimbus deploy/helm/nimbus \
  --values deploy/helm/nimbus/values-marketplace-hardened.yaml
```

The profile is exactly `marketplace.hardenedRuntime.enabled=true`; the equivalent `--set marketplace.hardenedRuntime.enabled=true` is supported. It renders `runtimeClassName: runsc` and pod-level `securityContext.seccompProfile.type: RuntimeDefault`. The container continues to run as UID 10001 with a read-only root filesystem, `allowPrivilegeEscalation: false`, and all capabilities dropped. Custom pod or container seccomp profiles other than `RuntimeDefault` are rejected when this profile is enabled.

For helm-less installs, `deploy/k8s/deployment-marketplace-hardened.yaml` is a standalone hardened alternative to `deploy/k8s/deployment.yaml`; apply it **instead of** the base Deployment with the existing Service and PVC. Do not apply both Deployment files.

Before enabling validation, the operator must also provide:

- a writable cgroup v2 delegation at `NIMBUS_MARKETPLACE_CGROUP_ROOT` with CPU and memory controllers available and delegable to the Nimbus UID;
- an accessible `/dev/net/tun` and node policy permitting the user/network namespace operations used by Bubblewrap, Slirp, and nftables;
- node/kubelet support for the `runsc` handler and `RuntimeDefault` seccomp.

The runner probes Bubblewrap on every process's first validation and retains it whenever usable. If Bubblewrap is unavailable, read-only `/proc/version` identity and `/proc/self/status` seccomp probes must identify gVisor before the warning-free gVisor path is used. The redacted report then records `sandbox: "gvisor"` plus explicit kernel-boundary, disposable-workspace, and seccomp-filter evidence; raw proc contents are not retained. gVisor supplies the kernel boundary and the run remains disposable, while M1 default-deny egress and M2 cgroup ceilings remain mandatory. A gVisor identity without seccomp filter evidence produces an explicit RuntimeDefault diagnostic. Without Bubblewrap or verified gVisor, `auto` warns about the weaker filesystem boundary and `require` fails closed. Containerization alone never satisfies the in-container filesystem-isolation requirement.

Static/template verification:

```bash
ruby deploy/verify-marketplace-hardening.rb
helm lint deploy/helm/nimbus --values deploy/helm/nimbus/values-marketplace-hardened.yaml
helm template nimbus deploy/helm/nimbus \
  --values deploy/helm/nimbus/values-marketplace-hardened.yaml
ruby scripts/ci/verify-kubernetes-yaml.rb deploy/k8s/*.yaml
```

On a prepared cluster, verify the selected runtime and seccomp profile with:

```bash
kubectl get runtimeclass runsc
kubectl get pod -l app.kubernetes.io/name=nimbus \
  -o jsonpath='{.items[0].spec.runtimeClassName}{"\n"}{.items[0].spec.securityContext.seccompProfile.type}{"\n"}'
```

Live gVisor kernel/runtime validation is **NOT-RUN** in this environment. Static/template and deterministic unit checks do not establish a live strong-isolation claim.

## Provider mirror and lock reproducibility (M4)

Without `NIMBUS_MARKETPLACE_PROVIDER_MIRROR`, validation retains the public Terraform Registry provider behavior and records `provider_resolution.source=public_registry`, `reproducibility=disabled`, and `enforcement=unenforced`. There is no reproducibility feature flag.

To require reproducible provider resolution, configure both:

- `NIMBUS_MARKETPLACE_PROVIDER_MIRROR`: an absolute `https://` network mirror URL without credentials, query, or fragment, or a `file://` URL naming a clean absolute operator-mounted directory. Network mirrors are the only provider installation source and receive one derived HTTPS egress rule. Filesystem mirrors add no network rule and are read-only binds when Bubblewrap is active.
- `NIMBUS_MARKETPLACE_PROVIDER_LOCK`: a clean absolute path to a readable, non-symlink `.terraform.lock.hcl` regular file. The exact bytes are copied into each disposable workspace before init. Symlinked/unclean paths, missing or unreadable files, and mirror-without-lock configuration fail before execution.

Nimbus generates a minimal Terraform CLI configuration containing one `provider_installation` block with only `network_mirror` or `filesystem_mirror`; it does not add `direct`, exclusions, or Registry fallback. Init adds `-lockfile=readonly`, so missing selections, changed constraints, and checksum/lock drift fail at init instead of updating the lock. The canonical SHA-256 lock digest and safely parsed locked provider names, versions, and `h1:`/`zh:` checksums persist in `provider_resolution`. Mirror URLs, credentials, operator absolute paths, lock bytes, and module inputs are not persisted as report evidence.

### Offline lock generation and review

On a trusted preparation host with the exact module source and intended engine/platform, generate and review the lock before mirroring artifacts. Include every runtime platform needed; Nimbus's official Linux image normally needs `linux_amd64` (use the actual image architecture):

```bash
terraform init -backend=false -input=false
terraform providers lock -platform=linux_amd64
terraform providers mirror /srv/nimbus-provider-mirror
```

Review `.terraform.lock.hcl` for the exact provider source addresses and versions, then review every checksum. Populate the mirror only from the reviewed provider artifacts. A filesystem mirror uses Terraform's standard layout beneath its root, for example `registry.terraform.io/hashicorp/aws/5.100.0.json` index metadata and `registry.terraform.io/hashicorp/aws/terraform-provider-aws_5.100.0_linux_amd64.zip` artifacts (packed layout). A network mirror serves the equivalent provider index/version metadata and download endpoints below its configured HTTPS base URL. Provider mirroring does not mirror module source code; use the existing signed offline catalog or make the exact Registry module available separately.

Mount the mirror and lock through generic Helm values (the lock may share a read-only mount):

```yaml
marketplace:
  providerMirror: file:///mnt/provider-mirror
  providerLockFile: /mnt/provider-config/.terraform.lock.hcl
extraVolumes:
  - name: provider-mirror
    hostPath: {path: /srv/nimbus-provider-mirror}
  - name: provider-config
    hostPath: {path: /srv/nimbus-provider-config}
extraVolumeMounts:
  - {name: provider-mirror, mountPath: /mnt/provider-mirror, readOnly: true}
  - {name: provider-config, mountPath: /mnt/provider-config, readOnly: true}
```

For a network mirror set `marketplace.providerMirror=https://mirror.example/providers` and mount only the lock. The chart rejects a mirror without `marketplace.providerLockFile`.

Run the same validation twice with the same reviewed lock and a shared `TF_PLUGIN_CACHE_DIR`, once to populate the cache from the mirror and again to exercise cached/mirror resolution. Compare the `provider_resolution` objects: mirror type, canonical lock digest, and sorted locked providers/checksums must match. Cache population must still come only from the selected mirror and readonly init remains active on both runs.

Deterministic fake-engine tests cover both mirror types, exact CLI configuration, readonly arguments, stable digests/evidence, and repeated shared-cache runs. Live real-provider download and out-of-memory behavior are **NOT-RUN** in this environment.
