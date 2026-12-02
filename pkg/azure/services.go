package azure

import (
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// Services returns every Azure emulated service (SPEC §6, entry point).
//
// Order matters only for tie-breaking identical mux pattern lengths in the
// gateway router; all patterns here are unambiguous by length/specificity:
// ARM paths ("/subscriptions/...providers/...") always out-rank the Blob
// data-plane catch-alls ("/{a}", "/{a}/{b...}"), and the Key Vault / ACR
// data-plane prefixes ("/vaults/...", "/acr/v1/...") are longer than the
// blob catch-alls so they win during service probing.
func Services(d gateway.Deps) []gateway.Service {
	return []gateway.Service{
		&resourceGroupService{base: base{deps: d}},
		&keyVaultService{base: base{deps: d}},
		newNetworkService(base{deps: d}),
		newACRService(base{deps: d}),
		newFunctionsService(base{deps: d}),
		newAKSService(base{deps: d}),
		// Blob data plane last: broad catch-all patterns.
		&blobService{base: base{deps: d}},
	}
}
