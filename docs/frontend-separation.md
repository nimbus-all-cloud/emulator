# Public Site and Embedded Dashboard

Nimbus has two intentionally independent frontend deliverables. This boundary
keeps public marketing deployment concerns out of the emulator image while
ensuring every Docker image still contains its operational dashboard.

## Ownership boundary

| Project | Routes | Runtime dependency | Deployment artifact |
|---------|--------|--------------------|---------------------|
| `apps/site/` | `/`, `/docs/*` | None; fully static | `apps/site/dist/` for a public static host |
| `apps/emulator/dashboard/` | `/dashboard/*`, `/login` | Same-origin Nimbus admin API | Embedded into the Go binary and Docker image |
| `apps/site/docs/` | Curated public Markdown source | Imported only by `apps/site` | Compiled into the public-site JavaScript bundle |
| `docs/` | Internal project and maintainer documentation | None | Repository only |

The emulator Docker build context is `apps/emulator/`. It can copy the
operational dashboard but cannot read the sibling public-site source. The site
uses `apps/site/` as its complete Docker context, so internal root
documentation is structurally unavailable to it.

## Runtime routes in the emulator

The emulator owns these browser-facing routes:

| Route | Behavior |
|-------|----------|
| `/` | Headless JSON status when the gate is off; temporary redirect to `/dashboard` when on |
| `/dashboard/*` | `404` when the gate is off; embedded operational SPA when on |
| `/login` | `404` when the gate is off; embedded dashboard login route when on |
| `/docs/*` | Redirect to the public site when `NIMBUS_SITE_URL` is configured |
| `/assets/*` | `404` when the gate is off; content-hashed embedded dashboard assets when on |

### Dashboard recovery gate

`NIMBUS_DASHBOARD_ENABLED` supplies the initial and offline fallback value. The
published image, source builds, Compose, Helm, and raw manifests default it to
`1` so the flagship artifact always contains its operational dashboard.
Operators may set it to `0` for an emergency recovery/headless run. Flagsmith
OSS is the default remote provider (`NIMBUS_FLAGSMITH_ENABLED=1`) and can
toggle the dashboard on subsequent requests without a restart; missing key,
failures, or outages retain the last known-good/fallback value. See
[Feature delivery](feature-delivery.md).

Accepted values are `1/true/yes/on` and `0/false/no/off` (case-insensitive).
An invalid explicit value stops startup rather than selecting an accidental
mode. The switch only controls presentation routes: provider APIs, admin APIs,
authentication, authorization, migrations, and the SDK proxy continue
unchanged. It is therefore not a security or license boundary.

If `NIMBUS_SITE_URL` is unset, documentation redirects fall back to the
project's canonical GitHub documentation directory. Set it to the public site
origin without a trailing `/`, for example:

```bash
docker run --rm -p 1704:1704 -p 127.0.0.1:1705:1705 \
  -e NIMBUS_SITE_URL=https://www.nimbus.example \
  ghcr.io/nimbus-emulator/emulator:1.1.0
```

The request `/docs/quickstart` then redirects to
`https://www.nimbus.example/docs/quickstart`. Because this is runtime
configuration, one published image works with development, staging, and
production website domains.

## Public-site workflow

From the repository root:

```bash
npm --prefix apps/site install
npm --prefix apps/site run dev       # http://localhost:5174
npm --prefix apps/site test
npm --prefix apps/site run build     # writes apps/site/dist/
```

Publish `apps/site/dist/` to a static host and configure an SPA fallback to
`index.html`. The committed `apps/site/public/_redirects` covers hosts compatible
with the Netlify redirects format.

The public site never calls `/api/v1`. Provider counts and installation text
are build-time content, so the site remains available even when no emulator is
running.

## Sidebar behavior

The embedded dashboard and public documentation use the same navigation
contract. On desktop, the menu is fixed to the viewport while its navigation
list scrolls independently from page content. Use the menu button or
`Ctrl+B` (Windows/Linux) / `⌘B` (macOS) to hide or restore it; the desktop
preference is stored in the browser. On smaller screens the menu remains an
overlay, the same shortcut toggles it, and `Escape` closes it. Keyboard
shortcuts are ignored while focus is in an input, select, textarea, or editable
content.

## Dashboard workflow

Run the Go gateway and dashboard dev server separately:

```bash
cd apps/emulator
NIMBUS_DASHBOARD_ENABLED=1 go run ./cmd/server

# In another shell, from apps/emulator/
npm --prefix dashboard install
npm --prefix dashboard run dev  # http://localhost:5173
```

The dashboard Vite server proxies Nimbus API/provider paths to `:1704`.
Production builds are handled by `apps/emulator/Dockerfile`:

```bash
cd apps/emulator
docker build --target test .
docker build -t ghcr.io/nimbus-emulator/emulator:1.1.0 .
```

## Documentation workflow

Author end-user documentation under `apps/site/docs/`. Repository planning,
implementation, development, release, and vendor-operation pages stay under
root `docs/` and never enter the public bundle or Docker build context. There
are no `docs-content/` or `internal/webui/alldocs/` mirrors.

When adding or removing a page:

1. Add or remove its Markdown file under `apps/site/docs/`.
2. Update `apps/site/src/docPages.js`,
   `apps/site/src/docs.js`, `apps/site/Dockerfile`, and
   `apps/site/Dockerfile.dockerignore`.
3. Run `npm --prefix apps/site test` and `npm --prefix apps/site run build`.

The site boundary test fails if the four public controls diverge, a public guide
links to repository-only material, a wildcard can expose future documents, or
public-site source starts depending on dashboard/API routes. See
[Public documentation boundary](public-documentation-policy.md).

## Migration record — 2026-08-23

| Previous state | Current state | Release impact |
|----------------|---------------|----------------|
| `app/web/` mixed landing, docs, login, and dashboard routes | Operational code moved to `apps/emulator/dashboard/`; public landing/docs code moved to `apps/site/` | Dashboard ships with the emulator; the website publishes separately |
| `/` and `/docs/*` were served by the embedded SPA | `/` reports headless status or redirects to the enabled dashboard; `/docs/*` redirects to `NIMBUS_SITE_URL` | Existing image URLs remain useful without bundling public content |
| Markdown was copied into `docs-content/` and `app/internal/webui/alldocs/` | Public guides live in `apps/site/docs/`; internal material lives in root `docs/` | No mirror synchronization and repository-only material is structurally excluded |
| `distribution/` contained duplicate Dockerfile and Compose definitions | `apps/emulator/Dockerfile` and `apps/emulator/compose.yaml` are the canonical image entry points | Docker Hub builds cannot drift between copies |
| Frontend boundaries relied on convention | Public-site and embedded-dashboard boundary tests enforce both directions | Accidental route/content recombination fails tests |
| Helm ignored files with an unsupported negation rule | `.helmignore` uses Helm-compatible patterns | The chart now lints, packages, and renders normally |

## Release checklist

- Public site: test, build, publish `apps/site/dist/`, verify `/docs/quickstart`
  works on a direct browser load.
- Emulator: test dashboard, run the Dockerfile `test` target, build the final
  `apps/emulator/Dockerfile`, verify `/` redirects to `/dashboard`, verify a
  deep dashboard route, then run once with `NIMBUS_DASHBOARD_ENABLED=0` to
  validate recovery mode. The image must contain no landing-page text.
- Configure `NIMBUS_SITE_URL` in Compose/Kubernetes for the deployed public
  domain.
