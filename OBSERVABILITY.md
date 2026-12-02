# OpenTelemetry in Nimbus Emulator

Nimbus keeps every emulated concern on-machine: no collector process, no
egress, no third-party dashboard. OpenTelemetry is split into the two halves
the reference server actually uses.

## Two halves

1. **Export (obs + push-out)** — `internal/observability` configures the OTLP
   HTTP exporter and a Prometheus `/metrics` registry; enabled by
   `NIMBUS_OTEL_ENDPOINT`/`NIMBUS_METRICS` env, disabled-to-offline by default.
2. **Ingest (receive + browse)** — `internal/observability/otlpreceiver` is a
   bounded, in-memory OTLP/HTTP JSON traces **receiver**:
   - `POST /api/v1/otel/traces` — protojson `ExportTraceServiceRequest` ingest,
     returns 202 Accepted.
   - `GET  /api/v1/otel/spans` — newest-first JSON snapshot, optional
     `?trace_id=` filter; ring-bounded (default 2048), never stored to disk.

## Wire format (OTLP/HTTP JSON)

Nanos arrive as **decimal strings** per protojson (`"startTimeUnixNano":
"1544712660000000000"`), ids as lowercase hex. The receiver normalizes into a
flat browsable span (kind, `service.name`, status, attributes flattened to
`map[string]string`); spans whose service is Nimbus itself are never stored
(avoids self-ingesting the dashboard's own output). Unknown/garbage payloads
are rejected with 400; bounded ring evicts oldest first.

## Enabling the receiver

The ingest half is on by default (no env needed). Disable with
`NIMBUS_OTEL_RECEIVER=0|false|off|no`. Mounted under the protected
`/api/v1/*` extension chain like every sibling API (auth-gated, same admin).

## Verify

    cd apps/emulator
    gofmt -l internal/observability/otlpreceiver/      # empty = formatted
    go build ./...
    go vet ./internal/observability/otlpreceiver/
    go test -count=1 ./internal/observability/otlpreceiver/
    NIMBUS_PORT=1706 SQLITE_PATH=$(mktemp) NIMBUS_ADMIN_PASSWORD=hunter2 \
      go run ./cmd/server &   # then:
    curl -s -X POST http://127.0.0.1:1706/api/v1/otel/traces \
      -H 'Content-Type: application/json' -d @otel-fixture.json
    curl -s http://127.0.0.1:1706/api/v1/otel/spans | python3 -m json.tool

## Notes

- The receiver is deliberately NOT tied to the export half: a deployment may
  export spans to a real collector while keeping the local ring view off, or
  receive locally without forwarding anywhere.
- `otlpreceiver` is stdlib-only (`encoding/json`, `net/http`, `sync`) — the
  OTLP wire shapes are decoded by hand, no OTLP SDK dependency, consistent
  with the emulator's no-dependency-for-this-feature posture.
