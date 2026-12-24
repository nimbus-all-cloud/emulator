# Idea decisions
Gate: REVISE
User approval: Not required for evidence-only preparation; gate stays closed until a MiroFish simulation run completes and produces a raw report.

> Status: **MiroFish NOT-RUN** (missing `LLM_API_KEY`, `LLM_BASE_URL`,
> `LLM_MODEL_NAME`, `ZEP_API_KEY`; see `MIROFISH-RUN.md`). The rows below are
> provisional evidence-based recommendations to test in the MiroFish run and
> real-world experiments — they are not simulation findings or approved
> market claims.

| ID | Recommendation | Decision | Rationale | Exact spec change | Experiment |
|----|----------------|----------|-----------|-------------------|------------|
| V1 | Lead positioning with "one authenticated, self-hosted multi-cloud control plane for AWS/Azure/GCP" rather than service count or full-parity claims | modify (provisional) | Repo evidence shows multi-cloud + dashboard/governance differentiation; docs warn counts are not parity | Marketing brief/messaging doc: primary headline + proof points; no parity claims | E3 message test; MiroFish S1 vs S2 |
| V2 | Keep MIT self-hosted core free; test paid Team/Enterprise packaging for support/licensing/governance before publishing prices | modify (provisional) | MIT repo coexists with optional license tiers; support doc says pricing is external work | Draft packaging one-pager; no public price until validated | E4 design-partner interviews |
| V3 | Fix launch-readiness blockers before promotion: resolve 404 public repo/link checks, unify 1.2.1 version and image namespace, close or disclose open test gaps | accept (provisional) | Anonymous GitHub checks returned 404 on 2026-12-16; version/namespace drift across docs | Launch checklist in release notes/docs; single version/namespace source | E1 link audit; clean `make verify` run |
| V4 | Prioritize two beachheads for first campaigns: multi-cloud platform/DevOps teams and AWS/Terraform CI developers; treat enterprise/air-gap as design-partner outreach | modify (provisional) | Beta runbook and competitor table support these; enterprise sales cycle likely longer | Campaign plan with two segments and success metrics | E3 + E4; MiroFish persona ranking |
| V5 | Publish proof assets: quickstart demo video/GIF, reproducible workflow benchmark, supported-service/limitations matrix, beta outcomes when available | accept (provisional) | No demo, benchmark, case study, or beta outcome numbers exist in repo | Add proof-asset requirements to launch checklist | E2/E7; landing conversion lift |
| V6 | Test channel mix starting with comparison/SEO content, GitHub/awesome lists, HN/Reddit, and Terraform/cloud community outreach; measure qualified applications and activation per channel | modify (provisional) | Channels are hypotheses only; no traffic/attribution data exists | Channel test plan with UTM tracking and activation definition | E5 |
| V7 | Sequence localization after English baseline: test top 3 locales among the 9 dashboard languages with localized landing pages | modify (provisional) | Dashboard supports 9 locales; no evidence yet which markets respond | Localized landing pages for 3 locales | E6 |
| V8 | Base public claims on verified behavior; surface limitations (service subsets, Docker daemon trust boundary, network needs) plainly | accept (provisional) | Repository comparison warns counts are not full parity and lists known limits | Public limitations page linked from hero/README | E7 independent reproducibility; beta feedback audit |
