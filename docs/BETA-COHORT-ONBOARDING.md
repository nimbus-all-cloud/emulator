# Nimbus Beta Program: Design Partner Onboarding Guide

**Cohort Target:** 5–10 Design Partner Teams  
**Target Image Release:** `ghcr.io/nimbus-emulator/emulator:1.2.0`  
**Immutable Digest:** `ghcr.io/nimbus-emulator/emulator@sha256:bd434e6b2b3b172b198889f0d96a30841cb34794d7d73ba5d9aeeb35b2ae8912`  
**Program Status:** Active Enrollment & Validation

---

## 1. Quickstart & Deployment Instructions for Participants

Participants can evaluate Nimbus using Docker, Docker Compose, or prebuilt binaries.

### Option A: Standard Docker Run (Recommended)
Run the all-in-one emulator container with both the management dashboard (port `1704`) and authenticated SDK proxy (port `1705`):

```bash
docker run -d \
  --name nimbus-beta \
  -p 1704:1704 \
  -p 1705:1705 \
  -e NIMBUS_ADMIN_PASSWORD=change-me-locally \
  ghcr.io/nimbus-emulator/emulator@sha256:bd434e6b2b3b172b198889f0d96a30841cb34794d7d73ba5d9aeeb35b2ae8912
```

- **Dashboard UI:** Open [http://localhost:1704/dashboard/](http://localhost:1704/dashboard/) (Default login: `admin` / `change-me-locally`).
- **SDK Proxy Endpoint:** Route AWS / Azure / GCP clients to `http://localhost:1705`.

### Option B: Local CLI Installation
Download the pinned multi-platform prebuilt binary matching your architecture:
- **macOS Apple Silicon:** `https://github.com/nimbus-emulator/nimbus/releases/download/v1.2.0/nimbus_1.2.0_darwin_arm64.tar.gz`
- **macOS Intel:** `https://github.com/nimbus-emulator/nimbus/releases/download/v1.2.0/nimbus_1.2.0_darwin_amd64.tar.gz`
- **Linux x86_64:** `https://github.com/nimbus-emulator/nimbus/releases/download/v1.2.0/nimbus_1.2.0_linux_amd64.tar.gz`
- **Linux ARM64:** `https://github.com/nimbus-emulator/nimbus/releases/download/v1.2.0/nimbus_1.2.0_linux_arm64.tar.gz`

Or via Homebrew:
```bash
brew tap nimbus-emulator/tap
brew install nimbus
```

---

## 2. Participant Validation Workflows

Each design partner should validate at least one of the following workload tracks:

| Track | Workflow | Commands / Validation |
| :--- | :--- | :--- |
| **Track 1: AWS Terraform / OpenTofu** | Test local S3, DynamoDB, Lambda, VPC with AWS Provider | Set `AWS_ENDPOINT_URL=http://localhost:1705`<br>`terraform init && terraform apply` |
| **Track 2: Azure Infrastructure** | Validate Resource Manager & VNet | Set `ARM_ENDPOINT=http://localhost:1705`<br>`terraform apply` |
| **Track 3: GCP Cloud Run & Storage** | Validate GCS and Pub/Sub | Set `STORAGE_EMULATOR_HOST=http://localhost:1705` |
| **Track 4: In-Process Terratest** | In-process test harness in CI pipelines | Use `github.com/nimbus-emulator/nimbus/terratest` in Go tests |
| **Track 5: Chaos & Resilience** | Latency and packet jitter injection | Inject delay via dashboard or CLI: `nimbus chaos inject --latency=250ms` |

---

## 3. Feedback & Bug Reporting

Submit reports via GitHub Issues:
- **General Feedback & Usability:** Use [Beta Feedback](https://github.com/nimbus-emulator/nimbus/issues/new?template=beta_feedback.yml).
- **Protocol / API Discrepancies:** Use [Compatibility Report](https://github.com/nimbus-emulator/nimbus/issues/new?template=compatibility_report.yml).
- **Security Vulnerabilities:** Follow the private disclosure policy in [SECURITY.md](../SECURITY.md).

> **Privacy Guardrail:** Never include production passwords, real cloud credentials, unredacted Terraform state files, or customer proprietary data in feedback reports.
