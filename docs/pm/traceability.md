# Traceability: canonical Make hardening target

Status values: **Planned** until implementation and dry-run evidence are complete. This matrix replaces the previous GHA OpenTofu plan.

| ID | Requirement / acceptance criterion | Owner | Planned artifact | Verification | Status |
|---|---|---|---|---|---|
| HARD-1 | Canonical `release-hardening` owns the existing checks | Build/release implementer | `Makefile`: `release-hardening: test-race docker-build docker-verify`; phony declaration retained | Dry-run expanded each existing check once; no publishing | Done |
| HARD-2 | Requested misspelling is only an alias | Build/release implementer | `Makefile`: `release-harderning: release-hardening`, with no recipe/direct check dependencies | Alias and canonical dry-run outputs matched exactly | Done |
| HARD-3 | Correct Nx release behavior and user formatting are preserved | Build/release implementer | Only hardening dependency/alias lines and necessary canonical help text change | Dry-run confirmed `npx nx run emulator:verify` then `npx nx run emulator:publish`; user help formatting retained; version check passed | Done |
| HARD-4 | Registry/user state remains untouched; no commit | Orchestrator | PM evidence and final handoff | No visibility change, publish/login/push/sign/tag/deploy, staging/reset/cleanup, or commit; unrelated Makefile help/workflow edits preserved | Done |

## Context boundary

GHCR `emulator`, `operator`, and `site` packages are private; emulator/operator `1.2.0` and `latest` tags already exist. Historical CLI build failures are outside this correction. Actual publication and GHCR visibility are intentionally neither executed nor changed.
