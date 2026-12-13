# Backend worklog

## 2026-12-04 — compliance anchor

- Owned paths: `pkg/featuregate/**`, `pkg/app/**`, `pkg/webui/**`, `docs/INTERFACES.md`, and this worklog only.
- Read contracts: existing `Gate`, `Set`, `Static`, `Defaults`, `FromEnv`, dashboard boolean parsing/errors, and `app.Options.Features` injection remain compatible; planning documents define the optional Flagsmith behavior.
- Constraints: Go standard library for Flagsmith; bounded timed GET `/api/v1/flags/` with `X-Environment-Key`; environment fallback before success and last-known-good afterward; unknown flags ignored; safe concurrency and idempotent close.
- App owns and closes only a gate it constructs, every post-construction error cleans it up, and polling starts only after successful app construction. Injected gates remain caller-owned.
- Dashboard presentation is evaluated per request. No auth, admin, provider, licensing, or correctness path may be gated.
- Existing user edits to `Makefile`, `README.md`, and other unowned files must remain untouched.

## 2026-12-04 — implementation

- Added the five-variable registry and `dashboard` semantics to `docs/INTERFACES.md`.

## 2026-12-05 — defaults/docs alignment (ADR 0002)

- Updated `.env.example` and confirmed `compose.yaml` default `NIMBUS_FLAGSMITH_ENABLED:-1` (Flagsmith default, env fallback retained).
- Aligned docs to ADR 0002: `docs/feature-delivery.md`, `docs/architecture.md`, `docs/frontend-separation.md`, `docs/project/specs/core.md`, `docs/pm/plan.md`, `docs/pm/traceability.md`.
- Verification (this run): `gofmt -l` clean (changed Go files); `go vet ./pkg/featuregate ./pkg/app ./pkg/webui ./cmd/server` PASS; `go vet ./...` PASS; `go build ./...` PASS; `go test ./pkg/featuregate/... -count=1 -race` PASS; `go test ./pkg/webui/... -count=1` PASS; targeted `go test ./pkg/app/... -run 'TestNew|TestBanner|TestUI|TestFeature|TestServe|TestShutdown|TestPlugin|TestAudit|TestAuth|TestHTTP|TestCSRF|TestWorkspace|TestProvider|TestValidate|TestHandle|TestQuota|TestRuntime|TestStore' -count=1` PASS.
- Known unrelated failure (pre-existing): `TestGovernanceQuotaRejectsAndCompensatesProviderNativeState/gcp` times out (`context deadline exceeded`) when running full `pkg/app` suite; unchanged by this work.
- Not run: `docker compose config` smoke, live Flagsmith toggle smoke (needs running Flagsmith + env key + `dashboard` feature).

## 2026-12-10 — optional Flagsmith completion

- Restored `NIMBUS_FLAGSMITH_ENABLED=0` as the default and made an enabled missing server key a startup error; disabled mode needs no key.
- Reworked polling for one bounded array request, immediate refresh, non-overlapping intervals, known-key-only updates, last-known-good failures, cancellation, idempotent close, and synchronized snapshots.
- App-owned gates now have deferred error cleanup and start only after composition succeeds; injected gates remain caller-owned. Web UI resolves dashboard state on every request and nil defaults to enabled.
- Added focused HTTP, failure, lifecycle, concurrency, app configuration, and runtime UI tests.
- Verification (2026-12-10): `gofmt` completed; `go test -race -count=1 ./pkg/featuregate ./pkg/webui ./pkg/app` PASS (`featuregate` 1.342s, `webui` 1.170s, `app` 17.409s). `git diff --check` on owned paths passed before the final test run.

## 2026-12-10 — ADR 0002 contract correction

- Issue: the resumed optional-only brief conflicted with the newer accepted ADR 0002 → restored default `NIMBUS_FLAGSMITH_ENABLED=1`, empty-key environment fallback, and matching app/config tests and interface documentation.
- Verification: `go test -race -count=1 ./pkg/featuregate ./pkg/webui ./pkg/app` PASS; `go vet ./...` PASS; `go build ./...` PASS.
