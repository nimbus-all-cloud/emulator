# Azure Emulation — Integration Notes

Package `internal/azure` implements SPEC §6 (all 7 Azure services). Entry
point: `func Services(d gateway.Deps) []gateway.Service` in `services.go`.
Registration happens in `cmd/server/registry.go` (owned by the integration
agent) via `services = append(services, azure.Services(deps)...)`.

## Services (order in the slice)

| # | `Name()` | Resource types (registry) | Tables (first = primary, addendum A) |
|---|----------|---------------------------|--------------------------------------|
| 1 | `resourcegroups` | `resource_group` | `azure_resource_groups` |
| 2 | `keyvault` | `vault` | `azure_keyvaults`, `azure_kv_secrets`, `azure_kv_keys` |
| 3 | `network` | `vnet`, `nsg` | `azure_vnets`, `azure_nsgs` |
| 4 | `containerregistry` | `registry` | `azure_registries` |
| 5 | `functions` | `function_app` | `azure_function_apps` |
| 6 | `aks` | `aks_cluster` | `azure_aks_clusters` |
| 7 | `blob` (data plane) | `container` | `azure_blob_containers`, `azure_blobs`, `azure_blob_blocks` |

Every primary table follows the addendum-A convention: `name TEXT PRIMARY
KEY`, `region`, `attributes` (full canonical ARM JSON), `created_at`,
`updated_at` (plus `resource_group` where ARM-scoped). All list operations
source from these tables, so minimal rows inserted by terraform import
(`azurerm_resource_group`, `azurerm_storage_container` → `azure_blob_containers`,
`azurerm_key_vault` → `azure_keyvaults`) appear on GET/LIST immediately.

## Routing notes

- ARM control plane: `/subscriptions/{sub}/resourceGroups/{rg}/providers/{NS}/{type}/{name}`
  with any `api-version` (never validated). Both `resourceGroups` and
  lowercase `resourcegroups` segment casings are accepted. Default
  subscription: `00000000-0000-0000-0000-000000000000`.
- Control-plane PUT auto-creates a missing parent resource group (emulator
  leniency, logged) — keyvault, network, acr, functions, aks.
- Blob data plane is a **separate service** (`blob`): path-style
  `/{container}/{blob}` with `x-ms-*` headers, `?restype=container`,
  `?comp=list|block|blocklist|metadata`. Wire format is Azure Storage XML
  (`EnumerationResults`, `Error`), block-blob upload via staged blocks
  (`comp=block` + `comp=blocklist` commit) is supported.
- Key Vault data plane is path-style `/vaults/{vault}/secrets/{name}[/{version}]`
  and `/vaults/{vault}/keys/...` (reachable via the `/azure/` prefix or the
  `azure.localhost` host). Host-per-vault URLs (`{vault}.vault.azure.net`)
  are NOT routed — the gateway's longest-pattern probe would send
  `/secrets/...` to the blob catch-all; the path-style form is the supported
  endpoint.
- ACR data plane: `GET /acr/v1/_catalog`, `GET /acr/v1/{repo}`,
  `GET /acr/v1/{repo}/_tags` (minimal, reads the first registry).
- Function invoke: `POST .../sites/{app}/functions/{fn}/invoke`; the trigger
  is auto-registered on first invoke (leniency).
- Blob catch-all patterns use short wildcard names (`/{a}`, `/{a}/{b...}`)
  deliberately so the router's longest-pattern probing always prefers the
  `/vaults/...` and `/acr/v1/...` prefixes over a would-be container named
  `vaults`/`acr`.

## Docker behavior (SPEC §8.2)

- **functions**: Docker + configured image (`properties.image` or
  `linuxFxVersion: "DOCKER|<image>"`) → container started (`nimbus-func-<app>`,
  port 80 published); invoke is proxied to the container with a simulated-200
  fallback. Otherwise `"simulated": true` in attributes.
- **aks**: Docker → privileged `rancher/k3s:v1.34.1-k3s1` child
  (`nimbus-aks-<name>`, 6443 published). `apiServerEndpoint` is recorded as
  real only after the in-container `/readyz` healthcheck passes. The image is
  overridable with `NIMBUS_K3S_IMAGE`; exit/unhealthy/timeout details are
  logged, the failed child is removed, and AKS remains usable through the fake
  `*.azmk8s.io` simulated endpoint with `provisioningState: Succeeded`.
  `POST .../managedClusters/{name}/listClusterUserCredential` returns a
  kubeconfig (simulated token).
- AKS implements the app-scoped resource-deletion lifecycle: native ARM,
  dashboard single-delete, and dashboard select-all all remove the K3s child
  and the workspace-scoped `azure_aks_clusters` row before registry cleanup.
  Teardown failure is surfaced and leaves state available for retry.
- Azure Functions implements the same lifecycle for function apps configured
  with a persistent custom-image child; simulated apps still clear their ARM
  primary row before registry cleanup.
- The embedded Azure base provides the provider fallback for all other
  Dashboard deletions: Blob containers cascade blobs/blocks, Key Vaults
  cascade secrets/keys, and resource groups, VNets, NSGs, and registries clear
  their workspace-scoped primary rows before canonical registry cleanup.

## Registry / cost / dashboard

- `RegisterResource` on every create, `DeregisterResource` on every delete;
  `attributes` always carries the full canonical ARM JSON.
- Pricing keys follow `{service}.{type}`, e.g. `blob.container`,
  `resourcegroups.resource_group`, `keyvault.vault`, `network.vnet`,
  `network.nsg`, `containerregistry.registry`, `functions.function_app`,
  `aks.aks_cluster`.

## Migrations

`azure/<service>/001_init` per service (7 total), dual-dialect
(SQLite `BLOB` / Postgres `BYTEA` for blob payloads, resolved from
`Store.Dialect()` inside `Migrations()`).

## Auth

Any credential/SAS/connection string/api-version is accepted; never rejected
(SPEC §3.4).
