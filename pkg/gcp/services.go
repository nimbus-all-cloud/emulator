package gcp

import (
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// Services returns every GCP emulation service for the gateway registry
// (SPEC §3.5, entry point). Pub/Sub additionally implements
// gateway.GRPCService (RegisterGRPC wires the Publisher/Subscriber
// servers); cmd/server passes it to gateway.NewServer's grpcServices list.
//
// Storage is registered last: its signed-URL catch-alls
// ("/{bucket}/{object...}") are the shortest patterns and the gateway
// router resolves cross-service ties by longest pattern, but the ordering
// documents intent (same convention as Azure's blob service).
func Services(d gateway.Deps) []gateway.Service {
	b := base{deps: d}
	return []gateway.Service{
		newPubsubService(b),
		newFirestoreService(b),
		newSecretManagerService(b),
		newRunService(b),
		newSQLService(b),
		newGKEService(b),
		newStorageService(b),
	}
}
