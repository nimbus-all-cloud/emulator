# Open items

Tracking list captured 2026-10-15 after the post-1.1.0 hardening track
(#18 dashboard e2e smoke, #19 distribution beyond GHCR, #20 marketplace
runner isolation). This file is a reminder list, not the planning source of
truth: approved scope and sequencing live in the
[enterprise roadmap](project/roadmap.md), and shipped-vs-remaining evidence
lives in the [implementation ledger](enterprise-implementation-status.md).

## Marketplace runner hardening (engineering)

- Network-egress filtering for module runs (the bubblewrap sandbox shares the
  container network).
- cgroup CPU/memory limits for module runs (the sandbox sets none today).
- Kernel-level Kubernetes runners (gVisor/Kata class) so the sandbox also
  works under the `RuntimeDefault` seccomp profile instead of falling back
  with a report warning.
- Provider mirror/lock automation for fully reproducible validation.
- Dual-engine (OpenTofu vs Terraform) comparison reports.
- Public longitudinal conformance score portal.

## Security operations

- Dependabot backlog on the default branch: 157 alerts (9 critical, 59 high,
  73 moderate, 16 low) — triage at
  <https://github.com/nimbus-emulator/nimbus/security/dependabot>.

## External decisions (maintainer-owned, not engineering)

- Terraform Registry namespace and GPG signing key for
  `terraform-provider-nimbus` — see [distribution runbook](distribution.md).
- Homebrew tap repository for CLI distribution — see
  [distribution runbook](distribution.md).
- Docker Hub organization for dual-registry publishing, or an explicit
  decision to stay GHCR-only — see [container release](container-release.md).
