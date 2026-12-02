# Events and webhook integration

`internal/events` owns the durable workspace event log and webhook outbox.
`internal/app` applies `extensibility/001_events_webhooks`, creates one bus,
installs its provider interceptor after all service resolution, mounts the
protected admin routes, publishes readiness/shutdown lifecycle events, starts
the dispatcher only after composition succeeds, and closes it before the
store.

`Publish` inserts the event and every matching delivery row in one transaction.
The dispatcher claims at most 32 due rows with a 30-second lease, sends a
five-second HTTP POST, and retries non-2xx/network failures up to five times
with capped exponential backoff. Delivery is at least once.

Signing secrets are stored only as an environment-variable reference and
resolved at delivery. The API exposes only `signing_configured`; neither the
reference nor value may be returned or logged. HMAC-SHA256 covers the exact
JSON body and is sent as `X-Nimbus-Signature: sha256=<hex>`.

New event types must use a stable lowercase identifier, bounded JSON data,
workspace scope, migration-compatible persistence, and webhook/filter tests.

