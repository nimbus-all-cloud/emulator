# Public documentation boundary

This is the repository-only source of truth for deciding which Nimbus
documentation belongs in `apps/site/docs`. The public website is for people
installing, configuring, using, integrating, or operating Nimbus. Repository
planning and maintainer material does not belong in that deployment.

## Classification

Public end-user documentation may contain:

- installation and first-run instructions;
- cloud-provider, Terraform, SDK, API, and test usage;
- supported behavior and known user-facing limitations;
- authentication, workspace, enterprise-feature, and licensing operation;
- deployment, observability, scaling, and recovery guidance.

Repository-only documentation includes:

- architecture and implementation details;
- roadmaps, backlogs, implementation status, and delivery evidence;
- contributor setup and internal development procedures;
- source-release, publication, marketplace, and support-policy preparation;
- vendor key handling, license issuance, and artifact-signing procedures.

Mixed pages must be split before publication. For example, root
`docs/licensing-operations.md` and `docs/airgap-release.md` hold maintainer
procedures, while `apps/site/docs/licensing.md` and
`apps/site/docs/airgap.md` contain customer-side operation.

## Fail-closed controls

Publishing a guide requires its Markdown file in `apps/site/docs/` and the
same slug in all four controls:

1. `apps/site/src/docPages.js` — visible routes and navigation;
2. `apps/site/src/docs.js` — explicit Vite raw-Markdown imports;
3. `apps/site/Dockerfile` — files copied into the builder;
4. `apps/site/Dockerfile.dockerignore` — files admitted to the site build
   context.

There is deliberately no wildcard import or wildcard Docker exception. Adding
a Markdown file under the repository-root `docs/` can never publish it, while
an unlisted file under `apps/site/docs/` fails the boundary test. Public
Markdown links may target only another allowlisted guide;
links to repository-only pages fail the site test.

The final Nginx image copies only the generated site `dist`, never raw Markdown.
Consequently repository-only Markdown is absent from both the generated
JavaScript and the runtime image.

Verify the boundary from the repository root:

```bash
npm --prefix apps/site test
npm --prefix apps/site run build
```

The tests compare the site guide directory with all four controls, reject
wildcard exposure, confirm repository-only documents stay outside the site
context, and reject public-to-private documentation links.

## Confidentiality note

“Repository-only” means excluded from the public Nimbus website and its image.
It is not a substitute for access control: if the source repository itself is
public, every committed file is public. Credentials, customer data, private
keys, license files, and other secrets must never be committed; genuinely
confidential operational material belongs in a separately access-controlled
system.
