# OpenAPI mock integration

`internal/mockapi` compiles bounded OpenAPI 3.x JSON into durable,
workspace-scoped operations. `internal/app` applies
`extensibility/002_openapi_mocks` and mounts both protected management routes
(`/api/v1/mocks`) and runtime routes (`/mock`). License policy maps both to
`team.openapi_mocks`.

Compilation is deterministic: validate local path templates, sort operations,
choose the lowest 2xx response then `default`, prefer explicit examples, and
otherwise synthesize from local schemas. Remote `$ref` values are never
fetched. Documents are limited to 4 MiB and request routing performs no
request-body validation in 1.0.

The database stores both the canonical document and compiled operation list so
restart behavior is identical. Create/replace/delete require workspace-manager
authority; reads and runtime calls cannot cross workspace context. New schema
features require compiler, restart, isolation, 404/405, docs, and OpenAPI
tests.

