# Continuation plan: install OpenTofu for GHA Terratest verification

**Date:** 2026-12-03
**Scope:** Fix the GitHub Actions failure `exec: "tofu": executable file not found in $PATH` by supplying the already-pinned OpenTofu toolchain to the two workflows that invoke host-side Terratest verification.

## Findings

- `scripts/nx/verify-emulator.sh` calls `scripts/verify-terratest-example.sh` on the runner host, so `tofu` must exist in the job's host `PATH`; installing it only inside the emulator image is insufficient.
- `.github/workflows/ci.yml` packaging and `.github/workflows/release.yml` validate both build an image and invoke `scripts/nx/verify-emulator.sh`, but neither currently installs OpenTofu.
- The Dockerfile pins OpenTofu **1.12.6**. Use that same version in CI rather than introducing a second toolchain policy.

## Ownership and allowed changes

- **CI implementer:** modify only `.github/workflows/ci.yml` and `.github/workflows/release.yml`.
- **Orchestrator:** review placement, version consistency, scope, and verification evidence.
- **Preserve:** `tests/conformance/report.json`, existing Makefile changes, the CLI split, and every unrelated worktree change. No commits.

## MoSCoW

### Must

1. In `.github/workflows/ci.yml`, add a step using `opentofu/setup-opentofu@v1` with `tofu_version: 1.12.6` in the **packaging** job before **Build and verify emulator container image**. This ensures the setup action updates the host environment before `verify-emulator.sh` launches the Terratest example.
2. In `.github/workflows/release.yml`, add the identical setup step in **validate** before **Build and verify container images**.
3. Reuse the official setup action and existing scripts; do not add download logic, change the scripts, alter image contents, or introduce a different OpenTofu version.
4. Verify statically that both setup steps occur before their respective container-verification steps and use identical action/version inputs. Run YAML parsing or `actionlint` only if already available; otherwise inspect the scoped diff without installing new tools.
5. Audit status/diff so only the two workflows and these PM documents are task artifacts. Confirm unrelated modified files, especially `tests/conformance/report.json`, were not rewritten.

### Should

- Keep step names consistent, for example **Install OpenTofu**, and placement adjacent to the existing container build/verification step for straightforward review.

### Could

- Add `command -v tofu` to `scripts/verify-terratest-example.sh` only if a clearer early failure is separately justified. Prefer omitting it for this minimal fix: setup-opentofu already owns installation/PATH, and the existing failure already identifies the missing executable.

### Won't (this run)

- Modify `verify-emulator.sh`, `verify-terratest-example.sh`, Dockerfile, Go code, Terratest fixtures, product files, or release behavior.
- Execute tests, container builds, workflow publishing, or actual GHA runs.
- Add tool version matrices, caches, dependencies, commits, or broad workflow refactoring.

## Verification and risks

- **Required evidence:** scoped workflow diff shows both jobs install OpenTofu 1.12.6 before host-invoked container verification; YAML remains structurally valid; no script change is needed.
- **Runtime validation boundary:** this planning task does not run GHA or Terratest. The implementer should report that actual hosted-runner resolution remains verified by the next packaging/release workflow execution, not claim a local fix was runtime-tested.
- **Action supply-chain/version drift:** retain the requested `opentofu/setup-opentofu@v1` convention; do not silently substitute another action or floating OpenTofu version.
- **Concurrent changes:** use exact localized edits and scoped diff review; never reset, clean, stage, or broadly format the worktree.

## Exit criteria

Both affected GHA jobs install the Dockerfile-matching OpenTofu before host-side Terratest verification, no other product/script files change, static validation is recorded, and the final handoff clearly states that workflows/tests were not executed.
