# Traceability: GHA OpenTofu availability for Terratest

Status values: **Planned** until implementation and static verification are complete. This matrix replaces the previous Makefile release plan.

| ID | Requirement / acceptance criterion | Owner | Planned artifact | Verification | Status |
|---|---|---|---|---|---|
| TOFU-1 | CI packaging has `tofu` on the host before `verify-emulator.sh` invokes the Terratest example | CI implementer | `.github/workflows/ci.yml`: `opentofu/setup-opentofu@v1`, `tofu_version: 1.12.6`, before container verification | Setup order inspected; `actionlint -shellcheck=` passed; hosted execution remains pending | Done |
| TOFU-2 | Release validate has the identical host toolchain before container verification | CI implementer | `.github/workflows/release.yml`: same action/version before container verification | Action/version/order match CI; `actionlint -shellcheck=` passed | Done |
| TOFU-3 | Minimal fix reuses existing version and verification behavior | CI implementer | Only the two workflows; no optional script guard | Diff confirms only setup steps; version matches Dockerfile 1.12.6; scripts/product unchanged | Done |
| TOFU-4 | Unrelated user work is preserved; no commit or external execution | Orchestrator | PM evidence and final handoff | Only workflow and PM documentation changes; no hosted run, publishing, staging, reset, cleanup, or commit | Done |

## Verification boundary

The static fix establishes setup ordering and toolchain consistency. Actual `tofu` resolution and Terratest success require a subsequent hosted packaging or release workflow run and must not be represented as already verified.
