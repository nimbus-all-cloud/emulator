# THIS FILE IS USED TO TRACK THE FEATURES OF NIMBUS

How to use this file properly and avoid wrong interpratation and implementation. There are the following sections backlog, to-do, implemented, blocked.

## Backlog 

Contains a list of all features that we want to implement.

## To-Do

Contains a list of all features ordered that we want to implement one-by-one **only** after be fully validated, tested and marked as done.

## Implemented

Contains a list of all features implmeneted from above. This section is updated automatically after each a feature been marked, flagged as done.

> There is no manual updates in this section only agents controls this section

## Blocked

Contains a list of features that depends of other features so cannot be implemented yet. Creates a comprehensive and detailed list of lacks, bottlenecks, dependencies, and, etc.

> There is no manual updates in this section only agents controls this section

* Backlog

- Consider implement a terraform scan report similar to checkov, tfsec, popeye, trivy
- Consider implement a GHA, Gitlab-CI, Bitbucket pipeline for Nimbus similar to https://docs.pluralith.com/docs/category/integrations and post results back to Pull Request
- Creates a similar AWS Landing Zone that suits Nimbus refer to https://docs.aws.amazon.com/prescriptive-guidance/latest/strategy-migration/aws-landing-zone.html documentation

* To-Do


* Implemented

- Implemented backend-polled Flagsmith feature flags for the 8 dashboard modules (`topology.js`, `terraformImport.js`, `sidebar.js`, `serviceIcons.js`, `serviceCatalog.js`, `resourceSelection.js`, `overviewLayout.js`, `marketplace.js`) while keeping `compose.flagsmith.yaml` strictly optional (no new Flagsmith container spawned in base `compose.yaml`). Added keys (`dashboard_topology`, `dashboard_terraform_import`, `dashboard_sidebar`, `dashboard_service_icons`, `dashboard_service_catalog`, `dashboard_resource_selection`, `dashboard_overview_layout`, `dashboard_marketplace`) and `Snapshot()` in `pkg/featuregate/featuregate.go`, exposed `GET /api/v1/features` in `pkg/adminapi/features.go`, added `<FeaturesProvider>` / `useFeature()` in `dashboard/src/features.jsx`, and gated `App.jsx`, `DashboardLayout.jsx`, `Overview.jsx`, `Resources.jsx`, and `ServiceIcon.jsx`. Created all 9 flags in Flagsmith SaaS project `nimbus-one-cloud` via Flagsmith MCP. Verified with Go tests (`pkg/featuregate`, `pkg/adminapi`, `pkg/app`), `go vet`, `go build ./...`, dashboard tests (`69` passed, `1` skipped), and `vite build`. (2026-12-13)

- Created and pushed all 4 dedicated repositories under `github.com/nimbus-all-cloud` (`emulator`, `cli`, `site`, `provider`) with complete standalone `Makefile`s, verification scripts, `README.md` guides, `.gitignore`s, and independent GitHub Actions CI/Release workflows:
  - `github.com/nimbus-all-cloud/emulator` (`main` + `v1.2.0`): refactored `internal/*` → `pkg/*`, includes `deploy/` and `distribution/`, passes full local `make verify` and GitHub Actions `CI` (`Go build, test, and vet`, `Dashboard test and build`, `Operator, Compose, and Helm`). Also verified Docker build pulling `cli` from GitHub.
  - `github.com/nimbus-all-cloud/cli` (`main` + `v1.2.0`): standalone CLI Go module resolving `github.com/nimbus-all-cloud/emulator v1.2.0`, passes `make verify`.
  - `github.com/nimbus-all-cloud/site` (`main` + `v1.2.0`, prior `main` backed up to `backup/pre-split-20261202`): standalone Vite/Nginx public site, passes `make verify` and GitHub Actions `CI`.
  - `github.com/nimbus-all-cloud/provider` (`main` + `v0.1.0`): standalone Terraform provider (`github.com/nimbus-all-cloud/provider`), passes `make verify`. (2026-12-02)

- Implemented feature flag controls to conditionally hide/disable the Terraform Plan / State mode toggle and the "Upload State / Plan JSON" button on the dashboard topology page (`apps/emulator/dashboard/src/pages/dashboard/Topology.jsx`). Configurable via `localStorage.getItem('nimbus_feature_terraform_plan')`, build-time environment variable `VITE_FEATURE_TERRAFORM_PLAN`, and backend configuration from `/api/v1/settings` (`feature_terraform_plan`). Automatically forces fallback to live runtime infrastructure mode when disabled. (2026-11-30)

- Implemented directional dependency arrows and state/plan graph integration matching the Pluralith diagram standard. Built full support for uploading both `terraform.tfstate` and `terraform show -json` files, extracting resource dependencies (`depends_on`, `allocation_id`, `subnet_id`, `route_table_id`, `gateway_id`, `vpc_id`, `iam_user`, `iam_group`, etc.), and rendering distinct cubic bezier dependency pathways with prominent arrowheads and boundary port connectors. Fully validated with 64 automated tests and live Chrome CDP browser rendering producing 60 dependency arrows in the dashboard. (2026-11-30)

- Added automatic architectural dependency edge inference and connection arrows in topology: implemented `inferArchitecturalEdges` in `apps/emulator/dashboard/src/topology.js` to resolve direct connection arrows between live resources (EIP $\rightarrow$ NAT Gateway, NAT Gateway $\rightarrow$ Subnet, Route $\rightarrow$ Route Table, IGW/VGW $\rightarrow$ VPC, IAM Group/User $\rightarrow$ Membership). Enlarged arrowheads (`markerWidth/markerHeight 11–12px` with `orient="auto-start-reverse"`), styled directional bezier pathways, and removed all third-party branding mentions across the application and documentation. (2026-11-26)

- Resolved diagram overlap and alignment discrepancies: Implemented `layoutCanonicalArchitecture` in topology layout to structure cloud resources into distinct, purposeful architectural columns (Column 0: EIPs and caller identity; Column 1: NAT Gateways, IAM User, Network ACL; Column 2: External Routes and sensitive password files; Column 3: Administrators IAM group container; Column 4+: VPC Boundary enclosing Gateways, Route Tables, Default Security Group, and dedicated non-overlapping Availability Zone containers for `eu-west-1a`, `eu-west-1b`, and `eu-west-1c`). Eliminated redundant subnet boundary wrappers over standalone subnet cards, expanded container header padding to 56–64px, and ensured zero collision or label overlap across cards and containers. (2026-11-26)

- Redesigned topology view to faithfully generate Pluralith diagrams as demonstrated in `Pluralith_Diagram.pdf`. Relocated the "How to Read" guide into a clean on-demand Guide modal to maximize diagram canvas space. Redesigned resource cards with Pluralith's signature rounded rectangles, solid-color category icon badge blocks (red for IAM/security, green for Subnets, purple for Gateways/Routes, indigo for VPC, orange for EIP/IPs, amber for Compute, slate for Storage/Files), prominent bold titles with monospace type subheadings (e.g., `aws_iam_user`, `aws_route`, `aws_subnet`, `local_sensitive_file`), and clean corner boundary tags for nested VPC and multi-AZ containers. (2026-11-25)

- Adjusted topology architecture layout to render horizontally with left-to-right dependency flow (matching Pluralith's canonical layout). Implemented an active collision resolution pass (`resolveNodeCollisions`) guaranteeing resource cards and containers never overlap or stack on top of each other. Upgraded edge connection arrows with sharp, high-contrast SVG arrowheads (`#topology-arrow` and `#topology-arrow-active`), cubic bezier tangents, and dual port connector anchor sockets on card boundaries. (2026-11-25)

- Upgraded topology view to provide a comprehensive, rich, and bound architecture diagram inspired by Pluralith. Features visual nested boundary containers (VPC, Availability Zone, Subnet, and Autoscaling Group / Cluster boundaries), port connector handles on card boundaries, cubic bezier connection routes with arrowheads and badges, and recursive inter-resource connection inference across nested configuration expressions, string arrays, and architecture attributes for both runtime infrastructure and Terraform plans. (2026-11-25)

- Updated topology view in dashboard to visualize resources and connections derived from Terraform plan output (`terraform show -json`). Features interactive zoom and pan controls (zoom buttons, wheel zoom, canvas panning), resource action badges (create, update, replace, delete, no-op), configuration reference edge detection, and attribute inspection, alongside live infrastructure topology. Supported by `POST /api/v1/terraform/plan-graph`. (2026-11-25)

- Integrated terraform-docs (https://terraform-docs.io/user-guide/introduction/) into Nimbus marketplace to generate documentation automatically for Terraform modules. Supports both CLI execution when available and native spec-compliant generation of requirements, providers, modules, resources, inputs, and outputs tables in Markdown and structured JSON, exposed via `/api/v1/marketplace/modules/{namespace}/{name}/{provider}/docs` and integrated into the module marketplace dashboard view with one-click copy. (2026-11-25)
- Marketplace provider downloads are cached only inside the disposable validation workspace by default, preventing large providers such as `hashicorp/aws` v6 (about 730 MiB unpacked) from filling the persistent data volume; the legacy `/app/data/terraform-plugin-cache` is reclaimed on startup unless that path is explicitly selected via `TF_PLUGIN_CACHE_DIR`. (2026-10-26)
- Terraform Registry modules that use git sources can initialize in the Marketplace validation sandbox: the emulator image ships Git/OpenSSH with a build-time Git check, the sandbox exposes the toolchain and Git's shell helpers read-only, and validation disables interactive Git prompts; this includes git-backed module sources that contain submodules. (2026-10-26)
- Drag-and-drop reorderable cards on the dashboard overview page with default order: cost, services, module marketplace, workspaces, resources, topology, requests, observability, chaos, governance, fidelity, sessions, terraform, settings. Order persists in localStorage. (2026-10-15)



* Blocked
