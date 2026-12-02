package cost

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// ResourceCost is the per-resource line of a Breakdown.
type ResourceCost struct {
	ID       string  `json:"id"`
	Provider string  `json:"provider"`
	Service  string  `json:"service"`
	Type     string  `json:"type"`
	Name     string  `json:"name"`
	Monthly  float64 `json:"monthly"` // USD/mo, rounded to 4 decimals
	Unit     string  `json:"unit"`
	Notes    string  `json:"notes"`
}

// Breakdown is the structured cost summary returned by Scan and the
// /api/v1/cost/summary endpoint. All USD figures are rounded to 4 decimals.
type Breakdown struct {
	TotalMonthly float64            `json:"total_monthly"`
	PerProvider  map[string]float64 `json:"per_provider"` // provider -> USD/mo
	PerService   map[string]float64 `json:"per_service"`  // "provider/service" -> USD/mo
	PerResource  []ResourceCost     `json:"per_resource"`
}

// round4 rounds to 4 decimal places for stable output (SPEC §8.5).
func round4(f float64) float64 { return math.Round(f*1e4) / 1e4 }

// Scan walks the resources registry, computes a monthly USD estimate per
// resource from the static pricing tables, persists each estimate into
// resources.cost_monthly, and returns the aggregated Breakdown.
// Resources with no pricing entry are reported with monthly = 0 and a
// "no pricing entry" note. Cheap by design: safe to run on every mutation
// and dashboard load (SPEC §8.5).
func Scan(st *db.Store) (*Breakdown, error) {
	return ScanContext(context.Background(), st)
}

// ScanContext is the workspace-aware form used by authenticated admin and
// governance routes. Scan remains the backward-compatible default-workspace
// wrapper.
func ScanContext(ctx context.Context, st *db.Store) (*Breakdown, error) {
	if st == nil {
		return nil, fmt.Errorf("cost: nil store")
	}
	if err := ensureLoaded(); err != nil {
		return nil, err
	}
	resources, err := st.ListResourcesContext(ctx, "", "")
	if err != nil {
		return nil, fmt.Errorf("cost: list resources: %w", err)
	}

	b := &Breakdown{
		PerProvider: map[string]float64{},
		PerService:  map[string]float64{},
		PerResource: []ResourceCost{},
	}
	var total float64
	for _, r := range resources {
		rc, err := EstimateResource(r)
		if err != nil {
			return nil, err
		}
		if err := st.UpdateResourceCostContext(ctx, r.ID, rc.Monthly); err != nil {
			return nil, fmt.Errorf("cost: persist cost for %s: %w", r.ID, err)
		}
		total += rc.Monthly
		b.PerProvider[r.Provider] = round4(b.PerProvider[r.Provider] + rc.Monthly)
		svcKey := r.Provider + "/" + r.Service
		b.PerService[svcKey] = round4(b.PerService[svcKey] + rc.Monthly)
		b.PerResource = append(b.PerResource, rc)
	}
	b.TotalMonthly = round4(total)
	return b, nil
}

// EstimateResource evaluates one registry row without mutating the store.
// Governance admission uses this to enforce a projected monthly-cost ceiling
// before the resource transaction commits.
func EstimateResource(r db.Resource) (ResourceCost, error) {
	if err := ensureLoaded(); err != nil {
		return ResourceCost{}, err
	}
	rc := ResourceCost{ID: r.ID, Provider: r.Provider, Service: r.Service, Type: r.Type, Name: r.Name}
	attrs := map[string]any{}
	if r.Attributes != "" {
		_ = json.Unmarshal([]byte(r.Attributes), &attrs)
	}
	price, ok := lookupPrice(r.Provider, r.Service, r.Type, extractSize(attrs))
	if !ok {
		rc.Notes = "no pricing entry for " + r.Provider + "/" + r.Service + "/" + r.Type
		return rc, nil
	}
	storageGB, _ := extractStorageGB(attrs)
	rc.Monthly = round4(monthlyFor(price, storageGB))
	rc.Unit = price.Unit
	rc.Notes = price.Notes
	return rc, nil
}
