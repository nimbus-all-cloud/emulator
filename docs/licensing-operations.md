# License issuance and key rotation

This repository-only maintainer runbook is intentionally excluded from the
public website. Installation, enforcement, renewal, and diagnosis for Nimbus
operators remain in the public [licensing guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/licensing.md).

## Issue a license

```bash
nimbus license issue --key /secure/vendor.key --tier enterprise \
  --subject "Acme Corp" --days 365 --offline-grace-days 14 \
  --max-workspaces 50 --out acme.json
```

Repeat `--feature <name>` to replace tier defaults. `--id` accepts a vendor
identifier; otherwise a random `lic_…` ID is generated. `nimbus license
keygen` creates a rotation pair. Keep private material in an offline/HSM-backed
release system.

Replacing the compiled public key invalidates old signatures, so ship overlap
or renewals before removing an old trust root. The license key and air-gap
distribution key are separate; bundle signing is covered by the
[air-gap release runbook](airgap-release.md).
