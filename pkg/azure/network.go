package azure

import (
	"context"
	"net/http"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// networkService implements SPEC §6 Virtual Networks (with inline subnets)
// and Network Security Groups (with securityRules) via ARM paths under
// Microsoft.Network.
type networkService struct {
	base
	vnets *armResource
	nsgs  *armResource
}

func (s *networkService) Name() string { return "network" }

func (s *networkService) Migrations() []db.Migration { return networkMigrations() }

func newNetworkService(b base) *networkService {
	s := &networkService{base: b}
	s.vnets = &armResource{
		base: b, table: "azure_vnets", service: "network", resType: "vnet",
		providerNS: "Microsoft.Network", typePath: "virtualNetworks",
		afterPut: func(_ context.Context, sub, rg, name string, body, attrs map[string]any) {
			props := obj(attrs, "properties")
			if _, ok := props["addressSpace"]; !ok {
				props["addressSpace"] = map[string]any{"addressPrefixes": []any{"10.0.0.0/16"}}
			}
			if _, ok := props["subnets"]; !ok {
				props["subnets"] = []any{}
			}
			// Give inline subnets ARM ids when missing.
			if subs, ok := props["subnets"].([]any); ok {
				for i, raw := range subs {
					subnet, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					if str(subnet, "id") == "" {
						subnet["id"] = str(attrs, "id") + "/subnets/" + strOr(subnet, "name", "subnet")
					}
					if str(subnet, "type") == "" {
						subnet["type"] = "Microsoft.Network/virtualNetworks/subnets"
					}
					sp := obj(subnet, "properties")
					if _, ok := sp["provisioningState"]; !ok {
						sp["provisioningState"] = "Succeeded"
					}
					subnet["properties"] = sp
					subs[i] = subnet
				}
				props["subnets"] = subs
			}
			attrs["properties"] = props
		},
	}
	s.nsgs = &armResource{
		base: b, table: "azure_nsgs", service: "network", resType: "nsg",
		providerNS: "Microsoft.Network", typePath: "networkSecurityGroups",
		afterPut: func(_ context.Context, sub, rg, name string, body, attrs map[string]any) {
			props := obj(attrs, "properties")
			if _, ok := props["securityRules"]; !ok {
				props["securityRules"] = []any{}
			}
			if rules, ok := props["securityRules"].([]any); ok {
				for i, raw := range rules {
					rule, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					if str(rule, "id") == "" {
						rule["id"] = str(attrs, "id") + "/securityRules/" + strOr(rule, "name", "rule")
					}
					if str(rule, "type") == "" {
						rule["type"] = "Microsoft.Network/networkSecurityGroups/securityRules"
					}
					rp := obj(rule, "properties")
					if _, ok := rp["provisioningState"]; !ok {
						rp["provisioningState"] = "Succeeded"
					}
					rule["properties"] = rp
					rules[i] = rule
				}
				props["securityRules"] = rules
			}
			attrs["properties"] = props
		},
	}
	return s
}

func (s *networkService) RegisterHTTP(mux *http.ServeMux) {
	s.vnets.register(mux)
	s.nsgs.register(mux)
}
