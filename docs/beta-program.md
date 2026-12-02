# Nimbus external beta program

**Status:** Active. Beta cohort enrollment open for verified design partners against validated release image `1.2.0`.

This private operating guide turns the post-1.0 beta recommendation into a
repeatable process once the protected release workflow has produced an
approved, signed beta image. It complements the local feature matrix in
[Local Enterprise Feature Testing](local-enterprise-testing.md) and the
release boundary in [Repository stabilization](repository-stabilization.md).

## Goal and scope

The beta validates Nimbus as a multi-cloud, testing-first emulator in real
developer and CI environments. It focuses on the supported service subsets,
the embedded dashboard, authenticated SDK proxy, Terraform/Terratest and
Terragrunt flows, and Kubernetes delivery. It does not promise universal AWS,
Azure, GCP, Terraform-provider, or third-party-module parity.

The initial cohort should contain 5–10 design partners, selected to cover:

| Coverage need | Example participant workflow |
|---------------|------------------------------|
| AWS infrastructure tests | Terraform plus Terratest through the loopback SDK proxy |
| Azure infrastructure tests | `azurerm` module plan/validate and dashboard lifecycle checks |
| GCP infrastructure tests | Google provider or gRPC resource workflows |
| Shared team environment | PostgreSQL, workspaces, RBAC, pods, and evidence archives |
| Kubernetes delivery | Helm/operator deployment, readiness, and recovery procedures |
| CI and module validation | GitHub Actions/GitLab/Jenkins plus official or user-supplied Terraform modules |

Recruit for reproducible use cases, not logos. A participant must be able to
share sanitized commands, version/digest, expected behavior, and a minimal
reproduction. Never request cloud credentials, customer state, production
data, or proprietary module source.

## Activation gate

The release manager may open enrollment only after all of the following are
true:

1. A specific immutable beta image digest has passed the current source,
   packaged-runtime, proxy, dashboard, and bundled-test runner gates.
2. The protected publication workflow has approved and signed that digest.
3. A clean-machine tester can follow the published quickstart, sign in to the
   dashboard, and create/list/delete a resource through the documented SDK
   proxy without manual header injection.
4. The participant-facing supported-services and known-limitations pages match
   the image behavior.
5. A named release owner and a secure escalation path are available.

Until every condition is met, label work as **internal validation** rather
than beta.

## Participant onboarding

For each approved participant, record only a non-sensitive cohort identifier,
the image digest, operating system/architecture, deployment shape, and the
workflow being evaluated.

1. Send the exact pinned image digest and public quickstart link.
2. Ask the participant to use a disposable local state directory or an
   isolated PostgreSQL database and a non-production workspace.
3. Confirm that the dashboard is reachable at `/dashboard`, authentication is
   enabled, and provider tooling uses the published `nimbus proxy`/loopback
   port rather than an unprotected admin endpoint.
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

Every report should include the image digest, Nimbus version, provider/service
and operation, runtime shape, sanitized expected/actual result, and a minimal
reproduction. Logs must be redacted: no API tokens, session cookies, private
Terraform state, customer paths, or cloud credentials.

| Severity | Definition | Initial handling target |
|----------|------------|-------------------------|
| Critical | Credential exposure, cross-workspace access, data loss, or an unrecoverable crash | Acknowledge and restrict the affected beta path immediately; use the security route when applicable |
| High | Blocks a documented core workflow with no reasonable workaround | Triage in the next engineering cycle and publish a workaround or fix plan |
| Medium | Supported-operation mismatch with a workaround | Batch with fidelity/conformance work and track a reproducible case |
| Low | UX, documentation, enhancement, or unsupported-operation request | Acknowledge, classify, and feed the roadmap without promising delivery |

These are operational targets, not customer support SLAs.

## Evidence and privacy policy

The beta accepts only minimized, sanitized evidence:

- image digest/version, OS/architecture, deployment mode, and non-secret
  configuration names;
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

Track the cohort in a private release record using aggregated, non-sensitive
numbers:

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

- [ ] Pin the exact image digest; do not ask participants to use a mutable tag.
- [ ] Re-run the current packaged-image tests against that digest.
- [ ] Confirm signature/provenance and protected-workflow approvals.
- [ ] Reproduce the quickstart on a clean machine.
- [ ] Confirm no internal-only document is linked from the public site.
- [ ] Confirm issue forms, security reporting, and triage ownership are live.
- [ ] Record the cohort size, allowed workflows, known limitations, and end
      date in a private release record.

## Participant checklist

- [ ] Use the supplied immutable digest and a disposable local deployment.
- [ ] Keep the dashboard/admin route authenticated; use the SDK proxy for
      provider clients.
- [ ] Test only non-production state and non-sensitive modules/data.
- [ ] File sanitized workflow feedback or compatibility reports with a minimal
      reproduction.
- [ ] Report possible security issues through `SECURITY.md`, not GitHub Issues.
