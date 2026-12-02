# Plan — Unified Cloud Provider Emulator (Spec-driven Build)

> Historical record only. This plan describes the original agent workspace
> and pre-reorganization paths; it is not a current development runbook. Use
> [Repository layout and ownership](../repository-layout.md) instead.

Source spec: `/mnt/agents/upload/user_pasted_clipboard_long_content_as_file_# Unified Cloud Prov.txt`
Decisions: Full-spec MVP · React + Vite + Tailwind frontend · Real Docker integration with in-memory fallback for Docker-backed services.

## Stage 0 — Workspace & Skill Load
- Load `vibecoding-general-swarm` (mandatory for this coding task) + `swarm-workspace` for the shared-repo/worktree contract.
- Initialize monorepo per spec structure (`/cmd/server`, `/internal/{aws,azure,gcp,db,cost,terraform}`, `/web`, `/docs`, `/migrations`).

## Stage 1 — Core Foundation (sequential, sets contracts for everything else)
Sub-agent A (coder): Go gateway + routing (Host header / path prefix), h2c+gRPC plumbing, credential passthrough, middleware (audit logging, request inspector capture), DB layer (SQLite default, DATABASE_URL for Postgres), migrations, audit_logs, persistence/restore (PERSIST_STATE).
Output: compilable core with health endpoints + state store interfaces all provider agents code against.

## Stage 2 — Provider Emulation (3 parallel coder agents, depend only on Stage 1 contracts)
- Sub-agent B: AWS — S3, SQS, SNS, DynamoDB, IAM/STS, EC2, Secrets Manager, CloudWatch Logs (in-memory + DB-persisted), Lambda + RDS (Docker-backed w/ fallback).
- Sub-agent C: Azure — Blob, Resource Groups, Key Vault, VNets, ACR (in-memory + DB), Functions + AKS (Docker-backed w/ fallback).
- Sub-agent D: GCP — Cloud Storage, Pub/Sub (REST+gRPC), Firestore, Secret Manager (in-memory + DB), Cloud Run + Cloud SQL + GKE (Docker-backed w/ fallback).
Each: signature/protocol-compatible handlers, signed URL support where specified, per-provider schema tables, unit tests.

## Stage 3 — Cross-Cutting Engines (parallel, depend on Stage 1; integrate Stage 2 models)
- Sub-agent E: Terraform import/export (`POST/GET /api/v1/terraform/...`) — tfstate parser, resource mapping, state hydration.
- Sub-agent F: Cost engine (`/internal/cost`) — static JSON pricing files per provider, scanner, breakdown API, CSV/JSON export.
- Sub-agent G: OpenAPI 3.0 spec + Swagger UI wiring + request-inspector API (live log stream).

## Stage 4 — Frontend (webapp agent, after Stage 1–3 APIs are stable)
- Sub-agent H: React + Vite + Tailwind — Landing page (`/`), Admin Dashboard (`/dashboard`: provider switcher, resource explorer, topology graph, service config, request inspector, tfstate upload, cost widget, settings), Docs site (`/docs` rendering /docs markdown). Built and embedded via embed.FS.
- Load `vibecoding-webapp-swarm` design guidance scoped to UI quality only.

## Stage 5 — Packaging & Verification
- Sub-agent I: Multi-stage Dockerfile (<200MB target), docker-compose.yml (emulator + optional Postgres), README.md, docs/project/specs/core.md, MIT LICENSE, docs markdown content.
- Verifier agent: `go build ./...`, `go test ./...`, frontend build, acceptance-criteria checklist walkthrough (CLI-level smoke tests against S3/SQS/GCS endpoints, tfstate import round-trip, cost non-zero, persistence restart test).

## Stage 6 — Delivery
- Fix pass on verifier findings.
- Website version save via website_version_manager (landing page/dashboard preview).
- Final zip/tarball of the monorepo to /mnt/agents/output/.

Stage gates: Stage 2/3 blocked on Stage 1 interfaces compiling. Stage 4 blocked on Stage 2/3 API contracts. Stage 6 blocked on verifier PASS.

## Stage 7 — Follow-up: themes + docs rewrite (user request)
- Agent T (coder, branch `theme`): dark/light toggle on landing + docs pages (reuse useTheme hook), dark-mode gap audit across all pages incl. markdown-body + terminal demo, browser-screenshot verification in both themes. Owns web/src/** only.
- Agent D (coder, branch `docsv2`): full rewrite of the docs pages with accurate, tested usage steps; verify every command against the real running server. (Historical note: documentation now lives canonically in `docs/` and is imported directly by `site/`; the former mirror trees were removed.)
- Main agent: merge, rebuild SPA, refresh root static preview snapshot, re-save website version, repackage tarball.

## Stage 8 — Enterprise feature roadmap (user request)
- Research (orchestrator, inline): competitive grounding — LocalStack enterprise tiers, Terratest workflows, adjacent tools (LocalStack, Stacktape, Winglang, etc.)
- Writer subagent (report-writing skill): enterprise feature roadmap doc, Terratest seamless integration as flagship must-have. Output: .agent.final.md
- Orchestrator: docx skill conversion → /mnt/agents/output/nimbus-enterprise-roadmap.docx (+ .md)

## Stage 9 — Roadmap Phase 1 implementation (Terratest moment)
- Orchestrator: write docs/project/specs/archive/phase-1.md interface contracts (terratest pkg API, nimbus CLI, JUnit schema, conformance format)
- Wave 1 (3 parallel coder subagents, branches):
  - terratest: internal/app server-constructor extraction + terratest/ helper pkg (in-process ephemeral instances, fixtures, snapshot/restore, JUnit)
  - cli: cmd/nimbus CLI (`nimbus test` ephemeral runner + reaper)
  - ci: CI templates (GH Actions/GitLab/Jenkins) + conformance suite v1 + docs pages
- Wave 2: orchestrator merges all → integration tests + verifier subagent
- Deliver: website version (if UI touched — likely not), refreshed tarball, phase-1 docs

## Stage 10 — Roadmap Phase 2 (team-deployable)
- Orchestrator seams committed: CLI registry dispatcher, gateway interceptor hook, db.NowFunc
- docs/project/specs/archive/phase-2.md contracts; 4 parallel coder agents: auth (SSO/OIDC+RBAC+tokens), pods (state pods+locking+CLI), chaos (fault injection+deterministic clock+terratest), platform (helm+postgres scaling+licensing+team-tier docs)
- Merge → integration verify → web rebuild → website version → tarball → remaining-scope overview

## Stage 11 — Dependency refresh + multi-arch (user request)
- Coder subagent: bump Go modules + npm packages to latest stable compatible versions; bump Dockerfile base images; verify builds/tests; multi-arch (amd64+arm64) build docs
- Orchestrator: verify gates, rebuild web dist, commit, website version, tarball

## Stage 12 — Enterprise release implementation (active)

Canonical delivery ledger:
`docs/enterprise-implementation-status.md`.

- **0.4 — delivered:** true workspaces, strict HTTP/gRPC provider auth,
  workspace/service/token scopes, per-workspace pods/chaos/clocks/Terraform,
  denied-mutation audit, dashboard and CLI management, safe legacy migrations;
  SQLite, live PostgreSQL, frontend, OpenAPI, and packaged-image gates passed.
- **0.5 — delivered (2026-08-27):** persisted test sessions and dashboard
  links, CLI/PR preview workflow, six-file evidence bundles, 12-way
  shared-instance isolation conformance, and AWS P1 (ECR, KMS, SSM,
  EventBridge, Kinesis, CloudWatch Metrics, Step Functions). Release gates
  passed for the full Dockerized Go suite, 35-service conformance, dashboard,
  public site, OpenAPI, live PostgreSQL, and the authenticated packaged image.
- **0.6 — delivered (2026-08-28):** Kubernetes operator and four CRDs,
  durable cross-replica invalidation/live feeds, readiness, Prometheus/OTLP,
  request analytics, multi-region/partition state, deterministic distributed
  schedules, and AWS P2-P3 (41 AWS / 55 total). Full Go/vet/frontend/OpenAPI,
  Helm+CRD, live PostgreSQL, packaged-runtime, authenticated load, and
  two-replica HA gates passed.
- **1.0 — delivered (2026-08-30):** identity/directory lifecycle, enterprise governance,
  sanitized fidelity/replication, and signed commercial/offline distribution
  are delivered. The fidelity slice includes
  bounded emulator/real-cloud capture, portable cassettes, isolated replay and
  structural diff evidence, strict push/pull inventory hydration, renewable HA
  leases, and role-aware dashboard/CLI surfaces. The distribution slice adds
  backward-compatible enforceable entitlements, safe grace/expiry behavior,
  deterministic Ed25519-signed bundles with SPDX/SLSA metadata, offline
  Compose/Helm delivery, release signing helpers, support/security policy, and
  synchronized dashboard/site/OpenAPI docs; public versioned plugin APIs,
  TLS-first remote services, durable events/webhooks, persistent OpenAPI
  mocks, reviewed conformance fixtures, all 22 AWS P4/P5 services, and
  Firestore/KMS gRPC compatibility. The final catalog is 63 AWS / 77 total
  with 300 passing conformance operations, zero failures, and four skips.

Recommended 1.0 implementation order: (1) identity and directory lifecycle
— **delivered 2026-08-28**; (2) governance, quotas, locks, metering, and SIEM
delivery — **delivered 2026-08-28**; (3) capture/replay, diffing, and live
replication — **delivered 2026-08-29**;
(4) signed air-gap/commercial distribution — **delivered 2026-08-30**;
(5) versioned extensibility and generated mocks — **delivered 2026-08-30**;
(6) AWS P4-P5 breadth and deeper fidelity — **delivered 2026-08-30**. Every slice uses the same release
gate below before the next slice becomes a supported claim. Marketplace
publication, private offers, customer-specific production signing, billing,
and staffed contractual SLAs remain external commercial operations rather
than repository implementation claims.

Release gate for each slice: Go tests/build/vet, clean dashboard and public
site builds/tests, SQLite upgrade/backup, live PostgreSQL migration/isolation,
packaged-image smoke, canonical docs/OpenAPI, and accurate conformance status.
