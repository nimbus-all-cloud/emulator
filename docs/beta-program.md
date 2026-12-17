# Nimbus external beta program

**Target Release:** `1.2.1`
**Status:** Beta cohort active; enrollment open
**Activation:** RR-1 through RR-7 passed on 2026-12-17

This private operating guide defines the 5–10 participant design-partner cohort
for signed `1.2.1` artifacts. Clean pinned-image startup, full runtime smoke,
browser dashboard login, SDK S3 lifecycle, and both public intake forms passed
before activation. No external participants have been enrolled yet.

## Goal and scope

The future beta will validate Nimbus as a multi-cloud, testing-first emulator
in real developer and CI environments. It will focus on supported service
subsets, the embedded dashboard, authenticated SDK proxy,
Terraform/Terratest and Terragrunt flows, and Kubernetes delivery. It will not
promise universal AWS, Azure, GCP, Terraform-provider, or third-party-module
parity.

The proposed cohort is 5–10 design partners covering:

| Coverage need | Example participant workflow |
|---------------|------------------------------|
| AWS infrastructure tests | Terraform plus Terratest through the loopback SDK proxy |
| Azure infrastructure tests | `azurerm` module plan/validate and dashboard lifecycle checks |
| GCP infrastructure tests | Google provider or gRPC resource workflows |
| Shared team environment | PostgreSQL, workspaces, RBAC, pods, and evidence archives |
| Kubernetes delivery | Helm/operator deployment, readiness, and recovery procedures |
| CI and module validation | CI templates plus official or user-supplied Terraform modules |

Recruit for reproducible use cases only after activation. A participant must
be able to share sanitized commands, the verified version/digest, expected
behavior, and a minimal reproduction. Never request cloud credentials,
customer state, production data, or proprietary module source.

## Activation gate

The release manager may open enrollment under RR-7 only after RR-2 through
RR-6 pass and all of the following are true:

1. A specific immutable `1.2.1` image digest has passed source,
   packaged-runtime, proxy, dashboard, and bundled-test runner gates.
2. The protected publication workflow has approved and signed that digest.
3. A clean-machine tester can follow the published quickstart, sign in to the
   dashboard, and create/list/delete a resource through the documented SDK
   proxy without manual header injection.
4. The participant-facing supported-services and known-limitations pages match
   the image behavior.
5. A named release owner and a secure escalation path are available.

All activation conditions passed on 2026-12-17. Evidence is recorded in
`docs/release/rr7-clean-machine-2026-12-17.md`; enrollment is open for the
approved cohort.

## Participant onboarding after activation

For each approved participant, record only a non-sensitive cohort identifier,
the verified image digest, operating system/architecture, deployment shape,
and workflow being evaluated.

1. Send the exact pinned image digest and public quickstart link.
2. Ask the participant to use disposable local state or an isolated PostgreSQL
   database and a non-production workspace.
3. Confirm that the dashboard is reachable at `/dashboard`, authentication is
   enabled, and provider tooling uses the documented loopback SDK proxy.
4. Run one create/list/delete flow for each provider in scope, then a
   Terraform/Terratest or Terragrunt validation flow if applicable.
5. Capture feedback using the issue forms below. For security concerns, use
   the private route in [`SECURITY.md`](../SECURITY.md), never a beta issue.

## Feedback intake and triage

Use the two repository issue forms:

- [Beta feedback](../.github/ISSUE_TEMPLATE/beta_feedback.yml) for onboarding,
  usability, dashboard, CI, or end-to-end workflow feedback.
- [Compatibility report](../.github/ISSUE_TEMPLATE/compatibility_report.yml)
  for a supported cloud operation whose Nimbus behavior differs from the
  applicable official contract.

Every report should include the verified image digest, Nimbus version,
provider/service and operation, runtime shape, sanitized expected/actual
result, and a minimal reproduction. Internal source-validation reports should
instead identify the source revision and must not invent a release digest.
Logs must be redacted: no API tokens, session cookies, private Terraform state,
customer paths, or cloud credentials.

| Severity | Definition | Initial handling target |
|----------|------------|-------------------------|
| Critical | Credential exposure, cross-workspace access, data loss, or an unrecoverable crash | Acknowledge and restrict the affected beta path immediately; use the security route when applicable |
| High | Blocks a documented core workflow with no reasonable workaround | Triage in the next engineering cycle and publish a workaround or fix plan |
| Medium | Supported-operation mismatch with a workaround | Batch with fidelity/conformance work and track a reproducible case |
| Low | UX, documentation, enhancement, or unsupported-operation request | Acknowledge, classify, and feed the roadmap without promising delivery |

These are operational targets, not customer support SLAs.

## Evidence and privacy policy

Accept only minimized, sanitized evidence:

- verified image digest/version, or source revision for internal validation;
- OS/architecture, deployment mode, and non-secret configuration names;
- command lines with values removed or replaced by placeholders;
- redacted request/response status, headers, and body excerpts;
- Nimbus request IDs, session evidence manifests, JUnit/SARIF summaries, and
  conformance-pack result summaries; and
- screenshots with credentials, hostnames, resource names, and customer data
  obscured when they are not necessary to reproduce the issue.

Do not attach complete Terraform state, evidence archives, database dumps,
token values, cookies, cloud credentials, or production logs to public issues.
Use the security process for suspected sensitive-data exposure.

## Measures and exit decision

Track an activated cohort in a private release record using aggregated,
non-sensitive numbers:

- successful clean-machine onboarding rate;
- time from image pull to first authenticated resource lifecycle;
- count of completed provider/SDK/Terraform/Terratest/Terragrunt workflows;
- reproducible compatibility findings by service and severity;
- dashboard, proxy, and image-runtime failure rate; and
- participant willingness to continue testing or recommend the workflow.

Do not claim general availability from one successful participant. The beta
can exit only when the release owner documents that core onboarding succeeds
for the agreed cohort, all Critical findings are fixed or the affected scope is
disabled, High findings have an accepted disposition, documentation reflects
known limits, and a go/no-go decision is recorded.

## Release-manager checklist

- [x] Complete RR-2 through RR-6.
- [x] Pin the exact verified image digest; do not ask participants to use a mutable tag.
- [x] Re-run current packaged-image tests against that digest.
- [x] Confirm signature/provenance and protected-workflow approvals.
- [x] Reproduce the quickstart on a clean machine.
- [x] Confirm no internal-only document is linked from the public site.
- [x] Confirm issue forms, security reporting, and triage ownership are live.
- [ ] Record actual participants, allowed workflows, known limitations, and end
      date in a private release record as enrollment proceeds.

## Participant checklist after activation

- [ ] Use the supplied immutable digest and a disposable local deployment.
- [ ] Keep the dashboard/admin route authenticated; use the SDK proxy for
      provider clients.
- [ ] Test only non-production state and non-sensitive modules/data.
- [ ] File sanitized workflow feedback or compatibility reports with a minimal
      reproduction.
- [ ] Report possible security issues through `SECURITY.md`, not GitHub Issues.
