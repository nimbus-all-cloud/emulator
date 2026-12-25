# Changelog

## [2026-12-24] orunassa-agent-swarm run — DONE

- **.side-menu-pm-report** (executed by Project Manager Expert) — DONE: docs/pm/plan.md, docs/pm/traceability.md, docs/pm/scrum-alignment.md, docs/pm/WORKLOG.md, docs/ASSUMPTIONS.md
- **.side-menu-implementation-report** (executed by Dashboard and feature-delivery implementer) — DONE: dashboard/src/sideMenu.js, dashboard/src/features.jsx, dashboard/src/App.jsx, dashboard/src/pages/dashboard/DashboardLayout.jsx, dashboard/test/features.test.js, pkg/featuregate/featuregate.go, pkg/featuregate/featuregate_test.go, pkg/featuregate/flagsmith_test.go, docs/INTERFACES.md, docs/feature-delivery.md, docs/dashboard/WORKLOG.md
- **.side-menu-review-report** (executed by Read-only adversarial reviewer) — DONE: Reviewed all side-menu flag changes; no files modified.

## [2026-12-24] orunassa-agent-swarm run — PARTIAL

- **nimbus-pm-report** (executed by Project Manager) — done: docs/pm/plan.md, docs/pm/traceability.md, docs/pm/WORKLOG.md, docs/ASSUMPTIONS.md
- **nimbus-runner-report** (executed by Marketplace runner/security engineer) — done: Dockerfile, pkg/marketplace egress/cgroup/process files and tests, docs/marketplace
- **nimbus-runtime-report** (executed by Marketplace runtime/Kubernetes engineer) — done: deploy hardened profiles, pkg/marketplace/strong_runtime.go, runtime docs/tests
- **nimbus-mirror-report** (executed by Module-validation/release engineer) — done: provider_mirror.go/tests, runner, Helm mirror/lock values and docs
- **nimbus-comparison-report** (executed by M5 full-stack comparison engineer) — done: comparison backend/migration, feature gate, Marketplace UI and tests
- **nimbus-portal-report** (executed by M6 conformance backend/web engineer) — done: pkg/conformance, public /conformance UI, feature gate and portal docs
- **nimbus-review-report** (executed by Senior Code Reviewer) — done: Reviewed complete diff and all six user stories; no files modified

## [Unreleased] - 2026-11-19
### Changed
- **UI Redesign (Stitch Alignment)**:
  - Re-implemented public site (`apps/site`) landing page according to the Stitch design layout (`examples/stitch/code.html` and `DESIGN.md`).
  - Added custom Stitch surface color tokens (`surface-container-lowest: #0b0e15`, `surface-dim: #10131a`, `surface-container: #1d1f27`, etc.) and typography (Plus Jakarta Sans, Inter, JetBrains Mono).
  - Modernized `apps/emulator/dashboard` sidebar shell and overview cards with obsidian glassmorphic styling.
  - Enabled direct host port mapping `0.0.0.0:8082:8080` in `apps/site/compose.yaml` alongside Traefik `nimbus.docker.local`.

### Added
- **Docs Page Redesign & Light Mode System (Stitch MCP Alignment)**:
  - Redesigned documentation pages (`apps/site/src/pages/docs/DocsLayout.jsx`) using the Stitch aesthetic, with streamlined navigation, luminous active status indicators, and Stitch typography (`Plus Jakarta Sans`, `Inter`, `JetBrains Mono`).
  - Implemented and calibrated Light Mode across all surfaces:
    - Public Landing page (`apps/site/src/pages/Landing.jsx`)
    - Documentation layout & markdown body (`apps/site/src/pages/docs/DocsLayout.jsx` and `src/index.css`)
    - Operational Dashboard layout (`apps/emulator/dashboard/src/pages/dashboard/DashboardLayout.jsx` and `src/index.css`)
  - Configured persistent theme toggling using `localStorage['nimbus-theme']` with instant transitions and smooth theme switching.

## [1.2.0-beta.1] - 2026-11-22
### Changed
- **Beta Program Activated**:
  - Opened external beta cohort onboarding for design partner teams (`docs/BETA-COHORT-ONBOARDING.md`).
  - Pinned immutable release image: `ghcr.io/nimbus-emulator/emulator@sha256:bd434e6b2b3b172b198889f0d96a30841cb34794d7d73ba5d9aeeb35b2ae8912`.
  - Activated issue forms for structured feedback (`beta_feedback.yml`) and conformance discrepancies (`compatibility_report.yml`).
