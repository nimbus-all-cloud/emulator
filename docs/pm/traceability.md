# Traceability: Flagsmith default feature delivery

Status values: **Implemented** where code/tests/docs evidence exists in this run; **Pending** where only manual/live smoke remains.

| ID | Requirement | Wave / owner | Artifact | Verification | Status |
|---|---|---|---|---|---|
| FG-1 | Flagsmith (default) evaluates only `dashboard`; env fallback preserved | Backend | `featuregate.Gate` retained; `ConfigFromEnv/ConfigFromOsEnv`, `FlagsmithGate`, evaluator seam; `app.Options.Features` unchanged | `go test ./pkg/featuregate/... -count=1` (PASS, incl. race run) | Implemented |
| FG-2 | Dynamic on/off requires no rebuild/restart | Backend | Atomic cached snapshot with `Start`/`Close`; per-request `webui` dashboard callback | `go test ./pkg/webui/... ./pkg/app/...` (PASS); manual live toggle smoke recommended | Implemented (code/tests); live smoke Pending |
| FG-3 | Startup/outages use env or last known-good value safely | Backend | Env-first composition and bounded polling/timeouts; failures retain prior snapshot; missing server key falls back to env | featuregate tests for fallback/override/disabled/evaluator errors (PASS) | Implemented |
| FG-4 | Auth and correctness are never gated | Backend | UI-only consumption; no auth/API/migration/provider middleware changes | existing app/webui tests pass; no auth/provider routing code gated | Implemented (by design + regression tests) |
| FG-5 | Self-host deployment is reproducible and optional | Infra | `compose.flagsmith.yaml`, `.env.example`, pinned open-source services/database, persistence/health/private networking; base compose defaults Flagsmith on but does not require overlay | Base/overlay and `make compose-check` PASS; disposable stack health 200 and invalid key 403; resources removed | Implemented; live Nimbus toggle Pending |
| FG-6 | Operators can configure and recover with clear documentation | Docs | `docs/feature-delivery.md`, ADR 0002, INTERFACES, architecture/frontend-separation/core spec updates | docs updated in this run | Implemented |
| FG-7 | Existing user work and unrelated behavior are preserved | Orchestrator | Scoped diff; no user `Makefile`/`README.md` content changes for this feature | focused gofmt/build/vet/race tests pass; unrelated `TestValidationHistoryIsWorkspaceScopedAndRoundTripsEvidence` fails reproducibly | Implemented (with unrelated full-suite failure noted) |

## Assumption gate

Implementation must confirm the pinned Flagsmith image, compatible backend integration, and open-source license from official sources before adoption. Polling is eventually consistent; no identity targeting, entitlement, browser token, or mandatory Flagsmith dependency is introduced.
