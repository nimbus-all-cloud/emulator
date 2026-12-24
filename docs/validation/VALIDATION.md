# Idea validation

> **Run state: NOT-RUN (evidence-only preliminary assessment).** No MiroFish
> simulation has executed yet. Everything below is derived from repository
> documents and dated public checks, and is labelled as hypotheses where it
> goes beyond observed evidence. It is not simulation output and not market
> proof. See `docs/validation/MIROFISH-RUN.md` for the missing credentials and
> exact setup steps; `docs/validation/mirofish-seed.md` lists sources.

## Evidence and simulation boundary

- **Observed evidence:** product docs and metadata in this repository
  (`README.md`, `VERSION` = 1.2.1, `FEATURES.md`, `CHANGELOG.md`,
  `docs/emulator-overview-and-comparison.md` reviewed 2026-12-03,
  `docs/beta-program.md`, `docs/support.md`, `docs/STATUS.md`,
  `docs/RUN-REPORT.md`), plus anonymous GitHub REST API checks on 2026-12-16
  (HTTP 404 for the four `nimbus-all-cloud/*` repositories).
- **Not observed:** MiroFish simulated agent reactions, real user interviews,
  traffic, conversion, revenue, search demand, or willingness-to-pay data.
  None of these exist in the repository or were collected in this run.
- **Simulation boundary:** MiroFish output, once run, will be hypothesis
  generation only. Decisions still require real-world experiments.

## Target users and problem

**Observed evidence.** Nimbus targets local development, integration testing,
CI, and disposable preview environments for AWS, Azure, and GCP
(`docs/emulator-overview-and-comparison.md`). The beta runbook names six
coverage needs: AWS Terraform/Terratest, Azure `azurerm`/AKS, GCP Cloud
Run/Pub/Sub, shared team environments (PostgreSQL, workspaces, RBAC, pods),
Kubernetes delivery, and CI/module validation (`docs/beta-program.md`).
Commercial templates address regulated/disconnected enterprises
(`docs/local-enterprise-testing.md`, `docs/support.md`).

**Problem hypothesis (to validate).** Teams testing multi-cloud
infrastructure face fragmented single-cloud emulators, real-cloud test cost
and speed limits, unsafe local credentials, and weak review evidence for
modules and drift.

**Beachhead hypotheses (ranked provisionally, pending MiroFish and real
interviews):**

1. Multi-cloud platform/DevOps teams needing workspaces, RBAC, and a shared
   local/CI control plane.
2. AWS/Terraform developers and CI owners seeking a free, self-hosted
   alternative to account-gated AWS emulators.
3. Enterprise/regulated teams needing self-hosted governance, SSO, and
   air-gap delivery.
4. Terraform module authors validating modules plan-only across providers.

## Value proposition and differentiation

**Observed strengths.** One MIT codebase covers AWS, Azure, and GCP in a
single authenticated environment (77 registered services: 63 AWS, 7 Azure,
7 GCP), with a built-in dashboard, topology, SDK proxy, plan-only module
validation, fidelity/drift artifacts, workspaces/RBAC, and Kubernetes/air-gap
packaging (`README.md`, `docs/emulator-overview-and-comparison.md`). In the
repository's dated competitor table, LocalStack is AWS-focused with paid plan
gates, while MiniStack (AWS), miniblue (Azure), and floci-gcp (GCP) are
single-cloud MIT tools without an integrated operations UI established in the
reviewed docs.

**Observed weaknesses.** Coverage is shallower than AWS specialists; some
services are control-plane simulations; Docker-backed resources share the host
daemon boundary; registry/provider downloads may need network access
(`docs/emulator-overview-and-comparison.md`). The same document warns that
service counts do not imply parity and recommends workflow-level comparison.

**Provisional positioning recommendation.** Lead with "one authenticated,
self-hosted local control plane for AWS, Azure, and GCP teams and CI,"
supported by verifiable workflow proof (quickstart, Terraform/Terratest demo,
supported-service and limitation matrix). Avoid leading with raw service
counts or implied full parity. Whether "multi-cloud team control plane" or
"free LocalStack alternative" converts better is the core MiroFish message
test in `docs/validation/mirofish-brief.md`.

## User/customer acquisition

**Observed assets.** README with quickstart and feature overview,
dashboard screenshot, competitive comparison guide, beta runbook and issue
forms (`beta_feedback.yml`, `compatibility_report.yml`), 9-language dashboard
(`README.md`), Helm/operator/air-gap distribution, and a separate public site
repository referenced throughout (`github.com/nimbus-all-cloud/site`).

**Observed acquisition risks.**

- Anonymous GitHub API checks on 2026-12-16 returned HTTP 404 for
  `nimbus-all-cloud/emulator`, `site`, `cli`, and `provider`, while README
  badges and guide links point there. Public availability/direct link integrity
  must be verified by the release owner.
- No public demo video, independent benchmark, case study, or customer proof
  exists in the attached repository.
- Version and namespace drift appear in launch-facing material: `VERSION`
  is `1.2.1`, beta docs say active against `1.2.0`, `docs/STATUS.md` tracks a
  `1.1.0` beta, and README image path `ghcr.io/nimbus-all-cloud/emulator`
  differs from `ghcr.io/nimbus-emulator/emulator` in `docs/RUN-REPORT.md`.

**Channel hypotheses (to test, not observed performance).** Comparison/SEO
pages for multi-cloud and single-cloud emulator searches, GitHub/awesome
lists, Hacker News and relevant Reddit communities, Terraform/cloud
conferences, developer newsletters, YouTube walkthroughs, and direct
design-partner outreach. Localization sequencing for the 9 supported dashboard
languages is an open question.

## Monetization and pricing

**Observed evidence.** The repository is MIT-licensed. Optional commercial
license enforcement exists as product code with `community`, `team`, and
`enterprise` tiers (`pkg/licensing/license.go`, `docs/licensing-operations.md`).
Commercial support templates exist in `distribution/commercial/`. No public
pricing is published; `docs/support.md` states that pricing, publisher
accounts, listings, certification, native billing, and private offers remain
external work.

**Preliminary packaging hypothesis (unvalidated).** Keep the MIT self-hosted
core free to drive adoption and contribution, and charge Team/Enterprise
customers for signed commercial licensing, governed scaling features
(workspace caps, enforcement modes), support response commitments, and
air-gap/compliance packaging. This must not be presented to users until the
free/paid boundary and price anchors are validated with design partners and
legal review.

**Key risk.** The co-existence of MIT licensing and license enforcement can
confuse community users unless the boundary is stated plainly.

## MVP scope and acceptance criteria

**Observed release state.** Version 1.2.1. The beta runbook defines an
activation gate (pinned signed image, clean-machine quickstart,
supported-service/limitations docs, named escalation owner) and exit criteria.
`docs/STATUS.md` (2026-12-10) records two open verification gaps: live
Flagsmith toggle NOT-RUN and a failing marketplace history test in the full
suite.

**Marketing-ready checklist (proposed, evidence-derived):**

1. All public links, badges, image paths, and repository URLs resolve for an
   anonymous visitor.
2. One version label and artifact namespace across README, site, docs, and
   release notes.
3. Clean-machine quickstart verified to an authenticated first resource
   lifecycle.
4. Supported-service matrix and known limitations page match the image.
5. At least one reproducible end-to-end demo (video/GIF/scripted walkthrough).
6. Clear statement of open-source license, paid licensing/support boundary,
   and security reporting route.
7. Beta issue forms and triage owner live.

**Acceptance for real-user testing.** Follow `docs/beta-program.md`: 5–10
onboarded design partners, measured onboarding success and time-to-first-
resource, no unresolved Critical findings, documented disposition of High
findings.

## Conflicts, risks, and unknowns

- **Breadth vs depth:** multi-cloud breadth is differentiating, but
  specialists can out-depth Nimbus per provider; parity claims would erode
  trust.
- **Open source vs commercial licensing:** MIT promise and license enforcement
  must be explained without ambiguity.
- **Launch asset inconsistency:** version/namespace drift and 404 repository
  checks are immediate trust risks for developer audiences.
- **Proof gap:** no recorded beta outcomes, testimonials, or independent
  workflow benchmarks exist yet.
- **Unknowns:** demand by segment, channel efficiency, willingness to pay,
  language priority, geography, and competitive response. MiroFish cannot
  prove any of these; real experiments must.

## Real-world experiments

Each experiment produces evidence the simulation cannot.

| ID | Experiment | Metric | Pass/fail threshold | Timing |
|---|---|---|---|---|
| E1 | Anonymous link/visibility audit of site, README, badges, GHCR image, install commands | Broken/ambiguous public links | Pass: 0 broken links, one consistent namespace | Before any promotion |
| E2 | Clean-machine quickstart with 5 external testers | Time to authenticated create/list/delete | Pass: >=4/5 succeed in <=15 min unaided | 2 weeks |
| E3 | Landing/README message test: "multi-cloud team control plane" vs "free self-hosted LocalStack alternative" | Beta applications, activation rate | Winner needs >=30% relative lift on qualified applications | 3 weeks |
| E4 | 10 design-partner interviews incl. pricing anchor | Top-2 pain fit, paid-pilot acceptance | Pass: >=6/10 rank pain top-2; >=3/10 accept paid pilot anchor | 4 weeks |
| E5 | 3-channel acquisition test | Qualified beta applications and activation per channel | Choose channels >=2x median qualified applications | 4 weeks |
| E6 | Localized landing test for top 3 non-English locales | Traffic-to-beta conversion | Localized >= English baseline or clear localized demand signal | 4 weeks |
| E7 | Reproducible workflow benchmark vs LocalStack/MiniStack on 3 shared workflows | Published methodology + results | Pass: reproducible by an independent tester; no parity overclaim | 4 weeks |
