# Continuation plan: Makefile release entry points

**Date:** 2026-12-03
**Scope:** Add the requested Make entry points by composing existing repository/Nx checks and publication behavior. This supersedes the earlier incorrect assumption that `make release` is local-only.

## Findings and required behavior

- Legacy `/Users/rodrigocarvalho/projects/personal/mvps/nimbus/Makefile` ran build followed by the Nx release target; current `project.json` instead exposes `emulator:verify` and `emulator:publish`.
- `emulator:publish` executes `scripts/nx/publish-emulator.sh`, which pushes multi-arch emulator and default operator images to GHCR with provenance/SBOM and optional cosign signing. Its own `version:check` dependency remains intact.
- **`make release` must run `npx nx run emulator:verify` and then, only after success, `npx nx run emulator:publish`.** These are sequential recipe lines, not independent/parallel dependencies. Help must explicitly say it verifies and publishes release images to GHCR.
- `make release-hardening` remains the canonical hardening entry point composing existing `test-race`, `docker-build`, and `docker-verify`; `make release-harderning` is a thin alias for the user's requested spelling.
- Historical 32-way forced-kill hardening was removed with the CLI split and is not restored or recreated.

## Ownership and allowed changes

- **Build/release implementer:** modify only `Makefile`, including `.PHONY`, target recipes/dependencies, and concise help text.
- **Orchestrator:** review scope and verification evidence. No commits and no publishing.
- **Preserve:** the user's modified `tests/conformance/report.json`, the CLI split, and all unrelated worktree changes. Do not format, regenerate, stage, reset, or clean them.

## MoSCoW

### Must

1. Add `release` with sequential Nx verify-then-publish recipes exactly as above; a verification failure must prevent publication through normal Make failure propagation.
2. Add `release-hardening` using only existing hardening checks and `release-harderning` as its no-recipe alias.
3. Declare all three targets phony. Help advertises `release` as GHCR publishing and uses canonical `release-hardening` terminology.
4. Verify target resolution and command order with `make -n release`, `make -n release-hardening`, and `make -n release-harderning`. Inspect `project.json`/publish script wiring without invoking `emulator:publish` or the script.
5. Run only non-publishing scoped real checks: `make version-check` and `make test-race`. Dry-run Docker wiring; do not execute release, publish, image pushes, registry login, signing, tagging, or deployment.
6. Audit `git status --short` and `git diff -- Makefile`; confirm the conformance report was not rewritten and only `Makefile` plus these PM documents are task artifacts.

### Should

- Warn through help wording, not a new prompt/guard, that `release` has external publication side effects.
- Keep existing Nx target dependencies and environment-based registry/image/signing behavior unchanged.

### Could

- Keep the misspelled hardening alias undocumented in help while ensuring it resolves.

### Won't (this run)

- Execute publishing or change publication scripts, Nx configuration, workflows, versioning, credentials, or release policy.
- Restore deleted CLI hardening assets, add scripts/tests, add `release-check`, or touch other product files.
- Commit or alter `tests/conformance/report.json`.

## Verification sequence and risks

1. Implement the three targets and help/PHONY updates.
2. Dry-run all three; confirm `release` lists `emulator:verify` before `emulator:publish` and no alias behavior diverges. Inspect dry-run output for recursive-make execution before relying on it.
3. Run `make version-check` and `make test-race`; report pre-existing failures without expanding scope.
4. Audit the scoped diff/status and preserve the conformance report.
5. **Risk:** dry-run text is not publication evidence. Final handoff must explicitly state that GHCR publication was not executed or verified remotely.
6. **Risk:** Nx verification may be cached. Do not add bypass flags or change cache policy in this task; report the exact command behavior.

## Exit criteria

Both literal requested commands and canonical hardening resolve; `release` is Nx verify-then-publish with accurate GHCR help; no new release behavior is introduced; dry-runs/scoped checks are recorded; no publish or commit occurred; user changes remain intact.
