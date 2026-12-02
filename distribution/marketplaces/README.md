# Marketplace readiness pack

Nimbus has technical packaging assets for commercial channels; it is **not
claimed as listed** in any marketplace. Listing publication, publisher account
verification, tax/legal review, private-offer operations, pricing, and native
marketplace metering require external commercial coordination.

The shared artifact contract is:

- immutable multi-architecture `ghcr.io/nimbus-emulator/emulator`,
  `ghcr.io/nimbus-emulator/site`, and `ghcr.io/nimbus-emulator/operator`
  digests built from the same tagged source;
- Cosign signature plus package-level SPDX SBOM reference attestation;
- signed `nimbus-airgap-v1` archive for private/offline delivery;
- Helm chart and raw Kubernetes manifests;
- signed tier license with workspace/feature claims and offline grace;
- support intake and incorporated SLA schedule;
- `/api/v1/health`, `/api/v1/ready`, `/api/v1/license`, OpenAPI, and deployment
  guides available without a vendor control-plane dependency.

## Channel checklist

| Channel | Technical artifact | External work still required |
|---------|--------------------|------------------------------|
| GitHub Container Registry | `ghcr.io/nimbus-emulator/emulator`, `ghcr.io/nimbus-emulator/site`, and `ghcr.io/nimbus-emulator/operator` amd64/arm64 images, descriptions, digest/signature links | namespace ownership, protected environment credentials, approved visibility/tags |
| AWS Marketplace | container/Helm delivery, EKS validation, GovCloud partition guide | seller registration, EULA/pricing, AMMP review, private offers, optional metering adapter |
| Azure Marketplace | container/Helm delivery, AKS validation, sovereign-region guide | Partner Center offer, legal/pricing, technical certification, private plans |
| Google Cloud Marketplace | container/Helm delivery, GKE validation | Producer Portal, deployer schema/review, billing integration, private offers |

`channel-status.yaml` is deliberately machine-readable so release automation
cannot turn an internal readiness asset into a false “published” claim.
