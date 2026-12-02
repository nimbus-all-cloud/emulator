# Product backlog

This is a non-committed candidate list for future planning. The
[enterprise roadmap](project/roadmap.md) is the source of truth for approved
scope, delivery status, and sequencing.

## Candidate platform work

- Evaluate MinIO as an optional object backend for imported Terraform state.
- Encrypt imported state at rest and define key ownership/rotation.
- Add retention policies for imported state.
- Integrate `terraform-docs` for module documentation.
- Add Terraform plan import and validation.
- Add opt-in format, lint, and pre-commit workflows.
- Evaluate a companion Flutter client.
- Add Slack, Discord, Telegram, and Microsoft Teams notifications.
- Evaluate Podman as a Docker-compatible container backend.

Before promoting an item, define its user story, security boundary,
compatibility contract, test evidence, delivery repository, and release phase
in the roadmap.
