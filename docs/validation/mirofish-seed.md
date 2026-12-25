# MiroFish evidence seed — Nimbus marketing impact

Prepared: 2026-12-16
Project: Nimbus (`/Users/rodrigocarvalho/projects/personal/mvps/nimbus-one-cloud/emulator`, repository version 1.2.1)
Purpose: grounded input material for a MiroFish simulation about the marketing
impact of Nimbus 1.2.x. Sections are labelled **Observed evidence**,
**User assumptions**, or **Open questions**. Nothing here is a MiroFish result.

## 1. Product definition (Observed evidence)

- Nimbus is an MIT-licensed, self-hosted local cloud emulator and operations
  control plane. Its stated scope is one authenticated environment for AWS,
  Azure, and GCP, intended for local development, integration testing, CI, and
  disposable preview environments, not as a production cloud replacement
  (`README.md`; `docs/emulator-overview-and-comparison.md`, reviewed
  2026-12-03).
- Registered service scope: 77 services — 63 AWS, 7 Azure, 7 GCP
  (`README.md`; `docs/emulator-overview-and-comparison.md`).
- Documented capabilities:
  - authenticated operational dashboard on port `1704`, with authenticating
    workspaces, RBAC, scoped API tokens, optional OIDC/SAML/SCIM;
  - SDK/CLI proxy on loopback port `1705` with ephemeral credential injection;
  - live and Terraform plan/state topology visualization;
  - Terraform/OpenTofu module marketplace with curated catalog, signed private
    catalogs, plan-only validation, deterministic static cost estimates;
  - Terratest helpers and decoupled `serverkit`;
  - fidelity/drift capture-replay and JSON/JUnit evidence;
  - chaos, cost, observability, governance views;
  - SQLite default, optional PostgreSQL via `DATABASE_URL`;
  - Docker Compose, Helm, raw Kubernetes manifests, operator, air-gap assets;
  - optional commercial license enforcement as a product capability with
    `community`, `team`, `enterprise` tiers (`README.md`;
    `docs/emulator-overview-and-comparison.md`; `pkg/licensing/license.go`;
    `docs/licensing-operations.md`).
- Dashboard localization: 9 languages — English, Português (Brasil), Deutsch,
  Español, 中文（简体）, 日本語, Français, 한국어, Русский (`README.md`).
- Repository version: `1.2.1` (`VERSION`). Changelog has an `Unreleased`
  section; older docs and the release report still reference `1.2.0`,
  `1.2.0-beta.1`, and `1.1.0` (`CHANGELOG.md`; `docs/STATUS.md`;
  `docs/RUN-REPORT.md`).
- Repository split documented in `FEATURES.md` (2026-12-02 entry): four
  standalone repositories under `github.com/nimbus-all-cloud` — `emulator`,
  `cli`, `site`, `provider`, each with its own CI/release workflow. The README
  also references `github.com/nimbus-all-cloud/site` for public guides.

## 2. Existing positioning and public assets (Observed evidence)

- Positioning copy in the comparison guide: "Choose Nimbus when a single
  multi-cloud control plane, authenticated team workspaces, dashboard/topology,
  module validation, governance, and fidelity workflows matter more than having
  the deepest coverage in one cloud" (`docs/emulator-overview-and-comparison.md`).
- Public site is a separate Vite/Nginx deployment (`FEATURES.md` 2026-12-02
  entry; `docs/public-documentation-policy.md`). `docs/STATUS.md` mentions a
  Stitch-styled public site with 9-locale i18n and 16/16 tests.
- The attached emulator repository contains `docs/dashboard.png` and product
  guides (`README.md`, `docs/emulator-overview-and-comparison.md`,
  `docs/beta-program.md`, `docs/BETA-COHORT-ONBOARDING.md`).
- README badges and download references target `github.com/nimbus-all-cloud/emulator`
  and image `ghcr.io/nimbus-all-cloud/emulator`; the older release report
  references `ghcr.io/nimbus-emulator/emulator` (`README.md`; `docs/RUN-REPORT.md`).
- Anonymous GitHub REST API checks on 2026-12-16 returned HTTP 404
  `Not Found` for `nimbus-all-cloud/emulator`, `nimbus-all-cloud/site`,
  `nimbus-all-cloud/cli`, and `nimbus-all-cloud/provider`. This is consistent
  with private, renamed, or removed repositories; public visibility cannot be
  confirmed from this machine.
- No customer logos, case studies, independent benchmarks, public pricing
  table, marketplace listing, or participant outcome numbers are present in the
  attached repository.

## 3. Go-to-market motion in the repository (Observed evidence)

- Beta program runbook exists (`docs/beta-program.md`, status "Active",
  targeting validated release image `1.2.0`).
- Planned initial cohort: 5–10 design partners covering AWS
  Terraform/Terratest, Azure `azurerm`/AKS, GCP Cloud Run/Pub/Sub, shared team
  environments, Kubernetes delivery, and CI/module validation.
- Intake uses GitHub issue forms (`beta_feedback.yml`,
  `compatibility_report.yml`); severity definitions and handling targets are
  documented as operational targets, not SLAs.
- Defined cohort measures: clean-machine onboarding rate, time from image pull
  to first authenticated resource lifecycle, completed provider/SDK/Terraform/
  Terratest/Terragrunt workflows, compatibility findings by severity, failure
  rate, willingness to continue or recommend.
- Commercial support templates live in `distribution/commercial/`. Public
  support doc states commercial support, marketplace listings, private offers,
  publisher accounts, legal/tax, pricing, certification, native billing, and
  offer operations "remain external work" (`docs/support.md`).
- Maintainer docs for license issuance include `--tier enterprise`, workspace
  caps, offline grace days, signed licenses (`docs/licensing-operations.md`).
- `docs/local-enterprise-testing.md` describes a commercial packaging row:
  signed licenses, enforcement modes, SBOM/provenance, offline Compose/Helm;
  vendor signing keys, listings, billing, private offers, and SLAs remain
  external.

## 4. Competitive context (Observed evidence, from repository comparison dated 2026-12-03)

Source: `docs/emulator-overview-and-comparison.md` and its cited primary
sources accessed 2026-12-03. Service counts are published counts, not an
independent benchmark.

| Project | Cloud scope | Published services | License / commercial model | Integrated ops UI | Core implementation |
|---|---|---|---|---|---|
| Nimbus 1.2.0 | AWS, Azure, GCP in one environment | 77 (63/7/7) | MIT repository; optional commercial license enforcement capability | Authenticated multi-cloud dashboard + topology | Go |
| LocalStack | AWS; separate Azure public preview documented | 80+ overall; plan table 30+ Hobby, 55+ Base, 110+ Ultimate | Account plans; Hobby non-commercial; Base $39, Ultimate $89 per license/month billed annually at review | Web app/sandbox; plan-dependent features | Python legacy/commercial distribution |
| MiniStack | AWS | 60+ AWS | MIT; no account or paid gates | Separate StackPort UI integration | Python |
| miniblue | Azure | 28 Azure | MIT; no account required | None established in reviewed docs | Go |
| floci-gcp | GCP | 27 GCP on product page | MIT; no account required | None established in reviewed docs | Java/native image |

Differentiation claims in the repo: only candidate with one environment
covering all three major clouds plus an authenticated team dashboard,
governance, and module validation; MIT license; self-hosted and air-gap
capable. Acknowledged trade-off: shallower per-provider depth than specialist
emulators or LocalStack's top tier.

## 5. Documented limitations and known gaps (Observed evidence)

- Service subsets, not full cloud parity; some services are control-plane
  simulations, not real data planes (`docs/emulator-overview-and-comparison.md`).
- Docker-backed resources share the host Docker daemon trust/resource boundary;
  Marketplace sandboxing is not VM/microVM isolation.
- Registry/provider downloads may need network access unless a reviewed mirror
  is configured.
- Real high availability, external identity providers, and disconnected
  customer environments still need environment-specific acceptance testing.
- `docs/STATUS.md` (2026-12-10) lists remaining items: live Nimbus Flagsmith
  on/off toggle NOT-RUN; full test suite failure in
  `pkg/marketplace.TestValidationHistoryIsWorkspaceScopedAndRoundTripsEvidence`.
- `docs/emulator-overview-and-comparison.md` explicitly recommends measuring
  supported operations, error semantics, state isolation, startup/resource use,
  and CI cost rather than choosing from service counts.

## 6. User assumptions

- The requester wants a MiroFish-based marketing impact analysis for the
  Nimbus project in the directory above.
- No target geography, budget, launch date, ICP priority, pricing decision, or
  brand constraints were supplied. These must be treated as hypotheses in the
  simulation brief, not as facts.

## 7. Open questions for the simulation

1. Which beachhead converts best: (a) multi-cloud platform/DevOps teams,
   (b) AWS/Terraform developers/CI owners seeking a free LocalStack
   alternative, (c) enterprise/regulated teams needing self-hosted governance
   and air-gap, or (d) module authors validating Terraform modules?
2. Which lead message is strongest: multi-cloud unification, MIT/self-hosted
   no-paywall freedom, integrated dashboard/topology, Terraform module
   validation, or governance/audit evidence?
3. Which acquisition channels produce qualified beta applications and first
   successful resource lifecycle in the shortest time?
4. What packaging/pricing direction (pure MIT, open-core with paid
   Team/Enterprise license/support) is credible given there is no public price
   yet?
5. Which launch-readiness blockers most damage trust: repository visibility
   and link consistency, version/documentation drift, absence of public proof
   assets, or current test gaps?
6. Should launch sequencing prioritize English-first global developer channels
   or localized outreach for the 9 supported dashboard languages?
