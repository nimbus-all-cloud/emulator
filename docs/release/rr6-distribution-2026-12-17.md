# RR-6 distribution evidence — 2026-12-17

- Policy: supported container images are GHCR-only under `ghcr.io/nimbus-all-cloud`; Docker Hub dual publishing is not enabled.
- Homebrew: `nimbus-all-cloud/homebrew-tap` is public. The 1.2.1 formula passed `brew audit --strict`, clean installation, and `brew test`.
- CLI correction: initial archives omitted executables. All four archives were rebuilt from CLI tag commit `47dffd319ccca0e379a6907286239f63ecdaecc1`; `make verify`, executable archive-content checks, checksum verification, and the Homebrew installation test passed after reupload.
- Terraform: public mirror `nimbus-all-cloud/terraform-provider-nimbus` published `v0.1.1`; workflow run 50098061635 passed with GPG signing. Downloaded `SHA256SUMS.sig` verified against `SHA256SUMS` using RSA key `2425808ED830B7AFAD6491E09904AAB36B17E97E`.
- Registry indexing: NOT-RUN / NOT CLAIMED. GitHub OAuth organization access was granted, but final authorization requires an interactive verification code. The canonical namespace decision is `nimbus-all-cloud/nimbus`; publication must not be claimed until the Registry page resolves.
