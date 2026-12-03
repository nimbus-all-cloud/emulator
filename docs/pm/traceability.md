# Traceability: Makefile release entry points

Status values: **Planned** until implementation and evidence are complete. The earlier local-only release requirement is explicitly superseded.

| ID | Requirement / acceptance criterion | Owner | Planned artifact | Verification | Status |
|---|---|---|---|---|---|
| REL-1 | `make release` verifies with Nx, then publishes to GHCR through the existing Nx target | Build/release implementer | `Makefile`: sequential recipes `npx nx run emulator:verify` then `npx nx run emulator:publish`; phony/help updated to state GHCR publication | `make -n release` confirmed exact commands and order; existing Nx publish target and GHCR script inspected; publishing not invoked | Done |
| REL-2 | Requested hardening entry point works with established terminology | Build/release implementer | `release-hardening` composes `test-race docker-build docker-verify`; `release-harderning` aliases it without a recipe | Both dry-runs showed identical existing checks; all four `make test-race` package suites passed before the release-only correction | Done |
| REL-3 | Repository behavior is reused, not redefined | Build/release implementer | Only `Makefile` changes; Nx dependencies, GHCR registry/image behavior, provenance/SBOM, optional cosign, and workflows remain unchanged | Scoped Make diff and `npx nx show project emulator --json` passed; `make version-check` passed; no scripts/workflows changed | Done |
| REL-4 | No external side effects during implementation verification; user work preserved; no commit | Orchestrator | PM evidence and final handoff explicitly distinguish dry-run from publication | No release/publish/login/push/sign/tag/deploy execution; `tests/conformance/report.json` remains the only unrelated modification; no commit | Done |

## Verification boundary

Required evidence is dry-run resolution/order for all entry points plus non-publishing `make version-check` and `make test-race`. Actual GHCR publication is intentionally unverified and must not be attempted in this task.
