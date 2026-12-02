# Plugin integration

`internal/plugins` adapts the public `sdk/plugin/v1` gRPC contract to
`gateway.Service`. `internal/app` loads `NIMBUS_PLUGIN_CONFIG` before provider
registration, appends successfully loaded services to the one canonical
registry, exposes secret-free metadata at `GET /api/v1/plugins`, and closes
all client connections during shutdown.

The config API is `nimbus.plugins/v1`; the remote manifest API is
`nimbus.plugin/v1`. TLS is the default. `insecure=true` is accepted only for
loopback or Unix endpoints. Required failures abort startup; optional failures
are logged through `safePluginError` and skipped.

The adapter removes Authorization, `X-Nimbus-Token`, and hop-by-hop headers,
bounds bodies at 16 MiB, clamps calls to 30 seconds, and forwards workspace,
region, and partition explicitly. Plugin services must remain behind the
normal auth/governance/fidelity/chaos/event middleware. Do not mount a remote
handler directly on the root mux.

Changes to the wire contract require a new SDK/API version, public docs,
round-trip/validation tests, and a compatibility migration story.

