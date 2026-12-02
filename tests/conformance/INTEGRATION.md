# Conformance Suite — Integration Notes

Package `conformance` implements the API conformance suite v1 (roadmap
Phase 1, SPEC-PHASE1 §3). It is a black-box smoke matrix: it never imports
the provider service packages, only `internal/app`, `internal/db`,
`internal/dockerx`, and `internal/gateway` (for boot configuration).

## What it touches

- **Boot**: `TestMain` opens a temp-dir SQLite store, calls
  `app.New(app.Options{...})`, binds `127.0.0.1:0`, serves via
  `App.ListenAndServe`, and polls `GET /api/v1/health` (5s timeout). One
  instance for the whole run; `App.Shutdown` on exit; temp dir removed.
- **Matrix**: `matrix()` in `conformance_test.go` — one `serviceCase` per
  registered service (63 AWS + 7 Azure + 7 GCP = 77, mirroring
  `internal/{aws,azure,gcp}/services.go`). Each service runs the canonical
  create → get/list → delete ops, plus service-specific round trips
  (send/receive, publish/pull/ack, put/get events, object up/download).
- **Wire protocols**: AWS query protocol (form POST + `Action=`), AWS JSON
  protocol (`X-Amz-Target`, including ECS, WAFv2, ECR, KMS, SSM,
  EventBridge, Kinesis, Step Functions, ACM, Streams, Firehose, Glue, Athena,
  EBS, and every P4/P5 target), AWS Query P2/P3 families, AWS REST JSON/XML
  P2/P3 families, registry-backed P4/P5 JSON/REST operations,
  CloudWatch Query API, S3 REST-XML, Lambda/EKS REST, Azure ARM JSON + blob XML
  data plane, and GCP REST JSON.
  All requests go over raw HTTP via stdlib
  `net/http` under the `/aws`, `/azure`, `/gcp` path prefixes.
- **Docker gating**: ops asserting the real container-backed path
  (`docker-backed-instance` / `docker-backed-cluster` for aws/rds, aws/eks,
  azure/aks, gcp/sql) are marked `needsDocker`. When `dockerx.Detect()` finds
  no daemon they are **skipped with a reason** (recorded in the report), not
  failed. When Docker is available they run for real — expect image pulls on
  first run.
- **Artifacts** (`writeArtifacts` in `conformance_test.go`):
  - `tests/conformance/report.json` — rewritten every run.
  - Score table in `docs/conformance.md` between
    `<!-- BEGIN CONFORMANCE -->` / `<!-- END CONFORMANCE -->`. This canonical
    Markdown file is imported directly by the independent public-site build.

## Report model (report.go)

```
Report{suite, version, generated_at, docker_available, services[]}
ServiceResult{provider, service, ops[]}
OpResult{op, status: passed|failed|skipped, reason?}
```

`Report.MarkdownSection()` renders the table; `UpdateMarkdown()` splices it
between the markers. Both markers must exist in the doc or the run fails
after the tests complete.

## Extending

1. New service registered in `internal/<provider>/services.go` → add a
   `serviceCase` builder + `matrix()` entry, or the service ships without
   conformance coverage. Op names are stable identifiers — they appear in
   `report.json` and the docs table; rename only deliberately.
2. Keep ops hermetic: unique `conf-` resource names, no cross-service
   ordering assumptions, clean up what you create (later ops in a service
   may depend on earlier ones — that is intentional, they model a
   lifecycle).
3. Assert status codes + a payload substring; don't snapshot whole bodies
   (attributes like timestamps and generated IDs are deliberately loose).

## Known limitations

- Pub/Sub and Firestore gRPC plus the Nimbus KMS gRPC compatibility API are
  covered by provider unit tests, not this suite (raw HTTP only here).
- With Docker available, `aws/eks`, `azure/aks`, and `aws/rds` base ops also provision
  real containers (the emulators prefer Docker when present); first runs pay
  image-pull latency.
- The suite is part of `go test ./...` and the Docker `test` target. Run
  `go test ./tests/conformance/...` when only the matrix/artifacts need refreshing.
