# Nimbus Emulator

**Nimbus** is a self-contained, all-in-one emulator for **AWS, Azure, and GCP**
for local development and CI. No cloud account, no credentials, no egress —
point your SDKs/CLIs at the emulator and everything runs on your machine.

This image (`nimbus/emulator`, multi-arch `linux/amd64` + `linux/arm64`)
provides:

- **77 emulated services** — 63 AWS, 7 Azure, 7 GCP
- **Authenticated operational dashboard** on host port `1704`
- **Automatic provider SDK/CLI proxy** on host port `1705` (AWS, Azure, GCP)
- **Terraform/OpenTofu module marketplace** with Terragrunt execution support
- **Server-only operation**: run Terratest suites on your own CI runner against
  this emulator service
- **Persistence**: SQLite by default; optional PostgreSQL profile
- **Signing**: keyless cosign signatures attached at publish time (see the
  immutable digest printed by the publishing step)

## Quick start

```bash
docker run --name nimbus -d \
  -p 1704:1704 -p 127.0.0.1:1705:1705 \
  -e NIMBUS_ADMIN_PASSWORD='choose-a-local-admin-password' \
  -v nimbus-data:/app/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  nimbus/emulator:1.0.1
```

Or, from a checkout, launch via Nx:

```bash
npx nx run emulator:publish   # build + push (registry auth required, see below)
```

Docker Compose is also supported: create `apps/emulator/.env` with
`NIMBUS_ADMIN_PASSWORD`, then `docker compose [] up -d` and open
`http://localhost:1704/dashboard`.

> On a brand-new database where `NIMBUS_ADMIN_PASSWORD` was omitted, Nimbus
> generates an admin password and prints it **once** in the logs —
> `docker compose logs emulator`.

## Point cloud SDKs at the emulator

Use the automatic proxy on **port 1705** (dummy credentials, no real cloud
access):

```bash
# AWS
export AWS_ACCESS_KEY_ID=nimbus AWS_SECRET_ACCESS_KEY=nimbus AWS_REGION=us-east-1
aws --endpoint-url http://127.0.0.1:1705 s3 mb s3://demo
```

Prefer a persistent AWS CLI profile over environment variables? Create or
update the `nimbus` profile in `~/.aws/credentials` and `~/.aws/config` with
`aws configure` (interactive) or `aws configure set` (scriptable); re-running
either command updates the stored values in place:

```bash
aws configure --profile nimbus   # prompts for each value
# or:
aws configure set aws_access_key_id nimbus --profile nimbus
aws configure set aws_secret_access_key nimbus --profile nimbus
aws configure set region us-east-1 --profile nimbus

aws --profile nimbus --endpoint-url http://127.0.0.1:1705 s3 mb s3://demo
```

```bash
# Azure
az storage account list --endpoint http://127.0.0.1:1705

# GCP
gcloud --endpoint http://127.0.0.1:1705 storage buckets create gs://demo
```

Port `1704` is the protected **control plane** (dashboard + admin API) and
must never be used as an SDK/CLI endpoint; the proxy on `1705` handles SDK
traffic and injects provider-only ephemeral credentials. For shared/CI
setups, create a scoped API token in **Settings → API Tokens** and run
`nimbus proxy`.

## Validate Terraform modules

Run your existing Terratest suite with Go and Terraform/OpenTofu installed,
and point `AWS_ENDPOINT_URL` (or the equivalent Azure/GCP setting) at a running
Nimbus emulator. The emulator image is server-only and does not execute mounted
repository code.

The dashboard's **Marketplace** validates vendor-controlled AWS/Azure/GCP
module catalogs (opinionated plan-only validation, never applies
infrastructure). See `apps/site/docs` in the source repository for the full
marketplace and testing guides.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `NIMBUS_ADMIN_PASSWORD` | generated | Initial dashboard `admin` password |
| `NIMBUS_REGISTRY` | `docker.io` | Registry used by the publish target |
| `NIMBUS_EMULATOR_IMAGE` | `nimbus/emulator` | Full image reference to publish |

## License

Apache-2.0. See the [LICENSE](https://github.com/nimbus-dev/nimbus) in the
source repository.
