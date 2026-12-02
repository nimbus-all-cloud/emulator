# SPEC-PHASE2 — Team-Deployable (Roadmap Phase 2)

> Historical delivered-phase contract. Paths and environment notes are
> preserved for traceability; current locations are defined in
> [Repository layout and ownership](../../repository-layout.md).

Implements roadmap Phase 2. Backward compatibility is sacred: **everything is
OFF by default** — NIMBUS_AUTH unset means today's open behavior, chaos off,
licensing informational only. Full `go test ./...` must stay green with zero
env vars set. Stdlib-only; no new go.mod deps.

> Historical scope note: this file records the Phase 2 contract. The
> informational-only licensing clause below is superseded for the 1.0
> development line by `docs/project/specs/distribution.md`, which defines enforceable
> entitlements, safe expiry, and signed offline delivery while retaining
> enforcement-off compatibility by default.

## Seams already on main (do not re-create)
- `internal/app` — Options{Gateway, DB, Logger}; extension markers PODS/CHAOS/LICENSING in `app.New` (insert wiring at YOUR marker only).
- `adminapi.ExtraMigrations() []db.Migration` (stub → auth owns), applied in app.New.
- `adminapi.ProviderInterceptor(store) gateway.Interceptor` (stub → auth owns), registered on the router in app.New when non-nil.
- `gateway.Router.AddInterceptor(Interceptor)` — `Interceptor func(provider, service string, next http.Handler) http.Handler`, applied post-resolution.
- `db.NowFunc` — overridable clock for all db timestamps.
- `adminapi.Deps.Extra []ExtraMount{Pattern, Handler}` — extra /api/v1 routes (see adminapi.go Router).
- `cmd/nimbus` registry dispatcher — add subcommands via `registerCommand(name, usage, fn)` in your own file's init(); NEVER edit main.go.
- Route/mount pattern reference: `terraform.RegisterRoutes(root, store)`.

## 1. Auth & RBAC (branch `auth`)
Package `internal/auth` + `internal/adminapi/auth.go` + dashboard UI.

**Schema** (via ExtraMigrations, prefix `auth/`):
`auth_users(id, username UNIQUE, display_name, role, password_hash, oidc_sub, created_at, updated_at)`; `auth_tokens(id, name, token_hash UNIQUE, role, workspace, expires_at, created_at, last_used_at)`; `auth_settings` single-row (auth_enabled, oidc JSON config) — or reuse existing settings table if suitable (check adminapi settings handler first; prefer reuse).

**Roles**: `admin` (everything), `developer` (resources/pods/chaos read-write, no user/token admin, no force-unlock), `viewer` (read-only GET).

**Behavior**:
- Disabled (default): ProviderInterceptor returns nil; auth routes return 404; everything open. When `NIMBUS_AUTH=1` (or settings.auth_enabled):
  - Admin API (all /api/v1/** except GET /health, /api/v1/auth/*) requires `Authorization: Bearer <token>` or session cookie; role enforced per endpoint class (viewer GET-only, developer no /users|/tokens admin, admin all).
  - Provider calls (via ProviderInterceptor): if `NIMBUS_AUTH_PROVIDER=1` also require Bearer; else left open (documented default).
  - Bootstrap: on first enable, create admin user `admin` with random password printed to log once, or from `NIMBUS_ADMIN_PASSWORD`.
- Passwords: salted SHA-512 (100k iterations, hex) — interim until x/crypto allowed; document.
- Tokens: `nim_<64 hex>` random; stored SHA-256 hashed; expiry enforced; `last_used_at` updated.
- OIDC (authorization code flow, stdlib): env `NIMBUS_OIDC_{ISSUER,CLIENT_ID,CLIENT_SECRET,REDIRECT_URL}`; discovery `/.well-known/openid-configuration`; `GET /api/v1/auth/oidc/login` → redirect with state+nonce cookies; `GET /api/v1/auth/oidc/callback` → code exchange, verify id_token (RS256 via JWKS, iss/aud/exp/nonce), map to user by `sub` (auto-create as `developer`), set session cookie (`nim_sess`, HMAC-signed, 12h). `GET /api/v1/auth/me` returns current principal. `POST /api/v1/auth/logout`.
- Admin routes: `GET/POST /api/v1/users`, `PATCH/DELETE /api/v1/users/{id}` (admin); `GET/POST /api/v1/tokens`, `DELETE /api/v1/tokens/{id}` (self or admin); token POST response shows plaintext ONCE.
- Per-developer sandboxes: token may carry `workspace`; document that workspace = pod naming convention `ws-<user>` (full isolation lands with pods workspaces); enforce nothing yet.

**UI** (web/src): you OWN web/src edits this phase: `pages/Login.jsx` (password form + "Sign in with SSO" button when OIDC configured — expose `GET /api/v1/auth/config` public route), auth context/fetch wrapper attaching Bearer from localStorage, route guard in App.jsx, Settings page gains "API Tokens" section (create/list/revoke). Follow existing Theme/Tailwind patterns; keep dark mode working. Run `npm run build` (work in /tmp copy if node_modules missing — npm may be slow; vendored dist update not required, orchestrator rebuilds).

**Tests**: internal/auth unit tests (password, token, session, RBAC matrix via httptest on an app instance with NIMBUS_AUTH=1: viewer 403 on POST, developer 403 on /users, admin 200); OIDC flow test against httptest mock IdP (discovery + JWKS with generated RSA key). Env cleanup after tests (t.Setenv).

## 2. State pods + locking (branch `pods`)
Package `internal/pods` + `cmd/nimbus/pod.go`.

**Schema** (`pods/` migrations, applied at app.go PODS marker): `pods(name PK, description, size_bytes, blob BLOB/BYTEA, created_at, updated_at)`; `pod_locks(name PK, owner, acquired_at, expires_at)`.

**Snapshot format**: reuse terratest/snapshot.go approach (VACUUM INTO → gzip). Extract shared logic if trivially movable; otherwise duplicate (small) — do NOT import terratest (test helper) from prod code.

**API** (register at PODS marker, pattern `/api/v1/pods...`):
- `GET /api/v1/pods` → list (name, size, created_at, lock status)
- `POST /api/v1/pods` {name, description?} → snapshot CURRENT state into pod
- `GET /api/v1/pods/{name}` → download snapshot blob (application/gzip)
- `PUT /api/v1/pods/{name}` → upload blob as new/updated pod (this is `push`)
- `POST /api/v1/pods/{name}/load` → restore pod into live state (requires lock held by caller: header `X-Nimbus-Owner`; 409 if locked by other; admin role may `?force=true`)
- `DELETE /api/v1/pods/{name}`
- `POST /api/v1/pods/{name}/lock` {owner, ttl_s?} / `DELETE .../lock` (owner or force)
- Load safety: refuse load when store is Postgres in Phase 2? NO — implement restore for sqlite via VACUUM/ATTACH; for Postgres implement per-table delete+insert in one tx (generic: enumerate tables from information_schema, copy rows via JSON). If Postgres restore proves too complex, return 501 with clear message and document sqlite-only restore (pods save/download must still work on Postgres via copying rows OUT into a sqlite snapshot file). Choose pragmatism, document choice.
- Restore must be concurrency-guarded (single-flight mutex) and followed by no restart — services read through db helpers so state is live.

**CLI** (`cmd/nimbus/pod.go`, registerCommand "pod"):
`nimbus pod list|save NAME|load NAME|delete NAME --endpoint URL [--token T]`;
`nimbus pod push NAME --file state.db.gz|pull NAME --file out.gz` (push = PUT blob; pull = GET blob). Uses NIMBUS_ENDPOINT env fallback.

**Tests**: save→mutate→load round-trip restores resources; lock conflict 409; force path; push/pull CLI against httptest app; concurrent load single-flight.

## 3. Chaos + deterministic clock (branch `chaos`)
Package `internal/chaos` + `terratest/chaos.go` + `web/src/pages/dashboard/Chaos.jsx`.

**Schema** (`chaos/` migrations at CHAOS marker): `chaos_rules(id PK, namespace, provider, service, path_pattern, latency_ms, error_rate REAL, error_status, error_body, enabled, created_at)`; `chaos_clock(id single-row, frozen INT, frozen_time TEXT, rate REAL)` — or settings table if simpler.

**Engine**: `chaos.New(store) *Engine`; `Engine.Interceptor() gateway.Interceptor` — on each provider call: match rules (namespace from `X-Nimbus-Namespace` header, ""=global rules apply to all; most-specific rule wins); apply latency (sleep), then with probability error_rate short-circuit with error_status+error_body (default 503 `{"error":"chaos injected"}`; 429 gets Retry-After: 1). Interceptor must be cheap when no rules (cache rules with 1s TTL).
**Clock**: `Engine` owns clock state; `POST /api/v1/chaos/clock {frozen:bool, time:RFC3339, rate:float}` sets `db.NowFunc` (frozen → constant; rate → scaled from anchor); `GET` returns state; `DELETE` resets to real time. Latency sleeps must respect frozen clock (real sleep, but document).

**Routes** (CHAOS marker, `/api/v1/chaos...`): `GET/POST /api/v1/chaos/rules`, `PATCH/DELETE /api/v1/chaos/rules/{id}`, clock routes above.

**Terratest support** (`terratest/chaos.go`): `type ChaosRule` mirroring API; `func WithChaos(rules ...ChaosRule) Option` (posts rules after boot); `func (i *Instance) FreezeClock(t testing.TB, at time.Time)` / `AdvanceClock`/`ResetClock`. Include tests (latency measurable, error rate ~expected over N calls, frozen clock reflected in a created resource's created_at).

**UI**: ONLY create `web/src/pages/dashboard/Chaos.jsx` (rules table + add-rule form + clock controls, fetch /api/v1/chaos/*, follow existing dashboard styling incl. dark mode). DO NOT edit App.jsx/nav (orchestrator wires routes post-merge). Note the route path `/dashboard/chaos` in your report.

**Tests**: rule CRUD, match precedence (service-specific beats global), latency/error injection through a real S3 call, clock freeze reflected in db timestamps, namespace scoping.

## 4. Platform: Helm, scaling, licensing, Team tier (branch `platform`)
`deploy/`, `internal/licensing`, `cmd/nimbus/license.go`, docs.

**Helm** (`deploy/helm/nimbus/`): Chart.yaml (appVersion 0.3.0-phase2), values.yaml (image repo nimbus/nimbus, tag, replicas, service, ingress, persistence PVC for sqlite, `postgres.external` DATABASE_URL secret wiring, resources, autoscaling, podSecurityContext), templates: deployment, service, ingress, pvc, hpa, serviceaccount, secrets (external database-url), NOTES.txt. Templates must pass `helm template` render (if helm unavailable, validate YAML structure carefully by hand). No docker build required.
**K8s raw manifests** `deploy/k8s/` minimal (deployment+service+pvc) for helm-less users.
**Operator**: document in deploy/README.md as deferred to Phase 3 with design sketch — do NOT scaffold Go operator code.
**Scaling doc** `docs/scaling.md`: stateless replicas on shared Postgres, what lives in DB (all state incl. pods/chaos/audit), limits (in-memory caches, SSE locality), LB notes, CI-at-org-scale topology.

**Licensing** (`internal/licensing`): ed25519-signed license: payload JSON {tier: community|team|enterprise, subject, expires_at, max_workspaces} + base64 signature; `Parse/Verify` with embedded community public key; `Issue` helper (used by CLI keygen). Load from `NIMBUS_LICENSE_FILE`; absent → community tier. Routes at LICENSING marker: `GET /api/v1/license` → {tier, subject, expires_at, valid}. Enforcement: informational only in Phase 2 (document "honor system; hard gates land in Phase 3").
**CLI** (`cmd/nimbus/license.go`): `nimbus license verify PATH`, `nimbus license issue --key PRIV --tier team --subject "Acme" --days 365`, `nimbus license keygen` (prints ed25519 keypair gen guidance — vendor keeps private key; embed generated PUBLIC key? No: public key is compiled into internal/licensing as the vendor key; keygen is for the vendor to rotate — document).
**Docs**: `docs/licensing.md` (tiers, issue/verify/install, what gates exist), `docs/teams.md` (Team tier usage: auth on, pods sharing, chaos in CI, helm deploy); pricing/packaging section appended to README? NO — README already long; add links only. Update `apps/site/src/docPages.js` for new public pages; the site imports canonical Markdown directly and no mirror trees are maintained.

## Environment notes (ALL agents) — UPDATED
- `bash /mnt/agents/output/scripts/ensure-go.sh` FIRST (restores toolchain + warm module cache), `export PATH="$HOME/.local/bin:$PATH"`. Then build with `GOPROXY=off go build ./...` (cache is warm; network is throttled ~1KB/s per connection — avoid all module downloads).
- Shared repo /mnt/agents/output/app (never edit directly). Worktree: `git -C /mnt/agents/output/app worktree add /mnt/agents/output/worktrees/<branch> -b <branch>`.
- Never `git worktree prune`. If git index.lock finalize fails (ENODATA), stage with GIT_INDEX_FILE in /tmp and copy back.
- gofmt clean; `GOPROXY=off go test ./...` green before commit. Commit on your branch; orchestrator merges.
- File-conflict contract: touch ONLY your assigned paths (auth: internal/auth, internal/adminapi/auth*.go, ext_stubs.go implementations, web/src; pods: internal/pods, cmd/nimbus/pod.go, app.go PODS marker lines only; chaos: internal/chaos, terratest/chaos*.go, web Chaos.jsx only, app.go CHAOS marker only; platform: deploy/, internal/licensing, cmd/nimbus/license.go, app.go LICENSING marker only, docs/licensing+teams+scaling.md). openapi.yaml: nobody edits (orchestrator updates at merge if needed).
