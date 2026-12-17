# Nimbus 1.2.1 Design Partner Onboarding Guide

**Target Release:** `1.2.1`
**Program Status:** Internal validation; no active enrollment
**Artifact Status:** Signed emulator image and verified multi-platform CLI archives published

Cohort activation remains gated by RR-5 through RR-7. The commands below use
immutable release artifacts; do not substitute mutable registry tags.

## 1. Pinned release quickstart

Run the signed multi-architecture emulator image by digest:

```bash
export NIMBUS_IMAGE='ghcr.io/nimbus-all-cloud/emulator@sha256:53cb1f974133bb6e7e7d259dc4124cd8803cce0ae7d5facd3332c554b3f7ad9a'
export NIMBUS_ADMIN_PASSWORD='replace-with-a-local-password'
docker volume create nimbus-data
docker run -d --name nimbus --restart unless-stopped \
  -p 127.0.0.1:1704:1704 -p 127.0.0.1:1705:1705 \
  -e NIMBUS_ADMIN_PASSWORD -v nimbus-data:/app/data "$NIMBUS_IMAGE"
```

- **Dashboard:** Open <http://localhost:1704/dashboard> and sign in as `admin`
  with the configured local password.
- **SDK proxy:** Route local AWS, Azure, or GCP clients to
  `http://127.0.0.1:1705` with non-production credentials.
- **State:** The named volume contains disposable local emulator state.

The published emulator release evidence, including its keyless-signing job,
is at <https://github.com/nimbus-all-cloud/emulator/actions/runs/47240137262>.
The digest above was independently resolved from the registry on 2026-12-17.

## 2. CLI archives and checksums

Download the archive for your platform and `SHA256SUMS` from
<https://github.com/nimbus-all-cloud/cli/releases/tag/v1.2.1>. Available
archives are `nimbus_1.2.1_linux-amd64.tar.gz`,
`nimbus_1.2.1_linux-arm64.tar.gz`, `nimbus_1.2.1_darwin-amd64.tar.gz`, and
`nimbus_1.2.1_darwin-arm64.tar.gz`.

```bash
# Run in the directory containing the downloaded archives and SHA256SUMS.
shasum -a 256 -c SHA256SUMS
# Linux may use: sha256sum -c SHA256SUMS
tar -xzf nimbus_1.2.1_darwin-arm64.tar.gz  # select your platform
./nimbus_1.2.1_darwin-arm64/nimbus --help
```

## 3. Validation workflows

| Track | Workflow | Validation guidance |
| :--- | :--- | :--- |
| AWS Terraform / OpenTofu | Exercise S3, DynamoDB, Lambda, or VPC | Set `AWS_ENDPOINT_URL=http://127.0.0.1:1705`; use disposable test configuration |
| Azure infrastructure | Exercise Resource Manager or VNet behavior | Use the documented Azure endpoint configuration and non-production settings |
| GCP Cloud Run / Storage | Exercise GCS or Pub/Sub behavior | Use the documented emulator endpoint configuration |
| Terratest | Run an isolated test harness | Use `github.com/nimbus-all-cloud/emulator/terratest` at `v1.2.1` |
| Chaos and resilience | Inject latency or jitter | Use the dashboard or `nimbus chaos inject --latency=250ms` |

## 4. Sanitized feedback

- **General feedback:** Use [Beta Feedback](https://github.com/nimbus-all-cloud/emulator/issues/new?template=beta_feedback.yml).
- **Compatibility discrepancies:** Use [Compatibility Report](https://github.com/nimbus-all-cloud/emulator/issues/new?template=compatibility_report.yml).
- **Security vulnerabilities:** Follow the private disclosure policy in [SECURITY.md](../SECURITY.md).

Include the release version and immutable image digest. Never include
production passwords, real cloud credentials, unredacted Terraform state, or
customer proprietary data.
