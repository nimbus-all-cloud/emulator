# Continuation plan: topology readability and emulator comparison

**Date:** 2026-12-03

**Scope:** Only the dashboard architecture diagram's arrows/resource references, plus an emulator overview and sourced product comparison.

**Baseline:** `docs/STATUS.md` records 77 registered services across AWS, Azure, and GCP and a passing 61-test dashboard baseline. These are historical claims to recheck, not evidence for this continuation.

## Ownership and deliverables

- **Orchestrator:** research and write `docs/emulator-overview-and-comparison.md`; verify that every comparison claim has a source; integrate final results.
- **Frontend:** update only `dashboard/src/pages/dashboard/Topology.jsx`, `dashboard/src/topology.js`, and focused tests under `dashboard/test/` as needed. Preserve existing graph data, interactions, and page structure unless a readability fix requires a localized change.
- **Explicit exclusion:** the separately finalized CLI-split commit is untouched. Do not modify, rebase, or commit its files. No other product features or redesigns.

## MoSCoW

### Must

1. **Clear, non-overlapping edges (frontend).** Replace shared midpoint/identical-curve routing with deterministic separated paths and label placement for parallel, opposing, vertical, cyclic, and dense representative graphs. Clip paths to endpoint cards, keep arrow direction unambiguous, and prevent coincident edges, labels crossing unrelated resource cards, and label-on-label/container-title collisions in covered fixtures. Where arbitrary graph crossings are unavoidable, separate the paths rather than promising a globally planar layout.
2. **Readable resource references (frontend).** Make relationship labels and endpoint identities legible at normal zoom in light/dark modes. Preserve human-readable relationship text and expose complete source/target resource IDs in the connection inspector with wrapping or an equivalent accessible treatment; do not rely on color, truncation, or hover alone.
3. **Dashboard verification (frontend).** Add focused geometry/routing and reference-rendering regressions to the existing Node tests, then run `npm test` and `npm run build` in `dashboard/`. Exercise the affected Topology view with a representative dense graph and confirm selection, dragging, zoom/pan, auto-layout, and incoming/outgoing inspection still work.
4. **Overview and sourced comparison (orchestrator).** Document Nimbus's purpose, local startup, ports/auth model, multi-cloud scope, dashboard/proxy/IaC workflows, persistence, and relevant operational limitations using repository documentation and current primary sources. Compare Nimbus with LocalStack, MiniStack, MiniBlue, and Floci GCP on supported clouds/services, API fidelity, UI/observability, Terraform/SDK workflows, persistence, deployment, licensing/pricing, and project activity. Use a claim-by-claim source list with publisher, title, URL, and access date; clearly mark unknowns rather than inferring parity.

### Should

- Keep routing stable across refreshes and compatible with manual node positions; avoid movement or flicker when selection changes.
- Add a compact dense-topology visual fixture or browser check if the existing E2E setup can support it without unrelated infrastructure work.
- Distinguish vendor-supported capabilities from community/project claims and note source/version dates in the comparison.

### Could

- Reuse the existing graph guide to explain separated relationship lanes only if the implemented behavior needs explanation.
- Link the comparison from an existing documentation index when that index already has a natural location.

### Won't (this run)

- Change cloud emulation behavior, topology inference semantics, resource data, APIs, dashboard navigation/theming, or unrelated pages.
- Introduce a graph/layout dependency, perform a general Topology redesign, or alter the CLI split.
- Treat service counts, checkmarks, or marketing statements as verified compatibility evidence without qualification.

## Implementation sequence

1. Frontend adds failing focused cases for shared endpoints, opposite directions, vertical/back edges, labels near cards, and full resource addresses; capture the existing test baseline before editing.
2. Frontend introduces small pure routing/label-layout helpers in `src/topology.js`, consumes them in `Topology.jsx`, and preserves current selection and interaction behavior.
3. Frontend runs focused tests, the complete dashboard suite, production build, and a real dense-graph browser check; record commands and limitations in the handoff.
4. Orchestrator independently researches official documentation/repositories/pricing for all five products and produces the overview/comparison with inline citations and a dated source appendix.
5. Orchestrator checks every row against the traceability matrix and reviews the diff to ensure only scoped dashboard and documentation files changed. No commit is created by this planning task.

## Risks and mitigations

- **Collision-free routing is not guaranteed for arbitrary graphs.** Define representative fixtures, separate coincident paths/labels, and report residual crossings honestly.
- **Canonical/manual layouts can invalidate routes after dragging.** Derive routes from effective positions and test auto-layout plus manually moved nodes.
- **Dense SVG labels can remain unreadable when zoomed out.** Keep inspector references complete and accessible; verify normal zoom and both themes instead of adding more on-canvas text.
- **Existing source-level UI tests are brittle.** Prefer pure geometry assertions and focused behavior checks over broad JSX snapshot/source matching.
- **MiniStack/MiniBlue names may be ambiguous and competitor facts change.** Resolve exact official project/vendor identities before comparing; use primary, dated sources and mark unavailable evidence as unknown.
- **Concurrent CLI finalization creates diff conflicts.** Restrict frontend edits to the named Topology files/tests and never stage or modify CLI work.

## Exit criteria

All Must items are delivered, traceability rows point to concrete artifacts and verification, dashboard tests/build and the dense-graph scenario pass, and the comparison contains no unsupported claims. Any blocked browser check or unverifiable competitor fact is disclosed in the final handoff rather than silently omitted.
