package aws

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type releaseServiceCase struct {
	service string
	target  string
	body    map[string]any
}

var releaseServiceCases = []releaseServiceCase{
	{"cognito", "AWSCognitoIdentityProviderService", map[string]any{"Name": "release-user-pool"}},
	{"appsync", "AppSync", map[string]any{"name": "release-graphql-api", "authenticationType": "API_KEY"}},
	{"cloudmap", "Route53AutoNaming", map[string]any{"Name": "release-discovery"}},
	{"appconfig", "AppConfig", map[string]any{"Name": "release-app"}},
	{"backup", "Backup", map[string]any{"BackupVaultName": "release-vault"}},
	{"cloudtrail", "CloudTrail", map[string]any{"Name": "release-trail", "S3BucketName": "release-logs"}},
	{"config", "StarlingDoveService", map[string]any{"ConfigurationRecorder": map[string]any{"Name": "release-recorder"}}},
	{"resourcegroups", "ResourceGroups", map[string]any{"Name": "release-group"}},
	{"cloudcontrol", "CloudControl", map[string]any{"Identifier": "release-resource", "TypeName": "AWS::S3::Bucket", "DesiredState": `{}`}},
	{"inspector2", "Inspector2", map[string]any{"name": "release-filter", "filterAction": "NONE"}},
	{"organizations", "AWSOrganizationsV20161128", map[string]any{"Name": "release-unit", "ParentId": "r-nimbus"}},
	{"account", "Account", map[string]any{"AlternateContactType": "OPERATIONS", "EmailAddress": "nimbus@example.test"}},
	{"bedrock", "Bedrock", map[string]any{"name": "release-guardrail"}},
	{"iot", "AWSIoTService", map[string]any{"thingName": "release-thing"}},
	{"scheduler", "Scheduler", map[string]any{"Name": "release-schedule", "ScheduleExpression": "rate(1 hour)"}},
	{"transfer", "TransferService", map[string]any{"ServerId": "release-transfer", "Protocols": []any{"SFTP"}}},
	{"batch", "Batch", map[string]any{"computeEnvironmentName": "release-compute", "type": "MANAGED"}},
	{"dsql", "DSQL", map[string]any{"identifier": "release-dsql"}},
	{"rdsdata", "AWSRDSDataService", map[string]any{"resourceArn": "arn:aws:rds:us-east-1:000000000000:cluster:nimbus", "sql": "SELECT 1"}},
	{"s3tables", "S3Tables", map[string]any{"name": "release-table-bucket"}},
	{"s3files", "S3Files", map[string]any{"name": "release-file-system"}},
	{"waf", "AWSWAF_20150824", map[string]any{"Name": "release-classic-acl", "MetricName": "releaseClassicACL"}},
}

func TestReleaseAWSServiceLifecycles(t *testing.T) {
	server, store := newAWSHarness(t)
	base := server.URL + "/aws/"
	for _, testCase := range releaseServiceCases {
		t.Run(testCase.service, func(t *testing.T) {
			spec := releaseAWSServiceSpecs[testCase.service]
			status, body := jsonTarget(t, base, testCase.target+"."+spec.Create, testCase.body)
			requireAWSStatus(t, status, http.StatusOK, body)
			rows, err := store.ListResources("aws", testCase.service)
			if err != nil || len(rows) != 1 {
				t.Fatalf("registry rows = %+v, err=%v", rows, err)
			}
			attributes := map[string]any{}
			if err := json.Unmarshal([]byte(rows[0].Attributes), &attributes); err != nil {
				t.Fatal(err)
			}
			identifier := str(attributes[spec.IDField])
			if identifier == "" {
				t.Fatalf("%s response did not persist %s: %s", testCase.service, spec.IDField, rows[0].Attributes)
			}
			lookup := map[string]any{spec.IDField: identifier}
			status, body = jsonTarget(t, base, testCase.target+"."+spec.Get, lookup)
			requireAWSStatus(t, status, http.StatusOK, body)
			status, body = jsonTarget(t, base, testCase.target+"."+spec.List, map[string]any{})
			requireAWSStatus(t, status, http.StatusOK, body)
			if !strings.Contains(string(body), identifier) {
				t.Fatalf("list response omitted identifier %q: %s", identifier, body)
			}
			status, body = jsonTarget(t, base, testCase.target+"."+spec.Delete, lookup)
			requireAWSStatus(t, status, http.StatusOK, body)
			rows, err = store.ListResources("aws", testCase.service)
			if err != nil || len(rows) != 0 {
				t.Fatalf("resource remained after delete: %+v, err=%v", rows, err)
			}
		})
	}
}

func TestReleaseAWSServiceRegionAndPartitionIsolation(t *testing.T) {
	server, _ := newAWSHarness(t)
	create := func(region, partition string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"Name": "same-pool"})
		headers := sigV4("cognito-idp")
		headers["X-Amz-Target"] = "AWSCognitoIdentityProviderService.CreateUserPool"
		headers["X-Nimbus-Region"] = region
		headers["X-Nimbus-Partition"] = partition
		status, body := doReq(t, http.MethodPost, server.URL+"/aws/", headers, payload)
		if status != http.StatusOK {
			t.Fatalf("create %s/%s: %d %s", region, partition, status, body)
		}
	}
	create("us-east-1", "aws")
	create("us-west-2", "aws")
	create("us-east-1", "aws-cn")

	for _, location := range [][2]string{{"us-east-1", "aws"}, {"us-west-2", "aws"}, {"us-east-1", "aws-cn"}} {
		payload := []byte(`{}`)
		headers := sigV4("cognito-idp")
		headers["X-Amz-Target"] = "AWSCognitoIdentityProviderService.ListUserPools"
		headers["X-Nimbus-Region"] = location[0]
		headers["X-Nimbus-Partition"] = location[1]
		status, body := doReq(t, http.MethodPost, server.URL+"/aws/", headers, payload)
		if status != http.StatusOK || strings.Count(string(body), "same-pool") != 1 {
			t.Fatalf("list %s: %d %s", fmt.Sprint(location), status, body)
		}
	}
}
