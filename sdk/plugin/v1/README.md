# Nimbus plugin SDK v1

This package is the stable public Go adapter for `nimbus.plugin/v1`. It has no
Nimbus `internal/` dependency and provides manifest/request/response/event
types plus typed gRPC client/server registration over protobuf `Struct`.

Implement `Handler`, return a valid manifest from `Manifest`, and register it
with `RegisterPluginServer`. The operational configuration, routing, TLS, and
compatibility rules are documented in
[the public extensibility guide](https://github.com/nimbus-all-cloud/site/blob/main/docs/extensibility.md).

Compatibility rule: existing v1 fields and methods are not removed or
reinterpreted during the Nimbus 1.x line. An incompatible protocol must use a
new package and API identifier.
