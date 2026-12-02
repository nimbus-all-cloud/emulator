package terraform

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// SkippedResource is an unmapped terraform type reported back to the caller.
type SkippedResource struct {
	Address   string `json:"address"`
	Provider  string `json:"provider"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Instances int    `json:"instances"`
	Reason    string `json:"reason"`
}

// ImportedResource describes one hydrated resource.
type ImportedResource struct {
	Provider string `json:"provider"`
	Service  string `json:"service"`
	Type     string `json:"type"`
	Name     string `json:"name"`
}

// ImportLogEntry is a safe, attribute-free diagnostic emitted for validation,
// import, skip, and summary events. State attributes are deliberately excluded
// because Terraform state commonly contains secrets.
type ImportLogEntry struct {
	Level   string `json:"level"`
	Action  string `json:"action"`
	Address string `json:"address,omitempty"`
	Message string `json:"message"`
}

// ImportResult is the response body of POST /api/v1/terraform/import.
type ImportResult struct {
	Imported   int                `json:"imported"`
	Ignored    int                `json:"ignored"`
	Skipped    []SkippedResource  `json:"skipped"`
	Resources  []ImportedResource `json:"resources"`
	Validation *ValidationResult  `json:"validation"`
	Logs       []ImportLogEntry   `json:"logs"`
}

// Import hydrates every mapped managed resource in st into the store:
// an upsert into the generic resources registry plus a minimal row in the
// owning service's primary table. Unknown types are skipped and reported,
// never fatal. Re-importing the same state is idempotent (upserts).
func Import(store *db.Store, st *State) (*ImportResult, error) {
	return ImportContext(context.Background(), store, st)
}

// ImportContext hydrates state into the workspace selected in ctx. Import is
// retained for callers that intentionally target the legacy default workspace.
func ImportContext(ctx context.Context, store *db.Store, st *State) (*ImportResult, error) {
	validation := ValidateState(st)
	res := &ImportResult{
		Skipped:    []SkippedResource{},
		Resources:  []ImportedResource{},
		Validation: validation,
		Logs:       []ImportLogEntry{},
	}
	if st == nil {
		return res, fmt.Errorf("terraform: state is required")
	}
	res.Logs = append(res.Logs, ImportLogEntry{
		Level:  "info",
		Action: "validated",
		Message: fmt.Sprintf(
			"Validated %d resource block(s): %d supported, %d unsupported, %d ignored.",
			validation.Total, validation.Supported, validation.Unsupported, validation.Ignored,
		),
	})
	for _, r := range st.Resources {
		if r.Mode != "" && r.Mode != "managed" {
			res.Ignored++
			res.Logs = append(res.Logs, ImportLogEntry{
				Level:   "info",
				Action:  supportStatusIgnored,
				Address: resourceAddress(r),
				Message: fmt.Sprintf("Ignored %s because Terraform mode %q is not imported.", resourceAddress(r), r.Mode),
			})
			continue
		}
		imp := lookupImporter(r.Type)
		if imp == nil {
			skipped := SkippedResource{
				Address:   resourceAddress(r),
				Provider:  terraformProviderName(r.Provider, r.Type),
				Type:      r.Type,
				Name:      r.Name,
				Instances: effectiveInstanceCount(r),
				Reason:    fmt.Sprintf("No Nimbus Terraform mapping is registered for %s.", r.Type),
			}
			res.Skipped = append(res.Skipped, skipped)
			res.Logs = append(res.Logs, ImportLogEntry{
				Level:   "warning",
				Action:  supportStatusUnsupported,
				Address: skipped.Address,
				Message: fmt.Sprintf("Skipped %s: %s", skipped.Address, skipped.Reason),
			})
			continue
		}
		instances := r.Instances
		if len(instances) == 0 {
			instances = []StateInstance{{Attributes: map[string]any{}}}
		}
		for _, inst := range instances {
			if err := importInstance(ctx, store, imp, r.Name, inst.Attributes); err != nil {
				res.Logs = append(res.Logs, ImportLogEntry{
					Level:   "error",
					Action:  "failed",
					Address: resourceAddress(r),
					Message: fmt.Sprintf("Failed to import %s: %v", resourceAddress(r), err),
				})
				return res, err
			}
			attrs := inst.Attributes
			res.Resources = append(res.Resources, ImportedResource{
				Provider: imp.Provider,
				Service:  imp.Service,
				Type:     imp.Type,
				Name:     imp.name(attrs, r.Name),
			})
			res.Imported++
		}
		res.Logs = append(res.Logs, ImportLogEntry{
			Level:   "info",
			Action:  "imported",
			Address: resourceAddress(r),
			Message: fmt.Sprintf(
				"Imported %d instance(s) of %s as %s/%s %s.",
				len(instances), resourceAddress(r), imp.Provider, imp.Service, imp.Type,
			),
		})
	}
	res.Logs = append(res.Logs, ImportLogEntry{
		Level:  "info",
		Action: "completed",
		Message: fmt.Sprintf(
			"Import completed: %d instance(s) imported, %d unsupported resource block(s) skipped, %d non-managed resource block(s) ignored.",
			res.Imported, len(res.Skipped), res.Ignored,
		),
	})
	return res, nil
}

// importInstance hydrates one resource instance.
func importInstance(ctx context.Context, store *db.Store, imp *Importer, label string, attrs map[string]any) error {
	if attrs == nil {
		attrs = map[string]any{}
	}
	resource := mapResource(imp, label, attrs)
	// (a) generic registry upsert with the full attributes JSON.
	if err := store.RegisterResourceContext(ctx, resource); err != nil {
		return fmt.Errorf("terraform: register %s.%s: %w", imp.TFType, label, err)
	}
	if imp.RegistryOnly {
		return nil
	}
	// (b) minimal row in the owning service's primary table (addendum A).
	if err := upsertPrimary(ctx, store, imp, resource.Name, resource.Region, imp.resourceGroup(attrs), resource.Attributes); err != nil {
		return fmt.Errorf("terraform: hydrate %s (%s): %w", imp.TFType, resource.Name, err)
	}
	return nil
}

func awsPartition(region string, attrs map[string]any) string {
	for _, key := range []string{"partition", "Partition"} {
		if partition, ok := attrs[key].(string); ok && partition != "" {
			return strings.ToLower(partition)
		}
	}
	region = strings.ToLower(region)
	switch {
	case strings.HasPrefix(region, "cn-"):
		return "aws-cn"
	case strings.HasPrefix(region, "us-gov-"):
		return "aws-us-gov"
	default:
		return "aws"
	}
}

// upsertPrimary writes the minimal shared-columns row into a service
// primary table. ON CONFLICT upsert syntax is shared by SQLite and
// Postgres; table names come from the static registry, never user input.
func upsertPrimary(ctx context.Context, store *db.Store, imp *Importer, name, region, rg, attributes string) error {
	now := store.Now(ctx).Format(time.RFC3339Nano)
	cols := "(workspace, name, region, attributes, created_at, updated_at"
	vals := "(?, ?, ?, ?, ?, ?"
	args := []any{workspacectx.From(ctx), name, region, attributes, now, now}
	if imp.hasResourceGroupColumn() {
		cols += ", resource_group"
		vals += ", ?"
		args = append(args, rg)
	}
	q := fmt.Sprintf(`INSERT INTO %s %s) VALUES %s)
		ON CONFLICT(workspace, name) DO UPDATE SET region=excluded.region,
		attributes=excluded.attributes, updated_at=excluded.updated_at`,
		imp.Table, cols, vals)
	if imp.hasResourceGroupColumn() {
		q += ", resource_group=excluded.resource_group"
	}
	_, err := store.DB().Exec(store.Rebind(q), args...)
	return err
}

// newUUID returns a random RFC 4122 v4 UUID using crypto/rand (no dep).
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is not survivable elsewhere either; fall back
		// to a time-derived value rather than failing the export.
		t := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(t >> (uint(i%8) * 8))
		}
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
