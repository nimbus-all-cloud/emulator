package conformance

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func conformanceJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	value := map[string]any{}
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode response: %v: %s", err, truncate(body))
	}
	return value
}

func conformanceRESTJSON(t *testing.T, c *client, method, path, signingService string, value any) (int, []byte) {
	t.Helper()
	body := []byte(nil)
	if value != nil {
		var err error
		body, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	headers := sigV4(signingService)
	headers["Content-Type"] = "application/json"
	return c.do(t, method, path, headers, body)
}

func awsAPIGateway() serviceCase {
	var id string
	return serviceCase{provider: "aws", service: "apigateway", ops: []smokeOp{
		{name: "create-rest-api", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodPost, "/aws/restapis", "apigateway", map[string]any{"name": "conf-rest-api"})
			wantStatus(t, code, body, http.StatusCreated)
			id, _ = conformanceJSON(t, body)["id"].(string)
		}},
		{name: "list-rest-apis", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodGet, "/aws/restapis", "apigateway", nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-rest-api")
		}},
		{name: "delete-rest-api", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodDelete, "/aws/restapis/"+id, "apigateway", nil)
			wantStatus(t, code, body, http.StatusAccepted)
		}},
	}}
}

func awsAPIGatewayV2() serviceCase {
	var id string
	return serviceCase{provider: "aws", service: "apigatewayv2", ops: []smokeOp{
		{name: "create-http-api", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodPost, "/aws/v2/apis", "apigateway", map[string]any{"Name": "conf-http-api", "ProtocolType": "HTTP"})
			wantStatus(t, code, body, http.StatusCreated)
			id, _ = conformanceJSON(t, body)["ApiId"].(string)
		}},
		{name: "list-http-apis", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodGet, "/aws/v2/apis", "apigateway", nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-http-api")
		}},
		{name: "delete-http-api", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodDelete, "/aws/v2/apis/"+id, "apigateway", nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
	}}
}

func awsELBv2() serviceCase {
	var arn string
	return serviceCase{provider: "aws", service: "elbv2", ops: []smokeOp{
		{name: "create-load-balancer", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateLoadBalancer", "Name": "conf-alb", "Type": "application"})
			wantStatus(t, code, body, http.StatusOK)
			arn = between(string(body), "<LoadBalancerArn>", "</LoadBalancerArn>")
		}},
		{name: "describe-load-balancers", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DescribeLoadBalancers"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-alb")
		}},
		{name: "delete-load-balancer", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteLoadBalancer", "LoadBalancerArn": arn})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsRoute53() serviceCase {
	var id string
	return serviceCase{provider: "aws", service: "route53", ops: []smokeOp{
		{name: "create-hosted-zone", run: func(t *testing.T, c *client) {
			body := []byte(`<CreateHostedZoneRequest><Name>conf.example.test.</Name><CallerReference>conformance</CallerReference></CreateHostedZoneRequest>`)
			code, response := c.do(t, http.MethodPost, "/aws/2013-04-01/hostedzone", sigV4("route53"), body)
			wantStatus(t, code, response, http.StatusCreated)
			id = strings.TrimPrefix(between(string(response), "<Id>", "</Id>"), "/hostedzone/")
		}},
		{name: "list-hosted-zones", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/aws/2013-04-01/hostedzone", sigV4("route53"), nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf.example.test.")
		}},
		{name: "delete-hosted-zone", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/aws/2013-04-01/hostedzone/"+id, sigV4("route53"), nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsCloudFront() serviceCase {
	var id string
	return serviceCase{provider: "aws", service: "cloudfront", ops: []smokeOp{
		{name: "create-distribution", run: func(t *testing.T, c *client) {
			request := []byte(`<DistributionConfig><CallerReference>conformance</CallerReference><Comment>conf-edge</Comment><Enabled>true</Enabled></DistributionConfig>`)
			code, body := c.do(t, http.MethodPost, "/aws/2020-05-31/distribution", sigV4("cloudfront"), request)
			wantStatus(t, code, body, http.StatusCreated)
			id = between(string(body), "<Id>", "</Id>")
		}},
		{name: "list-distributions", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/aws/2020-05-31/distribution", sigV4("cloudfront"), nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, id)
		}},
		{name: "delete-distribution", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/aws/2020-05-31/distribution/"+id, sigV4("cloudfront"), nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
	}}
}

func awsACM() serviceCase {
	var arn string
	return serviceCase{provider: "aws", service: "acm", ops: []smokeOp{
		{name: "request-certificate", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "CertificateManager.RequestCertificate", map[string]any{"DomainName": "conf.example.test"})
			wantStatus(t, code, body, http.StatusOK)
			arn, _ = conformanceJSON(t, body)["CertificateArn"].(string)
		}},
		{name: "list-certificates", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "CertificateManager.ListCertificates", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf.example.test")
		}},
		{name: "delete-certificate", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "CertificateManager.DeleteCertificate", map[string]any{"CertificateArn": arn})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsAutoScaling() serviceCase {
	return serviceCase{provider: "aws", service: "autoscaling", ops: []smokeOp{
		{name: "create-group", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateAutoScalingGroup", "AutoScalingGroupName": "conf-asg", "MinSize": "0", "MaxSize": "2"})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "describe-groups", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DescribeAutoScalingGroups"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-asg")
		}},
		{name: "delete-group", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteAutoScalingGroup", "AutoScalingGroupName": "conf-asg"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsCloudFormation() serviceCase {
	return serviceCase{provider: "aws", service: "cloudformation", ops: []smokeOp{
		{name: "create-stack", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateStack", "StackName": "conf-stack", "TemplateBody": `{"Resources":{}}`})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "describe-stack", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DescribeStacks", "StackName": "conf-stack"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "CREATE_COMPLETE")
		}},
		{name: "delete-stack", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteStack", "StackName": "conf-stack"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsDynamoDBStreams() serviceCase {
	return serviceCase{provider: "aws", service: "dynamodbstreams", ops: []smokeOp{
		{name: "create-streamed-table", run: func(t *testing.T, c *client) {
			payload := map[string]any{"TableName": "conf-stream-table", "KeySchema": []any{map[string]any{"AttributeName": "id", "KeyType": "HASH"}}, "AttributeDefinitions": []any{map[string]any{"AttributeName": "id", "AttributeType": "S"}}, "BillingMode": "PAY_PER_REQUEST", "StreamSpecification": map[string]any{"StreamEnabled": true, "StreamViewType": "NEW_AND_OLD_IMAGES"}}
			code, body := c.awsJSON(t, "/aws/", "DynamoDB_20120810.CreateTable", payload)
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-streams", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "DynamoDBStreams_20120810.ListStreams", map[string]any{"TableName": "conf-stream-table"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-stream-table/stream/")
		}},
		{name: "delete-streamed-table", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "DynamoDB_20120810.DeleteTable", map[string]any{"TableName": "conf-stream-table"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsFirehose() serviceCase {
	return serviceCase{provider: "aws", service: "firehose", ops: []smokeOp{
		{name: "create-delivery-stream", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "Firehose_20150804.CreateDeliveryStream", map[string]any{"DeliveryStreamName": "conf-firehose"})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-delivery-streams", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "Firehose_20150804.ListDeliveryStreams", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-firehose")
		}},
		{name: "delete-delivery-stream", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "Firehose_20150804.DeleteDeliveryStream", map[string]any{"DeliveryStreamName": "conf-firehose"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsSES() serviceCase {
	return serviceCase{provider: "aws", service: "ses", ops: []smokeOp{
		{name: "verify-identity", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "VerifyEmailIdentity", "EmailAddress": "conf@example.test"})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-identities", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "ListIdentities"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf@example.test")
		}},
		{name: "delete-identity", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteIdentity", "Identity": "conf@example.test"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsSESV2() serviceCase {
	identity := "conf-v2.example.test"
	return serviceCase{provider: "aws", service: "sesv2", ops: []smokeOp{
		{name: "create-identity", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodPost, "/aws/v2/email/identities", "ses", map[string]any{"EmailIdentity": identity})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-identities", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodGet, "/aws/v2/email/identities", "ses", nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, identity)
		}},
		{name: "delete-identity", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodDelete, "/aws/v2/email/identities/"+url.PathEscape(identity), "ses", nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
	}}
}

func awsKafka() serviceCase {
	return serviceCase{provider: "aws", service: "kafka", ops: []smokeOp{
		{name: "create-cluster", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodPost, "/aws/v1/clusters", "kafka", map[string]any{"ClusterName": "conf-msk", "KafkaVersion": "3.7.x", "NumberOfBrokerNodes": 3})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-clusters", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodGet, "/aws/v1/clusters", "kafka", nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-msk")
		}},
		{name: "delete-cluster", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodDelete, "/aws/v1/clusters/conf-msk", "kafka", nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsGlue() serviceCase {
	return serviceCase{provider: "aws", service: "glue", ops: []smokeOp{
		{name: "create-database", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AWSGlue.CreateDatabase", map[string]any{"DatabaseInput": map[string]any{"Name": "conf_catalog"}})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-databases", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AWSGlue.GetDatabases", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf_catalog")
		}},
		{name: "delete-database", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AWSGlue.DeleteDatabase", map[string]any{"Name": "conf_catalog"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsAthena() serviceCase {
	return serviceCase{provider: "aws", service: "athena", ops: []smokeOp{
		{name: "create-workgroup", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AmazonAthena.CreateWorkGroup", map[string]any{"Name": "conf-workgroup"})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-workgroups", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AmazonAthena.ListWorkGroups", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-workgroup")
		}},
		{name: "delete-workgroup", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "AmazonAthena.DeleteWorkGroup", map[string]any{"WorkGroup": "conf-workgroup"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsEBS() serviceCase {
	var snapshotID string
	return serviceCase{provider: "aws", service: "ebs", ops: []smokeOp{
		{name: "start-snapshot", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "Ebs.StartSnapshot", map[string]any{"VolumeSize": 1})
			wantStatus(t, code, body, http.StatusOK)
			snapshotID, _ = conformanceJSON(t, body)["SnapshotId"].(string)
		}},
		{name: "complete-snapshot", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "Ebs.CompleteSnapshot", map[string]any{"SnapshotId": snapshotID, "ChangedBlocksCount": 0})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "completed")
		}},
		{name: "delete-snapshot", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "Ebs.DeleteSnapshot", map[string]any{"SnapshotId": snapshotID})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsEFS() serviceCase {
	var id string
	return serviceCase{provider: "aws", service: "efs", ops: []smokeOp{
		{name: "create-file-system", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodPost, "/aws/2015-02-01/file-systems", "elasticfilesystem", map[string]any{"CreationToken": "conf-efs", "Encrypted": true})
			wantStatus(t, code, body, http.StatusCreated)
			id, _ = conformanceJSON(t, body)["FileSystemId"].(string)
		}},
		{name: "list-file-systems", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodGet, "/aws/2015-02-01/file-systems", "elasticfilesystem", nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, id)
		}},
		{name: "delete-file-system", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodDelete, "/aws/2015-02-01/file-systems/"+id, "elasticfilesystem", nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
	}}
}

func awsEMR() serviceCase {
	var id string
	return serviceCase{provider: "aws", service: "emr", ops: []smokeOp{
		{name: "run-job-flow", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "RunJobFlow", "Name": "conf-emr", "ReleaseLabel": "emr-7.0.0"})
			wantStatus(t, code, body, http.StatusOK)
			id = between(string(body), "<JobFlowId>", "</JobFlowId>")
		}},
		{name: "list-clusters", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "ListClusters"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, id)
		}},
		{name: "terminate-job-flow", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "TerminateJobFlows", "JobFlowIds.member.1": id})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsElastiCache() serviceCase {
	return serviceCase{provider: "aws", service: "elasticache", ops: []smokeOp{
		{name: "create-cache-cluster", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateCacheCluster", "CacheClusterId": "conf-cache", "Engine": "redis"})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "describe-cache-cluster", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DescribeCacheClusters", "CacheClusterId": "conf-cache"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-cache")
		}},
		{name: "delete-cache-cluster", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteCacheCluster", "CacheClusterId": "conf-cache"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsOpenSearch() serviceCase {
	return serviceCase{provider: "aws", service: "opensearch", ops: []smokeOp{
		{name: "create-domain", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodPost, "/aws/2021-01-01/opensearch/domain", "es", map[string]any{"DomainName": "conf-search"})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-domains", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodGet, "/aws/2021-01-01/opensearch/domain", "es", nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-search")
		}},
		{name: "delete-domain", run: func(t *testing.T, c *client) {
			code, body := conformanceRESTJSON(t, c, http.MethodDelete, "/aws/2021-01-01/opensearch/domain/conf-search", "es", nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}
