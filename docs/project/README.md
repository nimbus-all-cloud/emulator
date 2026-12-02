# Project documentation

This directory contains maintainer-facing material that is not published as a
public product-documentation route:

- `roadmap.md` — product direction and delivery status.
- `repository-layout.md` — source ownership and generated-artifact rules.
- [`bug-history.md`](../bug-history.md) — user-visible regressions, root
  causes, fixes, and permanent verification.
- `specs/` — current implementation and release contracts.
- `archive/` — historical planning records retained for context only.

User-facing documentation lives under `apps/site/docs/`. Everything under the
repository-root `docs/` tree remains private maintainer/project material and
is structurally outside the site build context. See the
[public documentation boundary](../public-documentation-policy.md).
