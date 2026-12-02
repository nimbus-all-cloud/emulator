// Package cloudctx carries request-selected cloud location independently of
// Nimbus's authorization workspace. It is metadata, never an access-control
// boundary.
package cloudctx

import (
	"context"
	"regexp"
	"strings"
)

const (
	RegionHeader    = "X-Nimbus-Region"
	PartitionHeader = "X-Nimbus-Partition"
)

var locationPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type selection struct {
	region, partition string
}

type contextKey struct{}

func With(ctx context.Context, region, partition string) context.Context {
	return context.WithValue(ctx, contextKey{}, selection{
		region: strings.ToLower(strings.TrimSpace(region)), partition: strings.ToLower(strings.TrimSpace(partition)),
	})
}

func Region(ctx context.Context, fallback string) string {
	if selected, ok := ctx.Value(contextKey{}).(selection); ok && selected.region != "" {
		return selected.region
	}
	return fallback
}

func Partition(ctx context.Context, fallback string) string {
	if selected, ok := ctx.Value(contextKey{}).(selection); ok && selected.partition != "" {
		return selected.partition
	}
	return fallback
}

func ValidRegion(region string) bool {
	return locationPattern.MatchString(strings.ToLower(strings.TrimSpace(region)))
}

func ValidPartition(partition string) bool {
	switch strings.ToLower(strings.TrimSpace(partition)) {
	case "aws", "aws-us-gov", "aws-cn", "azure", "azure-us-government", "gcp":
		return true
	default:
		return false
	}
}
