package aws

// This file is the durable substrate for the P2/P3 AWS control-plane
// expansion. Each service remains an independent gateway.Service (and is
// therefore independently visible/toggleable), while the canonical state is
// stored in the common resources registry. IDs include partition and region
// so two SDK clients can use the same logical name in different AWS regions.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

type extendedAWSService struct {
	svc
	name string
	kind string
}

func newExtendedAWSServices(d gateway.Deps) []gateway.Service {
	definitions := []struct{ name, kind string }{
		{"apigateway", "rest-api"},
		{"apigatewayv2", "api"},
		{"elbv2", "load-balancer"},
		{"route53", "hosted-zone"},
		{"cloudfront", "distribution"},
		{"acm", "certificate"},
		{"autoscaling", "auto-scaling-group"},
		{"cloudformation", "stack"},
		{"dynamodbstreams", "stream"},
		{"firehose", "delivery-stream"},
		{"ses", "identity"},
		{"sesv2", "email-identity"},
		{"kafka", "cluster"},
		{"glue", "database"},
		{"athena", "workgroup"},
		{"ebs", "snapshot"},
		{"efs", "file-system"},
		{"emr", "cluster"},
		{"elasticache", "cache-cluster"},
		{"opensearch", "domain"},
		{"cognito", "user-pool"},
		{"appsync", "graphql-api"},
		{"cloudmap", "service"},
		{"appconfig", "application"},
		{"backup", "backup-vault"},
		{"cloudtrail", "trail"},
		{"config", "configuration-recorder"},
		{"resourcegroups", "group"},
		{"cloudcontrol", "resource"},
		{"inspector2", "filter"},
		{"organizations", "organizational-unit"},
		{"account", "alternate-contact"},
		{"bedrock", "guardrail"},
		{"iot", "thing"},
		{"scheduler", "schedule"},
		{"transfer", "server"},
		{"batch", "compute-environment"},
		{"dsql", "cluster"},
		{"rdsdata", "statement"},
		{"s3tables", "table-bucket"},
		{"s3files", "file-system"},
		{"waf", "web-acl"},
	}
	services := make([]gateway.Service, 0, len(definitions))
	for _, definition := range definitions {
		services = append(services, &extendedAWSService{svc: svc{deps: d}, name: definition.name, kind: definition.kind})
	}
	return services
}

func (s *extendedAWSService) Provider() string           { return "aws" }
func (s *extendedAWSService) Name() string               { return s.name }
func (s *extendedAWSService) Migrations() []db.Migration { return nil }

func (s *extendedAWSService) RegisterHTTP(mux *http.ServeMux) {
	if _, ok := releaseAWSServiceSpecs[s.name]; ok {
		mux.HandleFunc("/", s.serveReleaseAWSService)
		return
	}
	switch s.name {
	case "apigateway", "apigatewayv2", "route53", "cloudfront", "sesv2", "kafka", "efs", "opensearch":
		s.registerExtendedREST(mux)
	default:
		mux.HandleFunc("POST /", s.serveExtendedProtocol)
	}
}

func (s *extendedAWSService) regionalRows(ctx context.Context, kind string) ([]db.Resource, error) {
	if kind == "" {
		kind = s.kind
	}
	rows, err := s.store().ListResourcesContext(ctx, "aws", s.name)
	if err != nil {
		return nil, err
	}
	region := s.requestRegion(ctx)
	partition := s.requestPartition(ctx)
	out := make([]db.Resource, 0, len(rows))
	for _, row := range rows {
		attributes := extendedAttributes(row)
		if row.Type == kind && row.Region == region && stringOr(attributes["Partition"], "aws") == partition {
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *extendedAWSService) regionalResource(ctx context.Context, kind, name string) (*db.Resource, map[string]any, error) {
	rows, err := s.regionalRows(ctx, kind)
	if err != nil {
		return nil, nil, err
	}
	for i := range rows {
		if rows[i].Name != name {
			continue
		}
		attributes := map[string]any{}
		_ = json.Unmarshal([]byte(rows[i].Attributes), &attributes)
		return &rows[i], attributes, nil
	}
	return nil, nil, nil
}

func (s *extendedAWSService) findRegionalResource(ctx context.Context, kind string, match func(map[string]any) bool) (*db.Resource, map[string]any, error) {
	rows, err := s.regionalRows(ctx, kind)
	if err != nil {
		return nil, nil, err
	}
	for i := range rows {
		attributes := map[string]any{}
		_ = json.Unmarshal([]byte(rows[i].Attributes), &attributes)
		if match(attributes) {
			return &rows[i], attributes, nil
		}
	}
	return nil, nil, nil
}

func (s *extendedAWSService) putRegionalResource(ctx context.Context, kind, name string, attributes map[string]any) error {
	if kind == "" {
		kind = s.kind
	}
	region, partition := s.requestRegion(ctx), s.requestPartition(ctx)
	if _, exists := attributes["Region"]; !exists {
		attributes["Region"] = region
	}
	if _, exists := attributes["Partition"]; !exists {
		attributes["Partition"] = partition
	}
	encoded, err := json.Marshal(attributes)
	if err != nil {
		return err
	}
	storageName := name + "@" + partition + ":" + region
	return s.store().RegisterResourceContext(ctx, db.Resource{
		ID: db.ResourceID("aws", s.name, kind, storageName), Provider: "aws",
		Service: s.name, Type: kind, Name: name, Region: region, Attributes: string(encoded),
	})
}

func (s *extendedAWSService) deleteRegionalResource(ctx context.Context, row *db.Resource) error {
	if row == nil {
		return nil
	}
	if err := s.store().RemoveLinksForContext(ctx, row.ID); err != nil {
		s.deps.LoggerOrDefault().Warn("aws: remove extended resource links", "id", row.ID, "err", err)
	}
	parts := strings.SplitN(row.ID, "/", 4)
	if len(parts) != 4 {
		return fmt.Errorf("invalid resource id %q", row.ID)
	}
	return s.store().DeregisterResourceContext(ctx, parts[0], parts[1], parts[2], parts[3])
}

func extendedAttributes(row db.Resource) map[string]any {
	attributes := map[string]any{}
	_ = json.Unmarshal([]byte(row.Attributes), &attributes)
	return attributes
}

func extendedCreatedAt(s *extendedAWSService, ctx context.Context, current map[string]any) string {
	if value := stringOr(current["CreatedAt"], ""); value != "" {
		return value
	}
	return s.nowTS(ctx)
}

func extendedError(w http.ResponseWriter, status int, typ, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Amzn-Errortype", typ)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"message": message, "__type": typ})
}

func writeExtendedJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if value != nil {
		_ = json.NewEncoder(w).Encode(value)
	}
}
