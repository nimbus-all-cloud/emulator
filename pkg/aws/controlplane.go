package aws

// Shared persistence helpers for AWS control-plane services whose complete
// state fits in the cross-provider resource registry. These services do not
// need a second, service-specific table: the registry attributes are their
// canonical durable state on both SQLite and PostgreSQL.

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

func (s *svc) controlPlaneRows(ctx context.Context, service, typ string) ([]db.Resource, error) {
	rows, err := s.store().ListResourcesContext(ctx, "aws", service)
	if err != nil {
		return nil, err
	}
	if typ == "" {
		return rows, nil
	}
	out := make([]db.Resource, 0, len(rows))
	for _, row := range rows {
		if row.Type == typ {
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *svc) controlPlaneResource(ctx context.Context, service, typ, name string) (*db.Resource, map[string]any, error) {
	row, err := s.store().GetResourceContext(ctx, db.ResourceID("aws", service, typ, name))
	if err != nil || row == nil {
		return row, nil, err
	}
	attrs := map[string]any{}
	_ = json.Unmarshal([]byte(row.Attributes), &attrs)
	return row, attrs, nil
}

func controlPlaneAttrs(row db.Resource) map[string]any {
	attrs := map[string]any{}
	_ = json.Unmarshal([]byte(row.Attributes), &attrs)
	return attrs
}

func (s *svc) findControlPlaneResource(ctx context.Context, service, typ string, matches func(map[string]any) bool) (*db.Resource, map[string]any, error) {
	rows, err := s.controlPlaneRows(ctx, service, typ)
	if err != nil {
		return nil, nil, err
	}
	for i := range rows {
		attrs := controlPlaneAttrs(rows[i])
		if matches(attrs) {
			return &rows[i], attrs, nil
		}
	}
	return nil, nil, nil
}

func (s *svc) deleteControlPlaneResource(ctx context.Context, service, typ, name string) error {
	if err := s.store().RemoveLinksForContext(ctx, db.ResourceID("aws", service, typ, name)); err != nil {
		s.deps.LoggerOrDefault().Warn("aws: remove control-plane links failed",
			"service", service, "type", typ, "name", name, "err", err)
	}
	return s.store().DeregisterResourceContext(ctx, "aws", service, typ, name)
}

func stringList(v any) []string {
	items, ok := v.([]any)
	if !ok {
		if typed, ok := v.([]string); ok {
			return append([]string(nil), typed...)
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if value, ok := item.(string); ok && value != "" {
			out = append(out, value)
		}
	}
	return out
}

func mapString(v any, key string) string {
	m, _ := v.(map[string]any)
	value, _ := m[key].(string)
	return value
}

func awsNameFromARN(value string) string {
	if i := strings.LastIndexByte(value, '/'); i >= 0 {
		return value[i+1:]
	}
	return value
}
