# Continuation plan: restore canonical Make hardening target

**Date:** 2026-12-03
**Scope:** Correct only the release-hardening target/alias wiring in the user-edited `Makefile`; preserve the working Nx release recipe and unrelated formatting.

## Review findings

- GHCR already contains private `emulator` and `operator` packages with `1.2.0` and `latest` tags updated 2026-11-30; `site` is also private. “No images” therefore reflects visibility/access, not missing packages. Do not change visibility in this task.
- Old release failures on 2026-12-02 were CLI build errors removed by the split; they are not a reason to alter the current release recipe.
- Current `release: nx-verify` followed by `npx nx run emulator:publish` is correct and must remain unchanged.
- Current `release-harderning` redundantly depends on `test-race docker-build docker-verify release-hardening`, while canonical `release-hardening` has no recipe. Help advertises only the misspelling.

## Ownership and allowed changes

- **Build/release implementer:** edit only the hardening dependency/alias declarations and necessary hardening help line in `Makefile`.
- **Orchestrator:** review the scoped diff and dry-run evidence; no commits, publication, registry changes, or remote mutations.
- **Preserve:** the `release` recipe, all other user help formatting, `tests/conformance/report.json`, CLI-split work, and unrelated changes.

## MoSCoW

### Must

1. Restore canonical `release-hardening: test-race docker-build docker-verify`.
2. Reduce `release-harderning` to a thin alias: `release-harderning: release-hardening`, with no recipe or direct check dependencies.
3. Keep `.PHONY` declarations for both names. Change help only as necessary to advertise canonical `release-hardening`; optionally leave the misspelled alias undocumented.
4. Leave `release: nx-verify` and its subsequent `npx nx run emulator:publish` recipe byte-for-byte unchanged.
5. Verify with `make -n release-hardening` and `make -n release-harderning`: both must expand the same three existing checks exactly once, with no undefined/no-recipe target behavior. Do not run `make release` or any publish command, including under a recursive dry-run path.
6. Review `git diff -- Makefile` and `git status --short`; confirm no GHCR visibility operation, product edits outside `Makefile`, staging, reset, cleanup, or commit occurred.

### Should

- Keep the fix to two dependency lines plus one help-text correction; do not refactor release or hardening policy.

### Could

- Run `make test-race` as a non-publishing scoped real check only during implementation verification if useful; it is not required for this dependency-only correction.

### Won't (this run)

- Change GHCR package visibility, tags, workflows, Nx configuration, publish scripts, release behavior, or product code.
- Execute publishing, registry login, image push/sign/tag/deploy, or claim the old CLI failures were rerun.
- Restore the removed CLI forced-kill test or modify unrelated files.

## Risks and verification boundary

- **Dry-run duplication:** inspect expanded output to ensure the alias does not repeat checks through multiple dependency paths.
- **External side effects:** hardening dry-runs may contain Docker commands but must not execute them; publishing is entirely outside verification.
- **Private packages:** access must be reviewed separately with appropriate registry authorization if the user wants public images; no remote state is changed here.
- **Concurrent work:** preserve all existing Makefile edits except the explicitly scoped hardening lines/help.

## Exit criteria

Canonical and misspelled hardening commands resolve identically to the three existing checks, release remains unchanged and publish-capable, help uses canonical terminology, dry-run evidence is recorded, and no remote or unrelated local changes occur.
