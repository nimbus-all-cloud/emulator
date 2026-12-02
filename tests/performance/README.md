# Nimbus load and recovery gate

This opt-in test drives the native DynamoDB `ListTables` protocol concurrently,
rotates standard/commercial and GovCloud region contexts, rejects any non-200
response, checks a configurable p95 latency ceiling, and confirms every target
returns `/api/v1/ready` before and after the burst.

Run against one packaged instance:

```bash
NIMBUS_LOAD_ENDPOINT=http://127.0.0.1:1704 \
NIMBUS_LOAD_REQUESTS=10000 \
NIMBUS_LOAD_CONCURRENCY=64 \
NIMBUS_LOAD_MAX_P95_MS=750 \
go test ./performance -run TestProviderLoadAndReadinessRecovery -v -count=1
```

Against an authenticated shared instance, pass a workspace-bound token with
access to `aws/dynamodb`:

```bash
NIMBUS_LOAD_ENDPOINT=https://nimbus.example.com \
NIMBUS_LOAD_TOKEN="$NIMBUS_TOKEN" \
NIMBUS_LOAD_WORKSPACE=performance-gate \
go test ./performance -v -count=1
```

For a direct multi-replica check, use a comma-separated endpoint list:

```bash
NIMBUS_LOAD_ENDPOINTS=http://replica-0:1704,http://replica-1:1704 \
go test ./performance -v -count=1
```

Normal `go test ./...` runs discover this package but skip the external gate
when neither endpoint variable is set. The default workload is 2,000 requests
at concurrency 32 with a 750 ms p95 ceiling; tune all three values for the
capacity class being qualified.
