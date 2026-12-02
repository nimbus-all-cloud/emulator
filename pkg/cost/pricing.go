// Package cost implements the Nimbus cost-prediction engine (SPEC §8.5).
//
// Static pricing tables for AWS, Azure and GCP are embedded from
// pricing/{aws,azure,gcp}.json. Keys are "{service}.{type}" with an
// optional ":{size}" suffix for size/engine variants (e.g.
// "ec2.instance:t3.micro", "rds.db_instance:postgres"). Values carry the
// billing unit, the USD list price per unit, and free-text notes
// documenting the assumption baked into the estimate.
//
// Simplified model: hourly resources run 730 h/mo, storage is billed
// per GB-month against a 5 GB default, and serverless request pricing
// assumes a 1M-requests/mo baseline. No external API calls are ever made.
package cost

import (
	"embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

//go:embed pricing
var pricingFS embed.FS

// Price is a single static pricing entry.
type Price struct {
	Unit  string  `json:"unit"`  // month | hour | gb-month | million-requests
	USD   float64 `json:"usd"`   // USD list price per unit
	Notes string  `json:"notes"` // documented assumptions
}

// Billing-unit to monthly-multiplier semantics are implemented in monthlyFor.
const (
	UnitMonth           = "month"
	UnitHour            = "hour"
	UnitGBMonth         = "gb-month"
	UnitMillionRequests = "million-requests"
)

const (
	// HoursPerMonth is the instance-hours baseline (730 h/mo, SPEC §8.5).
	HoursPerMonth = 730.0
	// DefaultStorageGB is assumed for gb-month resources whose stored
	// volume cannot be read from attributes.
	DefaultStorageGB = 5.0
	// BaselineMillionRequests is the serverless request baseline (1M/mo).
	BaselineMillionRequests = 1.0
)

var (
	tablesMu sync.RWMutex
	tables   = map[string]map[string]Price{} // provider -> key -> price
	loaded   bool
)

// LoadPricing (re)loads the embedded static pricing files for aws, azure
// and gcp. It is idempotent, safe for concurrent use, and is called
// lazily by Scan; callers may invoke it explicitly to fail fast at boot.
// Extra entries registered via RegisterExtraPricing survive reloads.
func LoadPricing() error {
	tablesMu.Lock()
	defer tablesMu.Unlock()
	extra := map[string]map[string]Price{}
	for provider, tbl := range tables {
		if _, builtin := builtinProvider(provider); !builtin {
			extra[provider] = tbl
			continue
		}
		// keep manually overridden/added keys on builtin providers
		kept := map[string]Price{}
		for k, v := range tbl {
			if overriddenKeys[provider][k] {
				kept[k] = v
			}
		}
		extra[provider] = kept
	}
	tables = map[string]map[string]Price{}
	for _, provider := range []string{"aws", "azure", "gcp"} {
		raw, err := pricingFS.ReadFile("pricing/" + provider + ".json")
		if err != nil {
			return fmt.Errorf("cost: read pricing/%s.json: %w", provider, err)
		}
		tbl := map[string]Price{}
		if err := json.Unmarshal(raw, &tbl); err != nil {
			return fmt.Errorf("cost: parse pricing/%s.json: %w", provider, err)
		}
		tables[provider] = tbl
	}
	for provider, tbl := range extra {
		if tables[provider] == nil {
			tables[provider] = map[string]Price{}
		}
		for k, v := range tbl {
			tables[provider][k] = v
		}
	}
	loaded = true
	return nil
}

func builtinProvider(provider string) (string, bool) {
	switch provider {
	case "aws", "azure", "gcp":
		return provider, true
	}
	return "", false
}

// overriddenKeys tracks keys set via RegisterExtraPricing so LoadPricing
// reloads don't silently drop them.
var overriddenKeys = map[string]map[string]bool{}

// RegisterExtraPricing merges caller-supplied pricing entries into the
// table for provider (created when unknown). Entries override built-in
// keys and add arbitrary "{service}.{type}[:{size}]" keys, allowing future
// pricing overrides without touching the embedded files (SPEC §8.5).
func RegisterExtraPricing(provider string, entries map[string]Price) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" || len(entries) == 0 {
		return
	}
	tablesMu.Lock()
	defer tablesMu.Unlock()
	if tables[provider] == nil {
		tables[provider] = map[string]Price{}
	}
	if overriddenKeys[provider] == nil {
		overriddenKeys[provider] = map[string]bool{}
	}
	for k, v := range entries {
		tables[provider][strings.ToLower(k)] = v
		overriddenKeys[provider][strings.ToLower(k)] = true
	}
}

func ensureLoaded() error {
	tablesMu.RLock()
	ok := loaded
	tablesMu.RUnlock()
	if ok {
		return nil
	}
	return LoadPricing()
}

// lookupPrice resolves the pricing entry for a resource, trying most
// specific to least specific keys within the provider's table:
//
//	{service}.{type}:{size} → {service}.{type} → {type}:{size} → {type}
//
// size is matched case-insensitively; additionally the prefix before any
// "_" or "-" is tried (e.g. "POSTGRES_15" also matches ":postgres").
func lookupPrice(provider, service, typ, size string) (Price, bool) {
	tablesMu.RLock()
	tbl := tables[strings.ToLower(provider)]
	tablesMu.RUnlock()
	if tbl == nil {
		return Price{}, false
	}
	service = strings.ToLower(service)
	typ = strings.ToLower(typ)
	base := service + "." + typ
	sizes := sizeCandidates(size)
	for _, sz := range sizes {
		if p, ok := tbl[base+":"+sz]; ok {
			return p, true
		}
	}
	if p, ok := tbl[base]; ok {
		return p, true
	}
	for _, sz := range sizes {
		if p, ok := tbl[typ+":"+sz]; ok {
			return p, true
		}
	}
	if p, ok := tbl[typ]; ok {
		return p, true
	}
	return Price{}, false
}

func sizeCandidates(size string) []string {
	size = strings.ToLower(strings.TrimSpace(size))
	if size == "" {
		return nil
	}
	out := []string{size}
	for _, sep := range []string{"_", "-", "."} {
		if i := strings.Index(size, sep); i > 0 {
			prefix := size[:i]
			if prefix != size {
				out = append(out, prefix)
			}
		}
	}
	return out
}

// sizeAttributeKeys are the attribute keys inspected (in priority order)
// to derive the ":size" pricing variant. Covers EC2 instanceType, RDS
// Engine/DBInstanceClass, GCP SQL databaseVersion, and generic sku/size.
var sizeAttributeKeys = []string{
	"instanceType", "InstanceType", "instance_type",
	"Engine", "engine",
	"databaseVersion", "DatabaseVersion", "database_version",
	"sku", "SKU", "size",
	"DBInstanceClass", "dbInstanceClass", "db_instance_class",
}

// storageAttributeKeys are attribute keys holding a stored volume in GB.
var storageAttributeKeys = []string{
	"sizeGb", "sizeGB", "size_gb", "storageGb", "storage_gb",
	"AllocatedStorage", "allocatedStorage", "allocated_storage",
}

// extractSize pulls a size/engine variant string from resource attributes.
func extractSize(attrs map[string]any) string {
	for _, k := range sizeAttributeKeys {
		if v, ok := attrs[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// extractStorageGB pulls a stored-volume figure (GB) from attributes.
func extractStorageGB(attrs map[string]any) (float64, bool) {
	for _, k := range storageAttributeKeys {
		if v, ok := attrs[k]; ok {
			switch n := v.(type) {
			case float64:
				if n > 0 {
					return n, true
				}
			case string:
				var f float64
				if _, err := fmt.Sscanf(n, "%f", &f); err == nil && f > 0 {
					return f, true
				}
			}
		}
	}
	return 0, false
}

// monthlyFor converts a Price into a monthly USD estimate.
func monthlyFor(p Price, storageGB float64) float64 {
	switch p.Unit {
	case UnitHour:
		return p.USD * HoursPerMonth
	case UnitGBMonth:
		gb := storageGB
		if gb <= 0 {
			gb = DefaultStorageGB
		}
		return p.USD * gb
	case UnitMillionRequests:
		return p.USD * BaselineMillionRequests
	case UnitMonth:
		fallthrough
	default:
		return p.USD
	}
}

// PricingTable returns a copy of the effective pricing table for provider
// (or all providers when provider == ""), for inspection and debugging.
func PricingTable(provider string) map[string]map[string]Price {
	_ = ensureLoaded()
	tablesMu.RLock()
	defer tablesMu.RUnlock()
	out := map[string]map[string]Price{}
	providers := []string{}
	if provider == "" {
		for p := range tables {
			providers = append(providers, p)
		}
		sort.Strings(providers)
	} else {
		providers = append(providers, strings.ToLower(provider))
	}
	for _, p := range providers {
		tbl := tables[p]
		if tbl == nil {
			continue
		}
		cp := map[string]Price{}
		for k, v := range tbl {
			cp[k] = v
		}
		out[p] = cp
	}
	return out
}
