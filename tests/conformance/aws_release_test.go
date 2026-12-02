package conformance

import (
	"net/http"
	"testing"
)

type releaseConformanceSpec struct {
	service string
	target  string
	create  string
	get     string
	list    string
	delete  string
	name    string
	body    map[string]any
	lookup  map[string]any
}

func awsReleaseConformanceServices() []serviceCase {
	specs := []releaseConformanceSpec{
		{"cognito", "AWSCognitoIdentityProviderService", "CreateUserPool", "DescribeUserPool", "ListUserPools", "DeleteUserPool", "conf-user-pool", map[string]any{"Name": "conf-user-pool"}, map[string]any{"Name": "conf-user-pool"}},
		{"appsync", "AppSync", "CreateGraphqlApi", "GetGraphqlApi", "ListGraphqlApis", "DeleteGraphqlApi", "conf-graphql", map[string]any{"name": "conf-graphql", "authenticationType": "API_KEY"}, map[string]any{"name": "conf-graphql"}},
		{"cloudmap", "Route53AutoNaming", "CreateService", "GetService", "ListServices", "DeleteService", "conf-discovery", map[string]any{"Name": "conf-discovery"}, map[string]any{"Name": "conf-discovery"}},
		{"appconfig", "AppConfig", "CreateApplication", "GetApplication", "ListApplications", "DeleteApplication", "conf-app", map[string]any{"Name": "conf-app"}, map[string]any{"Name": "conf-app"}},
		{"backup", "Backup", "CreateBackupVault", "DescribeBackupVault", "ListBackupVaults", "DeleteBackupVault", "conf-vault", map[string]any{"BackupVaultName": "conf-vault"}, map[string]any{"BackupVaultName": "conf-vault"}},
		{"cloudtrail", "CloudTrail", "CreateTrail", "GetTrail", "ListTrails", "DeleteTrail", "conf-trail", map[string]any{"Name": "conf-trail", "S3BucketName": "conf-logs"}, map[string]any{"Name": "conf-trail"}},
		{"config", "StarlingDoveService", "PutConfigurationRecorder", "DescribeConfigurationRecorder", "DescribeConfigurationRecorders", "DeleteConfigurationRecorder", "conf-recorder", map[string]any{"ConfigurationRecorder": map[string]any{"Name": "conf-recorder"}}, map[string]any{"ConfigurationRecorderName": "conf-recorder"}},
		{"resourcegroups", "ResourceGroups", "CreateGroup", "GetGroup", "ListGroups", "DeleteGroup", "conf-group", map[string]any{"Name": "conf-group"}, map[string]any{"Name": "conf-group"}},
		{"cloudcontrol", "CloudControl", "CreateResource", "GetResource", "ListResources", "DeleteResource", "conf-resource", map[string]any{"Identifier": "conf-resource", "TypeName": "AWS::S3::Bucket", "DesiredState": `{}`}, map[string]any{"Identifier": "conf-resource"}},
		{"inspector2", "Inspector2", "CreateFilter", "GetFilter", "ListFilters", "DeleteFilter", "conf-filter", map[string]any{"name": "conf-filter", "filterAction": "NONE"}, map[string]any{"name": "conf-filter"}},
		{"organizations", "AWSOrganizationsV20161128", "CreateOrganizationalUnit", "DescribeOrganizationalUnit", "ListOrganizationalUnitsForParent", "DeleteOrganizationalUnit", "conf-unit", map[string]any{"Name": "conf-unit", "ParentId": "r-nimbus"}, map[string]any{"Name": "conf-unit"}},
		{"account", "Account", "PutAlternateContact", "GetAlternateContact", "ListAlternateContacts", "DeleteAlternateContact", "OPERATIONS", map[string]any{"AlternateContactType": "OPERATIONS", "EmailAddress": "nimbus@example.test"}, map[string]any{"AlternateContactType": "OPERATIONS"}},
		{"bedrock", "Bedrock", "CreateGuardrail", "GetGuardrail", "ListGuardrails", "DeleteGuardrail", "conf-guardrail", map[string]any{"name": "conf-guardrail"}, map[string]any{"name": "conf-guardrail"}},
		{"iot", "AWSIoTService", "CreateThing", "DescribeThing", "ListThings", "DeleteThing", "conf-thing", map[string]any{"thingName": "conf-thing"}, map[string]any{"thingName": "conf-thing"}},
		{"scheduler", "Scheduler", "CreateSchedule", "GetSchedule", "ListSchedules", "DeleteSchedule", "conf-schedule", map[string]any{"Name": "conf-schedule", "ScheduleExpression": "rate(1 hour)"}, map[string]any{"Name": "conf-schedule"}},
		{"transfer", "TransferService", "CreateServer", "DescribeServer", "ListServers", "DeleteServer", "conf-transfer", map[string]any{"ServerId": "conf-transfer", "Protocols": []any{"SFTP"}}, map[string]any{"ServerId": "conf-transfer"}},
		{"batch", "Batch", "CreateComputeEnvironment", "DescribeComputeEnvironments", "ListComputeEnvironments", "DeleteComputeEnvironment", "conf-compute", map[string]any{"computeEnvironmentName": "conf-compute", "type": "MANAGED"}, map[string]any{"computeEnvironmentName": "conf-compute"}},
		{"dsql", "DSQL", "CreateCluster", "GetCluster", "ListClusters", "DeleteCluster", "conf-dsql", map[string]any{"identifier": "conf-dsql"}, map[string]any{"identifier": "conf-dsql"}},
		{"s3tables", "S3Tables", "CreateTableBucket", "GetTableBucket", "ListTableBuckets", "DeleteTableBucket", "conf-table-bucket", map[string]any{"name": "conf-table-bucket"}, map[string]any{"name": "conf-table-bucket"}},
		{"s3files", "S3Files", "CreateFileSystem", "GetFileSystem", "ListFileSystems", "DeleteFileSystem", "conf-file-system", map[string]any{"name": "conf-file-system"}, map[string]any{"name": "conf-file-system"}},
		{"waf", "AWSWAF_20150824", "CreateWebACL", "GetWebACL", "ListWebACLs", "DeleteWebACL", "conf-classic-acl", map[string]any{"Name": "conf-classic-acl", "MetricName": "confClassicACL"}, map[string]any{"Name": "conf-classic-acl"}},
	}
	services := make([]serviceCase, 0, len(specs)+1)
	for _, spec := range specs {
		spec := spec
		services = append(services, serviceCase{provider: "aws", service: spec.service, ops: []smokeOp{
			{name: "create", run: func(t *testing.T, c *client) {
				code, body := c.awsJSON(t, "/aws/", spec.target+"."+spec.create, spec.body)
				wantStatus(t, code, body, http.StatusOK)
			}},
			{name: "get", run: func(t *testing.T, c *client) {
				code, body := c.awsJSON(t, "/aws/", spec.target+"."+spec.get, spec.lookup)
				wantStatus(t, code, body, http.StatusOK)
				wantContains(t, body, spec.name)
			}},
			{name: "list", run: func(t *testing.T, c *client) {
				code, body := c.awsJSON(t, "/aws/", spec.target+"."+spec.list, map[string]any{})
				wantStatus(t, code, body, http.StatusOK)
				wantContains(t, body, spec.name)
			}},
			{name: "delete", run: func(t *testing.T, c *client) {
				code, body := c.awsJSON(t, "/aws/", spec.target+"."+spec.delete, spec.lookup)
				wantStatus(t, code, body, http.StatusOK)
			}},
		}})
	}
	services = append(services, serviceCase{provider: "aws", service: "rdsdata", ops: []smokeOp{
		{name: "execute-statement", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AWSRDSDataService.ExecuteStatement", map[string]any{
				"resourceArn": "arn:aws:rds:us-east-1:000000000000:cluster:nimbus", "sql": "SELECT 1",
			})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-statements", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AWSRDSDataService.ListStatements", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "SELECT 1")
		}},
	}})
	return services
}
