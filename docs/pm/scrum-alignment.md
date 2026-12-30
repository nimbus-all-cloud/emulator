
## 2026-12-24 — Sprint alignment: independent side-menu Flagsmith

**Goal:** independently control every non-security dashboard side-menu destination at runtime while preserving today's enabled behavior and safe access during Flagsmith outages.

- **Ready / Wave 0 complete:** MoSCoW scope, rollout registry, acceptance trace, exclusions, default policy, wave plan, and rollback are defined in `docs/pm/plan.md`.
- **Next — dashboard implementation:** reconcile the actual rendered menu and routes against the registry; register omissions before coding them; implement shared independent evaluation and per-destination menu/route wiring.
- **Next — QA:** deliver FS-SM-01–10 evidence, especially one-flag-at-a-time, direct deep links, mixed states, runtime updates, cached/offline startup, and Flagsmith outage.
- **Next — operations:** create all keys enabled, canary individual destinations, monitor, and demonstrate per-key rollback without rebuild/redeploy.
- **Security boundary:** authentication, authorization, users/roles, audit, sessions, tokens, and other security controls are out of scope.
- **Dependency / evidence gap:** prior live Flagsmith verification is NOT-RUN in the approved status/validation inputs; this change needs fresh live evidence before release closure.
- **Definition of done:** every actual non-security destination is registered; all acceptance criteria pass; enabled behavior is unchanged; outage defaults are enabled; no code security control is flag-gated; live rollout/rollback evidence is recorded.
