# Dashboard worklog

## 2026-12-24 — Independent side-menu Flagsmith gates

- Compliance anchors: `docs/pm/plan.md` section `2026-12-24 — CR: independent Flagsmith for dashboard side menu`; frozen `docs/INTERFACES.md` section `Dashboard side-menu feature delivery — 2026-12-24`; Orunassa v1.20.0.
- Registered all 15 exact `dashboard_side_menu_*` keys with enabled Go environment defaults and JavaScript startup/fallback defaults.
- Added shared destination policy for independent menu and direct-route evaluation, including `sessions/:sessionId`; topology, Terraform import, and Marketplace retain their independently composed module gates.
- Added deterministic Go key/default/environment/snapshot tests and JavaScript registry, per-key isolation, route wiring, deep-link, and module-composition tests.
- Verification: `gofmt` and `go test ./pkg/featuregate` PASS; `npm --prefix dashboard test` PASS (78 passed, 1 skipped); `npm --prefix dashboard run build` PASS with the existing chunk-size warning.
- Added explicit mocked-Flagsmith remote disable, outage cache retention, and re-enable coverage for each of the 15 keys; `go test -count=1 ./pkg/featuregate` PASS.
- Updated feature-delivery operator guidance and interface wording for the full side-menu registry.
