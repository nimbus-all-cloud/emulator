package terraform

import (
	"sort"
	"strings"
	"sync"
)

// Importer maps one Terraform resource type to Nimbus internals.
// Table is the owning service's primary table (contract addendum A) with
// the shared columns (name, region, attributes, created_at, updated_at);
// ExtraColumns lists additional primary-table columns filled from
// attributes (currently only azure_keyvaults.resource_group).
type Importer struct {
	TFType    string // e.g. "aws_s3_bucket"
	Provider  string // aws | azure | gcp
	Service   string // registry service name, e.g. "s3"
	Type      string // registry resource type, e.g. "bucket"
	Table     string // owning service primary table
	NameAttrs []string
	// attribute keys holding the resource name, tried in order
	// before falling back to the terraform resource label
	RegionAttrs []string
	// attribute keys holding the region/location
	RGAttr string
	// attribute key holding the azure resource group ("" = none)
	TFProvider string
	// fully-qualified terraform provider source used on export
	RegistryOnly bool
	// RegistryOnly maps resources whose Nimbus service deliberately stores
	// canonical state in the shared resources table instead of a private table.
	RegionQualified bool
	// RegionQualified keeps identical names in different AWS partitions/regions
	// independent by using the same qualified registry IDs as the live service.
}

var (
	registryMu sync.RWMutex
	registry   = map[string]*Importer{}
	// reverse maps provider/service/type back to the terraform type.
	reverse = map[string]*Importer{}
)

func reverseKey(provider, service, typ string) string {
	return provider + "/" + service + "/" + typ
}

// RegisterImporter adds (or replaces) a terraform type mapping. It is the
// extension point for future resource types.
func RegisterImporter(imp *Importer) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[imp.TFType] = imp
	reverse[reverseKey(imp.Provider, imp.Service, imp.Type)] = imp
}

func lookupImporter(tfType string) *Importer {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return registry[tfType]
}

func lookupReverse(provider, service, typ string) *Importer {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return reverse[reverseKey(provider, service, typ)]
}

// Importers returns all registered terraform type mappings, sorted by type.
func Importers() []*Importer {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]*Importer, 0, len(registry))
	for _, imp := range registry {
		out = append(out, imp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TFType < out[j].TFType })
	return out
}

func init() {
	tf := func(short string) string { return "registry.terraform.io/hashicorp/" + short }
	for _, imp := range []*Importer{
		{
			TFType: "aws_s3_bucket", Provider: "aws", Service: "s3", Type: "bucket",
			Table: "aws_s3_buckets", NameAttrs: []string{"bucket", "name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_sqs_queue", Provider: "aws", Service: "sqs", Type: "queue",
			Table: "aws_sqs_queues", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_sns_topic", Provider: "aws", Service: "sns", Type: "topic",
			Table: "aws_sns_topics", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_dynamodb_table", Provider: "aws", Service: "dynamodb", Type: "table",
			Table: "aws_dynamodb_tables", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_lambda_function", Provider: "aws", Service: "lambda", Type: "function",
			Table: "aws_lambda_functions", NameAttrs: []string{"function_name", "name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_secretsmanager_secret", Provider: "aws", Service: "secretsmanager", Type: "secret",
			Table: "aws_secrets", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_ecr_repository", Provider: "aws", Service: "ecr", Type: "repository",
			Table: "aws_ecr_repositories", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_cloudwatch_event_rule", Provider: "aws", Service: "events", Type: "rule",
			Table: "aws_eventbridge_rules", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_kinesis_stream", Provider: "aws", Service: "kinesis", Type: "stream",
			Table: "aws_kinesis_streams", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		{
			TFType: "aws_sfn_state_machine", Provider: "aws", Service: "stepfunctions", Type: "state_machine",
			Table: "aws_sfn_state_machines", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("aws"),
		},
		// AWS P2/P3 services use the common durable registry. That is intentional:
		// it gives every service SQLite/PostgreSQL support and workspace isolation
		// without twenty near-identical control-plane tables.
		{TFType: "aws_api_gateway_rest_api", Provider: "aws", Service: "apigateway", Type: "rest-api", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_apigatewayv2_api", Provider: "aws", Service: "apigatewayv2", Type: "api", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lb", Provider: "aws", Service: "elbv2", Type: "load-balancer", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lb_target_group", Provider: "aws", Service: "elbv2", Type: "target-group", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_route53_zone", Provider: "aws", Service: "route53", Type: "hosted-zone", NameAttrs: []string{"zone_id", "id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_distribution", Provider: "aws", Service: "cloudfront", Type: "distribution", NameAttrs: []string{"id", "comment"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_acm_certificate", Provider: "aws", Service: "acm", Type: "certificate", NameAttrs: []string{"domain_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_autoscaling_group", Provider: "aws", Service: "autoscaling", Type: "auto-scaling-group", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudformation_stack", Provider: "aws", Service: "cloudformation", Type: "stack", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_kinesis_firehose_delivery_stream", Provider: "aws", Service: "firehose", Type: "delivery-stream", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ses_email_identity", Provider: "aws", Service: "ses", Type: "identity", NameAttrs: []string{"email", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_sesv2_email_identity", Provider: "aws", Service: "sesv2", Type: "email-identity", NameAttrs: []string{"email_identity", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_msk_cluster", Provider: "aws", Service: "kafka", Type: "cluster", NameAttrs: []string{"cluster_name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_glue_catalog_database", Provider: "aws", Service: "glue", Type: "database", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_glue_catalog_table", Provider: "aws", Service: "glue", Type: "table", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_athena_workgroup", Provider: "aws", Service: "athena", Type: "workgroup", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ebs_snapshot", Provider: "aws", Service: "ebs", Type: "snapshot", NameAttrs: []string{"snapshot_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_efs_file_system", Provider: "aws", Service: "efs", Type: "file-system", NameAttrs: []string{"file_system_id", "id", "creation_token"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_emr_cluster", Provider: "aws", Service: "emr", Type: "cluster", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_elasticache_cluster", Provider: "aws", Service: "elasticache", Type: "cache-cluster", NameAttrs: []string{"cluster_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_opensearch_domain", Provider: "aws", Service: "opensearch", Type: "domain", NameAttrs: []string{"domain_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// --- Terraform AWS Modules Expansion (S3, VPC, Security Group, SQS, SNS, IAM, Lambda) ---
		// S3 Bucket and feature configurations
		{TFType: "aws_s3_bucket_accelerate_configuration", Provider: "aws", Service: "s3", Type: "bucket-accelerate-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_acl", Provider: "aws", Service: "s3", Type: "bucket-acl", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_analytics_configuration", Provider: "aws", Service: "s3", Type: "bucket-analytics-configuration", NameAttrs: []string{"bucket", "name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_cors_configuration", Provider: "aws", Service: "s3", Type: "bucket-cors-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_intelligent_tiering_configuration", Provider: "aws", Service: "s3", Type: "bucket-intelligent-tiering-configuration", NameAttrs: []string{"bucket", "name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_inventory", Provider: "aws", Service: "s3", Type: "bucket-inventory", NameAttrs: []string{"bucket", "name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_lifecycle_configuration", Provider: "aws", Service: "s3", Type: "bucket-lifecycle-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_logging", Provider: "aws", Service: "s3", Type: "bucket-logging", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_metadata_configuration", Provider: "aws", Service: "s3", Type: "bucket-metadata-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_metric", Provider: "aws", Service: "s3", Type: "bucket-metric", NameAttrs: []string{"bucket", "name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_object_lock_configuration", Provider: "aws", Service: "s3", Type: "bucket-object-lock-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_ownership_controls", Provider: "aws", Service: "s3", Type: "bucket-ownership-controls", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_policy", Provider: "aws", Service: "s3", Type: "bucket-policy", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_public_access_block", Provider: "aws", Service: "s3", Type: "bucket-public-access-block", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_replication_configuration", Provider: "aws", Service: "s3", Type: "bucket-replication-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_request_payment_configuration", Provider: "aws", Service: "s3", Type: "bucket-request-payment-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_server_side_encryption_configuration", Provider: "aws", Service: "s3", Type: "bucket-server-side-encryption-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_versioning", Provider: "aws", Service: "s3", Type: "bucket-versioning", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_bucket_website_configuration", Provider: "aws", Service: "s3", Type: "bucket-website-configuration", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_directory_bucket", Provider: "aws", Service: "s3", Type: "directory-bucket", NameAttrs: []string{"bucket", "name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_object", Provider: "aws", Service: "s3", Type: "object", NameAttrs: []string{"key", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_s3_account_public_access_block", Provider: "aws", Service: "s3", Type: "account-public-access-block", NameAttrs: []string{"account_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// VPC, Subnetting, Routing & Gateways (EC2 networking)
		{TFType: "aws_vpc", Provider: "aws", Service: "ec2", Type: "vpc", Table: "aws_ec2_vpcs", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws")},
		{TFType: "aws_subnet", Provider: "aws", Service: "ec2", Type: "subnet", Table: "aws_ec2_subnets", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws")},
		{TFType: "aws_route_table", Provider: "aws", Service: "ec2", Type: "route-table", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_route", Provider: "aws", Service: "ec2", Type: "route", NameAttrs: []string{"id", "route_table_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_route_table_association", Provider: "aws", Service: "ec2", Type: "route-table-association", NameAttrs: []string{"id", "subnet_id", "gateway_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_internet_gateway", Provider: "aws", Service: "ec2", Type: "internet-gateway", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_nat_gateway", Provider: "aws", Service: "ec2", Type: "nat-gateway", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_eip", Provider: "aws", Service: "ec2", Type: "eip", NameAttrs: []string{"id", "public_ip", "allocation_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_network_acl", Provider: "aws", Service: "ec2", Type: "network-acl", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_network_acl_rule", Provider: "aws", Service: "ec2", Type: "network-acl-rule", NameAttrs: []string{"id", "rule_number"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_default_vpc", Provider: "aws", Service: "ec2", Type: "default-vpc", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_default_security_group", Provider: "aws", Service: "ec2", Type: "default-security-group", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_default_route_table", Provider: "aws", Service: "ec2", Type: "default-route-table", NameAttrs: []string{"id", "default_route_table_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_default_network_acl", Provider: "aws", Service: "ec2", Type: "default-network-acl", NameAttrs: []string{"id", "default_network_acl_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpn_gateway", Provider: "aws", Service: "ec2", Type: "vpn-gateway", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpn_gateway_attachment", Provider: "aws", Service: "ec2", Type: "vpn-gateway-attachment", NameAttrs: []string{"id", "vpn_gateway_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpn_gateway_route_propagation", Provider: "aws", Service: "ec2", Type: "vpn-gateway-route-propagation", NameAttrs: []string{"id", "vpn_gateway_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_customer_gateway", Provider: "aws", Service: "ec2", Type: "customer-gateway", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_egress_only_internet_gateway", Provider: "aws", Service: "ec2", Type: "egress-only-internet-gateway", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_flow_log", Provider: "aws", Service: "ec2", Type: "flow-log", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpc_dhcp_options", Provider: "aws", Service: "ec2", Type: "vpc-dhcp-options", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpc_dhcp_options_association", Provider: "aws", Service: "ec2", Type: "vpc-dhcp-options-association", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpc_ipv4_cidr_block_association", Provider: "aws", Service: "ec2", Type: "vpc-ipv4-cidr-block-association", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpc_block_public_access_exclusion", Provider: "aws", Service: "ec2", Type: "vpc-block-public-access-exclusion", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpc_block_public_access_options", Provider: "aws", Service: "ec2", Type: "vpc-block-public-access-options", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_db_subnet_group", Provider: "aws", Service: "rds", Type: "db-subnet-group", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_elasticache_subnet_group", Provider: "aws", Service: "elasticache", Type: "subnet-group", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_redshift_subnet_group", Provider: "aws", Service: "ec2", Type: "redshift-subnet-group", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// Security Groups and Rules
		{TFType: "aws_security_group", Provider: "aws", Service: "ec2", Type: "security-group", Table: "aws_ec2_security_groups", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws")},
		{TFType: "aws_security_group_rule", Provider: "aws", Service: "ec2", Type: "security-group-rule", NameAttrs: []string{"id", "security_group_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpc_security_group_ingress_rule", Provider: "aws", Service: "ec2", Type: "security-group-ingress-rule", NameAttrs: []string{"id", "security_group_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_vpc_security_group_egress_rule", Provider: "aws", Service: "ec2", Type: "security-group-egress-rule", NameAttrs: []string{"id", "security_group_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// SQS & SNS Policies and Subscriptions
		{TFType: "aws_sqs_queue_policy", Provider: "aws", Service: "sqs", Type: "queue-policy", NameAttrs: []string{"queue_url", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_sqs_queue_redrive_policy", Provider: "aws", Service: "sqs", Type: "queue-redrive-policy", NameAttrs: []string{"queue_url", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_sqs_queue_redrive_allow_policy", Provider: "aws", Service: "sqs", Type: "queue-redrive-allow-policy", NameAttrs: []string{"queue_url", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_sns_topic_policy", Provider: "aws", Service: "sns", Type: "topic-policy", NameAttrs: []string{"arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_sns_topic_subscription", Provider: "aws", Service: "sns", Type: "topic-subscription", NameAttrs: []string{"arn", "id", "endpoint"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_sns_topic_data_protection_policy", Provider: "aws", Service: "sns", Type: "topic-data-protection-policy", NameAttrs: []string{"arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// IAM Roles, Policies and Attachments
		{TFType: "aws_iam_role", Provider: "aws", Service: "iam", Type: "role", Table: "aws_iam_roles", NameAttrs: []string{"name", "role_name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws")},
		{TFType: "aws_iam_policy", Provider: "aws", Service: "iam", Type: "policy", NameAttrs: []string{"name", "arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_iam_role_policy", Provider: "aws", Service: "iam", Type: "role-policy", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_iam_role_policy_attachment", Provider: "aws", Service: "iam", Type: "role-policy-attachment", NameAttrs: []string{"role", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_iam_policy_attachment", Provider: "aws", Service: "iam", Type: "policy-attachment", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// Lambda Features & CloudWatch Logs
		{TFType: "aws_lambda_permission", Provider: "aws", Service: "lambda", Type: "permission", NameAttrs: []string{"statement_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lambda_event_source_mapping", Provider: "aws", Service: "lambda", Type: "event-source-mapping", NameAttrs: []string{"uuid", "id", "function_name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lambda_function_url", Provider: "aws", Service: "lambda", Type: "function-url", NameAttrs: []string{"function_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lambda_layer_version", Provider: "aws", Service: "lambda", Type: "layer-version", NameAttrs: []string{"layer_name", "arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lambda_function_event_invoke_config", Provider: "aws", Service: "lambda", Type: "function-event-invoke-config", NameAttrs: []string{"function_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lambda_function_recursion_config", Provider: "aws", Service: "lambda", Type: "function-recursion-config", NameAttrs: []string{"function_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lambda_provisioned_concurrency_config", Provider: "aws", Service: "lambda", Type: "provisioned-concurrency-config", NameAttrs: []string{"function_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudwatch_log_group", Provider: "aws", Service: "logs", Type: "log-group", Table: "aws_cw_log_groups", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws")},

		// KMS keys, aliases, grants, replicas
		{TFType: "aws_kms_key", Provider: "aws", Service: "kms", Type: "key", NameAttrs: []string{"key_id", "arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_kms_alias", Provider: "aws", Service: "kms", Type: "alias", NameAttrs: []string{"name", "alias_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_kms_external_key", Provider: "aws", Service: "kms", Type: "external-key", NameAttrs: []string{"key_id", "arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_kms_replica_key", Provider: "aws", Service: "kms", Type: "replica-key", NameAttrs: []string{"key_id", "arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_kms_replica_external_key", Provider: "aws", Service: "kms", Type: "replica-external-key", NameAttrs: []string{"key_id", "arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_kms_grant", Provider: "aws", Service: "kms", Type: "grant", NameAttrs: []string{"grant_id", "name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// Route53 records, dnssec, keys
		{TFType: "aws_route53_record", Provider: "aws", Service: "route53", Type: "record", NameAttrs: []string{"name", "fqdn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_route53_hosted_zone_dnssec", Provider: "aws", Service: "route53", Type: "dnssec", NameAttrs: []string{"hosted_zone_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_route53_key_signing_key", Provider: "aws", Service: "route53", Type: "key-signing-key", NameAttrs: []string{"name", "hosted_zone_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_route53_vpc_association_authorization", Provider: "aws", Service: "route53", Type: "vpc-association", NameAttrs: []string{"zone_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// ELB / ALB listeners, rules, certs, attachments, WAF association
		{TFType: "aws_lb_listener", Provider: "aws", Service: "elbv2", Type: "listener", NameAttrs: []string{"arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lb_listener_rule", Provider: "aws", Service: "elbv2", Type: "listener-rule", NameAttrs: []string{"arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lb_listener_certificate", Provider: "aws", Service: "elbv2", Type: "listener-certificate", NameAttrs: []string{"listener_arn", "certificate_arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_lb_target_group_attachment", Provider: "aws", Service: "elbv2", Type: "target-group-attachment", NameAttrs: []string{"target_group_arn", "target_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_wafv2_web_acl_association", Provider: "aws", Service: "wafv2", Type: "web-acl-association", NameAttrs: []string{"resource_arn", "web_acl_arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// EC2 Instances, EBS Volumes, Attachments, Tags, Launch Templates & Instance Profiles
		{TFType: "aws_instance", Provider: "aws", Service: "ec2", Type: "instance", Table: "aws_ec2_instances", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws")},
		{TFType: "aws_spot_instance_request", Provider: "aws", Service: "ec2", Type: "spot-instance-request", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ebs_volume", Provider: "aws", Service: "ec2", Type: "volume", NameAttrs: []string{"id", "tags.Name", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_volume_attachment", Provider: "aws", Service: "ec2", Type: "volume-attachment", NameAttrs: []string{"id", "volume_id", "instance_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ec2_tag", Provider: "aws", Service: "ec2", Type: "tag", NameAttrs: []string{"id", "resource_id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_launch_template", Provider: "aws", Service: "ec2", Type: "launch-template", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_iam_instance_profile", Provider: "aws", Service: "iam", Type: "instance-profile", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// DynamoDB resource policies & Application AutoScaling
		{TFType: "aws_dynamodb_resource_policy", Provider: "aws", Service: "dynamodb", Type: "resource-policy", NameAttrs: []string{"resource_arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_appautoscaling_target", Provider: "aws", Service: "autoscaling", Type: "scaling-target", NameAttrs: []string{"resource_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_appautoscaling_policy", Provider: "aws", Service: "autoscaling", Type: "scaling-policy", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// CloudFront OAC, VPC origin, policies, functions, monitoring & logs delivery
		{TFType: "aws_cloudfront_origin_access_control", Provider: "aws", Service: "cloudfront", Type: "origin-access-control", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_vpc_origin", Provider: "aws", Service: "cloudfront", Type: "vpc-origin", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_cache_policy", Provider: "aws", Service: "cloudfront", Type: "cache-policy", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_origin_request_policy", Provider: "aws", Service: "cloudfront", Type: "origin-request-policy", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_response_headers_policy", Provider: "aws", Service: "cloudfront", Type: "response-headers-policy", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_function", Provider: "aws", Service: "cloudfront", Type: "function", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_connection_function", Provider: "aws", Service: "cloudfront", Type: "connection-function", NameAttrs: []string{"id", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudfront_monitoring_subscription", Provider: "aws", Service: "cloudfront", Type: "monitoring-subscription", NameAttrs: []string{"distribution_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudwatch_log_delivery", Provider: "aws", Service: "logs", Type: "log-delivery", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudwatch_log_delivery_source", Provider: "aws", Service: "logs", Type: "log-delivery-source", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudwatch_log_delivery_destination", Provider: "aws", Service: "logs", Type: "log-delivery-destination", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// AutoScaling policies, schedules, traffic source
		{TFType: "aws_autoscaling_policy", Provider: "aws", Service: "autoscaling", Type: "policy", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_autoscaling_schedule", Provider: "aws", Service: "autoscaling", Type: "schedule", NameAttrs: []string{"scheduled_action_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_autoscaling_traffic_source_attachment", Provider: "aws", Service: "autoscaling", Type: "traffic-source-attachment", NameAttrs: []string{"id", "autoscaling_group_name"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// ECR policies, scanning, replication, public repositories
		{TFType: "aws_ecr_repository_policy", Provider: "aws", Service: "ecr", Type: "repository-policy", NameAttrs: []string{"repository", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ecr_lifecycle_policy", Provider: "aws", Service: "ecr", Type: "lifecycle-policy", NameAttrs: []string{"repository", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ecr_registry_policy", Provider: "aws", Service: "ecr", Type: "registry-policy", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ecr_registry_scanning_configuration", Provider: "aws", Service: "ecr", Type: "registry-scanning-configuration", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ecr_replication_configuration", Provider: "aws", Service: "ecr", Type: "replication-configuration", NameAttrs: []string{"id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ecr_pull_through_cache_rule", Provider: "aws", Service: "ecr", Type: "pull-through-cache-rule", NameAttrs: []string{"ecr_repository_prefix", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ecrpublic_repository", Provider: "aws", Service: "ecr", Type: "public-repository", NameAttrs: []string{"repository_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_ecrpublic_repository_policy", Provider: "aws", Service: "ecr", Type: "public-repository-policy", NameAttrs: []string{"repository_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// Secrets Manager versions, policies, rotations
		{TFType: "aws_secretsmanager_secret_version", Provider: "aws", Service: "secretsmanager", Type: "secret-version", NameAttrs: []string{"secret_id", "version_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_secretsmanager_secret_policy", Provider: "aws", Service: "secretsmanager", Type: "secret-policy", NameAttrs: []string{"secret_arn", "secret_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_secretsmanager_secret_rotation", Provider: "aws", Service: "secretsmanager", Type: "secret-rotation", NameAttrs: []string{"secret_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// OpenSearch policies, SAML, endpoints, packages & CloudWatch log resource policies
		{TFType: "aws_opensearch_domain_policy", Provider: "aws", Service: "opensearch", Type: "domain-policy", NameAttrs: []string{"domain_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_opensearch_domain_saml_options", Provider: "aws", Service: "opensearch", Type: "domain-saml-options", NameAttrs: []string{"domain_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_opensearch_vpc_endpoint", Provider: "aws", Service: "opensearch", Type: "vpc-endpoint", NameAttrs: []string{"id", "domain_arn"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_opensearch_outbound_connection", Provider: "aws", Service: "opensearch", Type: "outbound-connection", NameAttrs: []string{"connection_alias", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_opensearch_package_association", Provider: "aws", Service: "opensearch", Type: "package-association", NameAttrs: []string{"package_id", "domain_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_cloudwatch_log_resource_policy", Provider: "aws", Service: "logs", Type: "log-resource-policy", NameAttrs: []string{"policy_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},

		// EKS clusters, addons, identity providers, access entries & policies, IAM OIDC & ACM validation
		{TFType: "aws_eks_cluster", Provider: "aws", Service: "eks", Type: "cluster", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_eks_addon", Provider: "aws", Service: "eks", Type: "addon", NameAttrs: []string{"addon_name", "cluster_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_eks_identity_provider_config", Provider: "aws", Service: "eks", Type: "identity-provider-config", NameAttrs: []string{"cluster_name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_eks_access_entry", Provider: "aws", Service: "eks", Type: "access-entry", NameAttrs: []string{"cluster_name", "principal_arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_eks_access_policy_association", Provider: "aws", Service: "eks", Type: "access-policy-association", NameAttrs: []string{"cluster_name", "principal_arn", "policy_arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_iam_openid_connect_provider", Provider: "aws", Service: "iam", Type: "openid-connect-provider", NameAttrs: []string{"arn", "url", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		{TFType: "aws_acm_certificate_validation", Provider: "aws", Service: "acm", Type: "certificate-validation", NameAttrs: []string{"certificate_arn", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("aws"), RegistryOnly: true, RegionQualified: true},
		// --- Azure DevOps / SRE / Core Cloud Infrastructure ---
		{
			TFType: "azurerm_resource_group", Provider: "azure", Service: "resourcegroups", Type: "resource_group",
			Table: "azure_resource_groups", NameAttrs: []string{"name"},
			RegionAttrs: []string{"location"}, TFProvider: tf("azurerm"),
		},
		{
			TFType: "azurerm_storage_container", Provider: "azure", Service: "blob", Type: "container",
			Table: "azure_blob_containers", NameAttrs: []string{"name"},
			RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"),
		},
		{
			TFType: "azurerm_key_vault", Provider: "azure", Service: "keyvault", Type: "vault",
			Table: "azure_keyvaults", NameAttrs: []string{"name"},
			RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"),
		},
		{TFType: "azurerm_storage_account", Provider: "azure", Service: "blob", Type: "storage-account", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_storage_blob", Provider: "azure", Service: "blob", Type: "blob", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_key_vault_key", Provider: "azure", Service: "keyvault", Type: "key", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_key_vault_secret", Provider: "azure", Service: "keyvault", Type: "secret", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_key_vault_certificate", Provider: "azure", Service: "keyvault", Type: "certificate", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_key_vault_certificate_contacts", Provider: "azure", Service: "keyvault", Type: "certificate-contacts", NameAttrs: []string{"id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_virtual_network", Provider: "azure", Service: "vnet", Type: "virtual-network", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_virtual_network_dns_servers", Provider: "azure", Service: "vnet", Type: "vnet-dns-servers", NameAttrs: []string{"id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_subnet", Provider: "azure", Service: "vnet", Type: "subnet", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_subnet_network_security_group_association", Provider: "azure", Service: "vnet", Type: "subnet-nsg-association", NameAttrs: []string{"id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_subnet_route_table_association", Provider: "azure", Service: "vnet", Type: "subnet-route-table-association", NameAttrs: []string{"id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_network_security_group", Provider: "azure", Service: "vnet", Type: "network-security-group", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_network_security_rule", Provider: "azure", Service: "vnet", Type: "network-security-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_route_table", Provider: "azure", Service: "vnet", Type: "route-table", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_route", Provider: "azure", Service: "vnet", Type: "route", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_public_ip", Provider: "azure", Service: "vnet", Type: "public-ip", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_network_interface", Provider: "azure", Service: "vnet", Type: "network-interface", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_lb", Provider: "azure", Service: "vnet", Type: "load-balancer", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_lb_backend_address_pool", Provider: "azure", Service: "vnet", Type: "lb-backend-address-pool", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_lb_probe", Provider: "azure", Service: "vnet", Type: "lb-probe", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_lb_rule", Provider: "azure", Service: "vnet", Type: "lb-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_lb_nat_rule", Provider: "azure", Service: "vnet", Type: "lb-nat-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_nat_gateway", Provider: "azure", Service: "vnet", Type: "nat-gateway", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_nat_gateway_public_ip_association", Provider: "azure", Service: "vnet", Type: "nat-gateway-public-ip-association", NameAttrs: []string{"id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_container_registry", Provider: "azure", Service: "acr", Type: "container-registry", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_kubernetes_cluster", Provider: "azure", Service: "aks", Type: "cluster", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_kubernetes_cluster_node_pool", Provider: "azure", Service: "aks", Type: "node-pool", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_log_analytics_workspace", Provider: "azure", Service: "vnet", Type: "log-analytics-workspace", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_log_analytics_solution", Provider: "azure", Service: "vnet", Type: "log-analytics-solution", NameAttrs: []string{"solution_name", "id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_monitor_data_collection_rule", Provider: "azure", Service: "vnet", Type: "data-collection-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_monitor_data_collection_rule_association", Provider: "azure", Service: "vnet", Type: "data-collection-rule-association", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_role_assignment", Provider: "azure", Service: "resourcegroups", Type: "role-assignment", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_user_assigned_identity", Provider: "azure", Service: "resourcegroups", Type: "user-assigned-identity", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_server", Provider: "azure", Service: "resourcegroups", Type: "postgresql-server", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_database", Provider: "azure", Service: "resourcegroups", Type: "postgresql-database", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_firewall_rule", Provider: "azure", Service: "resourcegroups", Type: "postgresql-firewall-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_configuration", Provider: "azure", Service: "resourcegroups", Type: "postgresql-configuration", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_virtual_network_rule", Provider: "azure", Service: "resourcegroups", Type: "postgresql-vnet-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_flexible_server", Provider: "azure", Service: "resourcegroups", Type: "postgresql-flexible-server", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_flexible_server_database", Provider: "azure", Service: "resourcegroups", Type: "postgresql-flexible-database", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},
		{TFType: "azurerm_postgresql_flexible_server_firewall_rule", Provider: "azure", Service: "resourcegroups", Type: "postgresql-flexible-firewall-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"location"}, RGAttr: "resource_group_name", TFProvider: tf("azurerm"), RegistryOnly: true},

		// --- GCP DevOps / SRE / Core Cloud Infrastructure ---
		{
			TFType: "google_storage_bucket", Provider: "gcp", Service: "storage", Type: "bucket",
			Table: "gcp_gcs_buckets", NameAttrs: []string{"name"},
			RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"),
		},
		{
			TFType: "google_pubsub_topic", Provider: "gcp", Service: "pubsub", Type: "topic",
			Table: "gcp_pubsub_topics", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("google"),
		},
		{
			TFType: "google_sql_database_instance", Provider: "gcp", Service: "sql", Type: "sql_instance",
			Table: "gcp_sql_instances", NameAttrs: []string{"name"},
			RegionAttrs: []string{"region"}, TFProvider: tf("google"),
		},
		{TFType: "google_storage_bucket_object", Provider: "gcp", Service: "storage", Type: "object", NameAttrs: []string{"name"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_storage_bucket_iam_binding", Provider: "gcp", Service: "storage", Type: "bucket-iam-binding", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_storage_bucket_iam_member", Provider: "gcp", Service: "storage", Type: "bucket-iam-member", NameAttrs: []string{"bucket", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_storage_hmac_key", Provider: "gcp", Service: "storage", Type: "hmac-key", NameAttrs: []string{"access_id", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_network", Provider: "gcp", Service: "run", Type: "network", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_subnetwork", Provider: "gcp", Service: "run", Type: "subnetwork", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_subnetwork_iam_binding", Provider: "gcp", Service: "run", Type: "subnetwork-iam-binding", NameAttrs: []string{"subnetwork", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_subnetwork_iam_member", Provider: "gcp", Service: "run", Type: "subnetwork-iam-member", NameAttrs: []string{"subnetwork", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_firewall", Provider: "gcp", Service: "run", Type: "firewall", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_firewall_policy", Provider: "gcp", Service: "run", Type: "firewall-policy", NameAttrs: []string{"short_name", "name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_firewall_policy_association", Provider: "gcp", Service: "run", Type: "firewall-policy-association", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_firewall_policy_rule", Provider: "gcp", Service: "run", Type: "firewall-policy-rule", NameAttrs: []string{"firewall_policy", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_network_firewall_policy", Provider: "gcp", Service: "run", Type: "network-firewall-policy", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_network_firewall_policy_association", Provider: "gcp", Service: "run", Type: "network-firewall-policy-association", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_network_firewall_policy_rule", Provider: "gcp", Service: "run", Type: "network-firewall-policy-rule", NameAttrs: []string{"firewall_policy", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_region_network_firewall_policy", Provider: "gcp", Service: "run", Type: "region-network-firewall-policy", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_region_network_firewall_policy_association", Provider: "gcp", Service: "run", Type: "region-network-firewall-policy-association", NameAttrs: []string{"name", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_region_network_firewall_policy_rule", Provider: "gcp", Service: "run", Type: "region-network-firewall-policy-rule", NameAttrs: []string{"firewall_policy", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_route", Provider: "gcp", Service: "run", Type: "route", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_router", Provider: "gcp", Service: "run", Type: "router", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_router_nat", Provider: "gcp", Service: "run", Type: "router-nat", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_address", Provider: "gcp", Service: "run", Type: "address", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_global_address", Provider: "gcp", Service: "run", Type: "global-address", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_forwarding_rule", Provider: "gcp", Service: "run", Type: "forwarding-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_global_forwarding_rule", Provider: "gcp", Service: "run", Type: "global-forwarding-rule", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_compute_network_peering", Provider: "gcp", Service: "run", Type: "network-peering", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_service_networking_connection", Provider: "gcp", Service: "run", Type: "service-networking-connection", NameAttrs: []string{"network", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_vpc_access_connector", Provider: "gcp", Service: "run", Type: "vpc-access-connector", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_container_cluster", Provider: "gcp", Service: "gke", Type: "cluster", NameAttrs: []string{"name"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_container_node_pool", Provider: "gcp", Service: "gke", Type: "node-pool", NameAttrs: []string{"name"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_secret_manager_secret", Provider: "gcp", Service: "secretmanager", Type: "secret", NameAttrs: []string{"secret_id", "name"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_secret_manager_secret_version", Provider: "gcp", Service: "secretmanager", Type: "secret-version", NameAttrs: []string{"secret", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_secret_manager_secret_iam_binding", Provider: "gcp", Service: "secretmanager", Type: "secret-iam-binding", NameAttrs: []string{"secret_id", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_secret_manager_secret_iam_member", Provider: "gcp", Service: "secretmanager", Type: "secret-iam-member", NameAttrs: []string{"secret_id", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_kms_key_ring", Provider: "gcp", Service: "secretmanager", Type: "key-ring", NameAttrs: []string{"name"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_kms_key_ring_iam_binding", Provider: "gcp", Service: "secretmanager", Type: "key-ring-iam-binding", NameAttrs: []string{"key_ring_id", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_kms_key_ring_iam_member", Provider: "gcp", Service: "secretmanager", Type: "key-ring-iam-member", NameAttrs: []string{"key_ring_id", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_kms_crypto_key", Provider: "gcp", Service: "secretmanager", Type: "crypto-key", NameAttrs: []string{"name"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_kms_crypto_key_iam_binding", Provider: "gcp", Service: "secretmanager", Type: "crypto-key-iam-binding", NameAttrs: []string{"crypto_key_id", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_kms_crypto_key_iam_member", Provider: "gcp", Service: "secretmanager", Type: "crypto-key-iam-member", NameAttrs: []string{"crypto_key_id", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_sql_database", Provider: "gcp", Service: "sql", Type: "database", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_sql_user", Provider: "gcp", Service: "sql", Type: "user", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_pubsub_topic_iam_binding", Provider: "gcp", Service: "pubsub", Type: "topic-iam-binding", NameAttrs: []string{"topic", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_pubsub_topic_iam_member", Provider: "gcp", Service: "pubsub", Type: "topic-iam-member", NameAttrs: []string{"topic", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_pubsub_subscription", Provider: "gcp", Service: "pubsub", Type: "subscription", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_pubsub_subscription_iam_binding", Provider: "gcp", Service: "pubsub", Type: "subscription-iam-binding", NameAttrs: []string{"subscription", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_pubsub_subscription_iam_member", Provider: "gcp", Service: "pubsub", Type: "subscription-iam-member", NameAttrs: []string{"subscription", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_pubsub_schema", Provider: "gcp", Service: "pubsub", Type: "schema", NameAttrs: []string{"name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_service_account", Provider: "gcp", Service: "run", Type: "service-account", NameAttrs: []string{"account_id", "email", "name"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_service_account_key", Provider: "gcp", Service: "run", Type: "service-account-key", NameAttrs: []string{"service_account_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_service_account_iam_binding", Provider: "gcp", Service: "run", Type: "service-account-iam-binding", NameAttrs: []string{"service_account_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_service_account_iam_member", Provider: "gcp", Service: "run", Type: "service-account-iam-member", NameAttrs: []string{"service_account_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_project_iam_binding", Provider: "gcp", Service: "run", Type: "project-iam-binding", NameAttrs: []string{"project", "role", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_project_iam_member", Provider: "gcp", Service: "run", Type: "project-iam-member", NameAttrs: []string{"project", "member", "role", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_project_iam_custom_role", Provider: "gcp", Service: "run", Type: "project-iam-custom-role", NameAttrs: []string{"role_id", "title", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_project_iam_audit_config", Provider: "gcp", Service: "run", Type: "project-iam-audit-config", NameAttrs: []string{"project", "service", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_organization_iam_binding", Provider: "gcp", Service: "run", Type: "organization-iam-binding", NameAttrs: []string{"org_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_organization_iam_member", Provider: "gcp", Service: "run", Type: "organization-iam-member", NameAttrs: []string{"org_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_organization_iam_custom_role", Provider: "gcp", Service: "run", Type: "organization-iam-custom-role", NameAttrs: []string{"role_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_billing_account_iam_binding", Provider: "gcp", Service: "run", Type: "billing-account-iam-binding", NameAttrs: []string{"billing_account_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_billing_account_iam_member", Provider: "gcp", Service: "run", Type: "billing-account-iam-member", NameAttrs: []string{"billing_account_id", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_folder_iam_binding", Provider: "gcp", Service: "run", Type: "folder-iam-binding", NameAttrs: []string{"folder", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_folder_iam_member", Provider: "gcp", Service: "run", Type: "folder-iam-member", NameAttrs: []string{"folder", "id"}, RegionAttrs: []string{"region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_cloud_run_v2_service", Provider: "gcp", Service: "run", Type: "service", NameAttrs: []string{"name"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_cloud_run_service_iam_binding", Provider: "gcp", Service: "run", Type: "service-iam-binding", NameAttrs: []string{"service", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
		{TFType: "google_cloud_run_service_iam_member", Provider: "gcp", Service: "run", Type: "service-iam-member", NameAttrs: []string{"service", "id"}, RegionAttrs: []string{"location", "region"}, TFProvider: tf("google"), RegistryOnly: true},
	} {
		RegisterImporter(imp)
	}
}

// name resolves the resource name from attributes, falling back to the
// terraform resource label.
func (imp *Importer) name(attrs map[string]any, label string) string {
	for _, k := range imp.NameAttrs {
		if s, ok := attrs[k].(string); ok && s != "" {
			return s
		}
	}
	return label
}

// region resolves the region/location from attributes ("" when absent).
func (imp *Importer) region(attrs map[string]any) string {
	for _, k := range imp.RegionAttrs {
		if s, ok := attrs[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// resourceGroup resolves the azure resource group name ("" when absent).
func (imp *Importer) resourceGroup(attrs map[string]any) string {
	if imp.RGAttr == "" {
		return ""
	}
	if s, ok := attrs[imp.RGAttr].(string); ok {
		return s
	}
	return ""
}

// hasResourceGroupColumn reports whether the importer's primary table
// carries a resource_group column (contract addendum A, azure key vault).
func (imp *Importer) hasResourceGroupColumn() bool {
	return imp.Table == "azure_keyvaults"
}

// sanitizeTFName makes a terraform-legal resource label for export.
func sanitizeTFName(name string) string {
	var b strings.Builder
	for i, r := range name {
		ok := r == '_' || r == '-' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			r = '_'
		}
		if i == 0 && r >= '0' && r <= '9' {
			b.WriteByte('_')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if out == "" {
		out = "resource"
	}
	return out
}
