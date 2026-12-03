# Continuation traceability

Status values: **Planned** until the linked artifact and verification are complete.

| ID | Requirement | Owner | Planned implementation / evidence | Verification | Status |
|---|---|---|---|---|---|
| TR-1 | Clearer non-overlapping edges | Frontend | Deterministic route/label separation in `dashboard/src/topology.js` and its use in `dashboard/src/pages/dashboard/Topology.jsx` | Focused geometry tests passed; real Chrome light/dark dense-graph check passed for direction, selection, drag, zoom/pan, auto-layout, and reset | Done |
| TR-2 | Readable resource references | Frontend | Legible relationship labels and complete, accessible source/target IDs in `Topology.jsx` connection inspector | Rendering assertions passed; browser inspection confirmed complete wrapped IDs and incoming/outgoing direction in both themes | Done |
| TR-3 | Dashboard tests/build | Frontend | Focused regressions plus existing dashboard coverage; no product changes outside scoped Topology files/tests | `npm --prefix dashboard test`: 67 passed, 1 pre-existing environment-dependent skip; `npm --prefix dashboard run build`: passed | Done |
| TR-4 | Emulator overview and sourced comparison | Orchestrator | `docs/emulator-overview-and-comparison.md` covering Nimbus, LocalStack, MiniStack, MiniBlue, and Floci GCP | `make docs-check` passed; factual rows use dated primary citations; unknowns and version-sensitive claims are explicit | Done |

## Scope guard

The separate CLI-split finalization is outside every row above. Planning changes are limited to `docs/pm/plan.md` and this file; implementation must not include CLI files or create a commit.
