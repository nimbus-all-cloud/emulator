package app

import (
	"github.com/nimbus-all-cloud/emulator/pkg/aws"
	"github.com/nimbus-all-cloud/emulator/pkg/azure"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/gcp"
)

// registeredServices returns every emulated provider service.
//
// Provider registration lists live ONLY in this file (SPEC §3.5).
func registeredServices(deps gateway.Deps, extensions ...gateway.Service) []gateway.Service {
	var services []gateway.Service

	// === BEGIN PROVIDER REGISTRATIONS ===
	services = append(services, aws.Services(deps)...)
	services = append(services, azure.Services(deps)...)
	services = append(services, gcp.Services(deps)...)
	services = append(services, extensions...)
	// === END PROVIDER REGISTRATIONS ===

	return services
}

func serviceCatalog(services []gateway.Service) map[string][]string {
	catalog := map[string][]string{}
	for _, service := range services {
		catalog[service.Provider()] = append(catalog[service.Provider()], service.Name())
	}
	return catalog
}
