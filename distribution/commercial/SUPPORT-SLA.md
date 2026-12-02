# Nimbus commercial support schedule template

This schedule is a release asset, not a public promise. It becomes binding
only when a signed Nimbus Order Form incorporates it and names support hours,
contacts, subscription dates, and any service credits. Community usage has no
SLA.

## Severity

| Severity | Definition | Target initial response — Team | Target initial response — Enterprise |
|----------|------------|--------------------------------|--------------------------------------|
| P1 critical | Supported production/shared CI deployment unavailable; no reasonable workaround | Next business day | 1 hour, 24×7 only when purchased |
| P2 high | Major supported function impaired; workaround is materially costly | 2 business days | 4 business hours |
| P3 normal | Limited impact, defect with workaround, or deployment guidance | 3 business days | 1 business day |
| P4 request | Question, documentation issue, or enhancement | Best effort | 2 business days |

Response is acknowledgement and active triage, not resolution. Resolution
depends on reproducibility, customer access, upstream dependencies, and the
agreed supported-version policy.

## Support boundary

- Supported: unmodified signed Nimbus images/bundles and published Helm chart;
  documented SQLite or PostgreSQL topologies; versions listed in the Order
  Form; reproducible emulator, access, migration, and packaging defects.
- Customer responsibility: backups, host/Kubernetes/cloud operation, IdP and
  database availability, capacity, certificate/key custody, and timely
  security upgrades.
- Excluded unless agreed: source forks, unsupported plugins, real-cloud API
  outages, preview features, custom provider behavior, and penetration tests.
- P1 requires a reachable technical contact, impact statement, logs with
  secrets removed, version/build digest, topology, and reproduction steps.

## Maintenance and lifecycle

- Security fixes may require upgrade to the newest supported patch.
- Advance-notice and end-of-support periods are stated per commercial release;
  this repository does not claim a duration before a release bulletin exists.
- Air-gap customers receive signed replacement bundles through the contracted
  delivery channel. The signed offline grace period prevents a short renewal
  delay from stopping paid mutations; post-grace mode preserves reads,
  exports, and cleanup.

## Service credits

No service credit is implied by this template. If credits are purchased, the
Order Form defines calculation, caps, claim window, and exclusions.
