package aws

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func requireAWSStatus(t *testing.T, status, want int, body []byte) {
	t.Helper()
	if status != want {
		t.Fatalf("status = %d, want %d: %s", status, want, body)
	}
}

func JSONMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	value := map[string]any{}
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode JSON %q: %v", body, err)
	}
	return value
}

func extractBetween(t *testing.T, value, start, end string) string {
	t.Helper()
	left := strings.Index(value, start)
	if left < 0 {
		t.Fatalf("response missing %q: %s", start, value)
	}
	value = value[left+len(start):]
	right := strings.Index(value, end)
	if right < 0 {
		t.Fatalf("response missing %q", end)
	}
	return value[:right]
}

func restJSON(t *testing.T, method, rawURL, service string, payload any) (int, []byte) {
	t.Helper()
	body := []byte(nil)
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
	}
	headers := sigV4(service)
	headers["Content-Type"] = "application/json"
	return doReq(t, method, rawURL, headers, body)
}

func TestExtendedAWSServiceLifecycles(t *testing.T) {
	server, _ := newAWSHarness(t)
	base := server.URL + "/aws"

	t.Run("apigateway", func(t *testing.T) {
		status, body := restJSON(t, http.MethodPost, base+"/restapis", "apigateway", map[string]any{"name": "orders"})
		requireAWSStatus(t, status, http.StatusCreated, body)
		id := str(JSONMap(t, body)["id"])
		status, body = restJSON(t, http.MethodGet, base+"/restapis", "apigateway", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "orders") {
			t.Fatalf("list response = %s", body)
		}
		status, body = restJSON(t, http.MethodDelete, base+"/restapis/"+id, "apigateway", nil)
		requireAWSStatus(t, status, http.StatusAccepted, body)
	})

	t.Run("apigatewayv2", func(t *testing.T) {
		status, body := restJSON(t, http.MethodPost, base+"/v2/apis", "apigateway", map[string]any{"Name": "events", "ProtocolType": "HTTP"})
		requireAWSStatus(t, status, http.StatusCreated, body)
		id := str(JSONMap(t, body)["ApiId"])
		status, body = restJSON(t, http.MethodGet, base+"/v2/apis", "apigateway", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "events") {
			t.Fatalf("list response = %s", body)
		}
		status, body = restJSON(t, http.MethodDelete, base+"/v2/apis/"+id, "apigateway", nil)
		requireAWSStatus(t, status, http.StatusNoContent, body)
	})

	t.Run("elbv2", func(t *testing.T) {
		status, body := formPost(t, base+"/", map[string]string{"Action": "CreateLoadBalancer", "Name": "edge", "Type": "application"})
		requireAWSStatus(t, status, http.StatusOK, body)
		loadBalancerARN := extractBetween(t, string(body), "<LoadBalancerArn>", "</LoadBalancerArn>")
		status, body = formPost(t, base+"/", map[string]string{"Action": "DescribeLoadBalancers"})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "edge") {
			t.Fatalf("describe response = %s", body)
		}
		status, body = formPost(t, base+"/", map[string]string{"Action": "DeleteLoadBalancer", "LoadBalancerArn": loadBalancerARN})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("route53", func(t *testing.T) {
		request := `<CreateHostedZoneRequest><Name>example.test.</Name><CallerReference>test-1</CallerReference></CreateHostedZoneRequest>`
		status, body := doReq(t, http.MethodPost, base+"/2013-04-01/hostedzone", sigV4("route53"), []byte(request))
		requireAWSStatus(t, status, http.StatusCreated, body)
		id := strings.TrimPrefix(extractBetween(t, string(body), "<Id>", "</Id>"), "/hostedzone/")
		status, body = doReq(t, http.MethodGet, base+"/2013-04-01/hostedzone", sigV4("route53"), nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "example.test.") {
			t.Fatalf("list response = %s", body)
		}
		status, body = doReq(t, http.MethodDelete, base+"/2013-04-01/hostedzone/"+id, sigV4("route53"), nil)
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("cloudfront", func(t *testing.T) {
		request := `<DistributionConfig><CallerReference>test-1</CallerReference><Comment>edge</Comment><Enabled>true</Enabled></DistributionConfig>`
		status, body := doReq(t, http.MethodPost, base+"/2020-05-31/distribution", sigV4("cloudfront"), []byte(request))
		requireAWSStatus(t, status, http.StatusCreated, body)
		id := extractBetween(t, string(body), "<Id>", "</Id>")
		status, body = doReq(t, http.MethodGet, base+"/2020-05-31/distribution", sigV4("cloudfront"), nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), id) {
			t.Fatalf("list response = %s", body)
		}
		status, body = doReq(t, http.MethodDelete, base+"/2020-05-31/distribution/"+id, sigV4("cloudfront"), nil)
		requireAWSStatus(t, status, http.StatusNoContent, body)
	})

	t.Run("acm", func(t *testing.T) {
		status, body := jsonTarget(t, base+"/", "CertificateManager.RequestCertificate", map[string]any{"DomainName": "api.example.test"})
		requireAWSStatus(t, status, http.StatusOK, body)
		certificateARN := str(JSONMap(t, body)["CertificateArn"])
		status, body = jsonTarget(t, base+"/", "CertificateManager.ListCertificates", map[string]any{})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "api.example.test") {
			t.Fatalf("list response = %s", body)
		}
		status, body = jsonTarget(t, base+"/", "CertificateManager.DeleteCertificate", map[string]any{"CertificateArn": certificateARN})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("autoscaling", func(t *testing.T) {
		status, body := formPost(t, base+"/", map[string]string{"Action": "CreateAutoScalingGroup", "AutoScalingGroupName": "workers", "MinSize": "1", "MaxSize": "3"})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = formPost(t, base+"/", map[string]string{"Action": "DescribeAutoScalingGroups"})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "workers") {
			t.Fatalf("describe response = %s", body)
		}
		status, body = formPost(t, base+"/", map[string]string{"Action": "DeleteAutoScalingGroup", "AutoScalingGroupName": "workers"})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("cloudformation", func(t *testing.T) {
		status, body := formPost(t, base+"/", map[string]string{"Action": "CreateStack", "StackName": "network", "TemplateBody": `{"Resources":{}}`})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = formPost(t, base+"/", map[string]string{"Action": "DescribeStacks", "StackName": "network"})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "CREATE_COMPLETE") {
			t.Fatalf("describe response = %s", body)
		}
		status, body = formPost(t, base+"/", map[string]string{"Action": "DeleteStack", "StackName": "network"})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("dynamodbstreams", func(t *testing.T) {
		create := map[string]any{"TableName": "streamed", "KeySchema": []any{map[string]any{"AttributeName": "id", "KeyType": "HASH"}}, "AttributeDefinitions": []any{map[string]any{"AttributeName": "id", "AttributeType": "S"}}, "BillingMode": "PAY_PER_REQUEST", "StreamSpecification": map[string]any{"StreamEnabled": true, "StreamViewType": "NEW_AND_OLD_IMAGES"}}
		status, body := jsonTarget(t, base+"/", "DynamoDB_20120810.CreateTable", create)
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = jsonTarget(t, base+"/", "DynamoDBStreams_20120810.ListStreams", map[string]any{"TableName": "streamed"})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "streamed/stream/") {
			t.Fatalf("streams response = %s", body)
		}
		status, body = jsonTarget(t, base+"/", "DynamoDB_20120810.DeleteTable", map[string]any{"TableName": "streamed"})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = jsonTarget(t, base+"/", "DynamoDBStreams_20120810.ListStreams", map[string]any{})
		requireAWSStatus(t, status, http.StatusOK, body)
		if strings.Contains(string(body), "streamed/stream/") {
			t.Fatalf("stream remains after table delete: %s", body)
		}
	})

	t.Run("firehose", func(t *testing.T) {
		status, body := jsonTarget(t, base+"/", "Firehose_20150804.CreateDeliveryStream", map[string]any{"DeliveryStreamName": "audit", "ExtendedS3DestinationConfiguration": map[string]any{"BucketARN": "arn:aws:s3:::audit", "RoleARN": "arn:aws:iam::000000000000:role/firehose"}})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = jsonTarget(t, base+"/", "Firehose_20150804.ListDeliveryStreams", map[string]any{})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "audit") {
			t.Fatalf("list response = %s", body)
		}
		status, body = jsonTarget(t, base+"/", "Firehose_20150804.DeleteDeliveryStream", map[string]any{"DeliveryStreamName": "audit"})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("ses", func(t *testing.T) {
		status, body := formPost(t, base+"/", map[string]string{"Action": "VerifyEmailIdentity", "EmailAddress": "dev@example.test"})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = formPost(t, base+"/", map[string]string{"Action": "ListIdentities"})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "dev@example.test") {
			t.Fatalf("list response = %s", body)
		}
		status, body = formPost(t, base+"/", map[string]string{"Action": "DeleteIdentity", "Identity": "dev@example.test"})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("sesv2", func(t *testing.T) {
		status, body := restJSON(t, http.MethodPost, base+"/v2/email/identities", "ses", map[string]any{"EmailIdentity": "mail.example.test"})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = restJSON(t, http.MethodGet, base+"/v2/email/identities", "ses", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "mail.example.test") {
			t.Fatalf("list response = %s", body)
		}
		status, body = restJSON(t, http.MethodDelete, base+"/v2/email/identities/"+url.PathEscape("mail.example.test"), "ses", nil)
		requireAWSStatus(t, status, http.StatusNoContent, body)
	})

	t.Run("kafka", func(t *testing.T) {
		status, body := restJSON(t, http.MethodPost, base+"/v1/clusters", "kafka", map[string]any{"ClusterName": "events", "KafkaVersion": "3.7.x", "NumberOfBrokerNodes": 3})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = restJSON(t, http.MethodGet, base+"/v1/clusters", "kafka", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "events") {
			t.Fatalf("list response = %s", body)
		}
		status, body = restJSON(t, http.MethodDelete, base+"/v1/clusters/events", "kafka", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("glue", func(t *testing.T) {
		status, body := jsonTarget(t, base+"/", "AWSGlue.CreateDatabase", map[string]any{"DatabaseInput": map[string]any{"Name": "analytics"}})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = jsonTarget(t, base+"/", "AWSGlue.GetDatabases", map[string]any{})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "analytics") {
			t.Fatalf("list response = %s", body)
		}
		status, body = jsonTarget(t, base+"/", "AWSGlue.DeleteDatabase", map[string]any{"Name": "analytics"})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("athena", func(t *testing.T) {
		status, body := jsonTarget(t, base+"/", "AmazonAthena.CreateWorkGroup", map[string]any{"Name": "reports"})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = jsonTarget(t, base+"/", "AmazonAthena.ListWorkGroups", map[string]any{})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "reports") {
			t.Fatalf("list response = %s", body)
		}
		status, body = jsonTarget(t, base+"/", "AmazonAthena.DeleteWorkGroup", map[string]any{"WorkGroup": "reports"})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("ebs", func(t *testing.T) {
		status, body := jsonTarget(t, base+"/", "Ebs.StartSnapshot", map[string]any{"VolumeSize": 1})
		requireAWSStatus(t, status, http.StatusOK, body)
		snapshotID := str(JSONMap(t, body)["SnapshotId"])
		status, body = jsonTarget(t, base+"/", "Ebs.CompleteSnapshot", map[string]any{"SnapshotId": snapshotID, "ChangedBlocksCount": 0})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = jsonTarget(t, base+"/", "Ebs.DeleteSnapshot", map[string]any{"SnapshotId": snapshotID})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("efs", func(t *testing.T) {
		status, body := restJSON(t, http.MethodPost, base+"/2015-02-01/file-systems", "elasticfilesystem", map[string]any{"CreationToken": "shared-data", "Encrypted": true})
		requireAWSStatus(t, status, http.StatusCreated, body)
		filesystemID := str(JSONMap(t, body)["FileSystemId"])
		status, body = restJSON(t, http.MethodGet, base+"/2015-02-01/file-systems", "elasticfilesystem", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), filesystemID) {
			t.Fatalf("list response = %s", body)
		}
		status, body = restJSON(t, http.MethodDelete, base+"/2015-02-01/file-systems/"+filesystemID, "elasticfilesystem", nil)
		requireAWSStatus(t, status, http.StatusNoContent, body)
	})

	t.Run("emr", func(t *testing.T) {
		status, body := formPost(t, base+"/", map[string]string{"Action": "RunJobFlow", "Name": "etl", "ReleaseLabel": "emr-7.0.0"})
		requireAWSStatus(t, status, http.StatusOK, body)
		clusterID := extractBetween(t, string(body), "<JobFlowId>", "</JobFlowId>")
		status, body = formPost(t, base+"/", map[string]string{"Action": "ListClusters"})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), clusterID) {
			t.Fatalf("list response = %s", body)
		}
		status, body = formPost(t, base+"/", map[string]string{"Action": "TerminateJobFlows", "JobFlowIds.member.1": clusterID})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("elasticache", func(t *testing.T) {
		status, body := formPost(t, base+"/", map[string]string{"Action": "CreateCacheCluster", "CacheClusterId": "sessions", "Engine": "redis"})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = formPost(t, base+"/", map[string]string{"Action": "DescribeCacheClusters", "CacheClusterId": "sessions"})
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "sessions") {
			t.Fatalf("describe response = %s", body)
		}
		status, body = formPost(t, base+"/", map[string]string{"Action": "DeleteCacheCluster", "CacheClusterId": "sessions"})
		requireAWSStatus(t, status, http.StatusOK, body)
	})

	t.Run("opensearch", func(t *testing.T) {
		status, body := restJSON(t, http.MethodPost, base+"/2021-01-01/opensearch/domain", "es", map[string]any{"DomainName": "search"})
		requireAWSStatus(t, status, http.StatusOK, body)
		status, body = restJSON(t, http.MethodGet, base+"/2021-01-01/opensearch/domain", "es", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
		if !strings.Contains(string(body), "search") {
			t.Fatalf("list response = %s", body)
		}
		status, body = restJSON(t, http.MethodDelete, base+"/2021-01-01/opensearch/domain/search", "es", nil)
		requireAWSStatus(t, status, http.StatusOK, body)
	})
}

func TestExtendedServicesAreRegionIsolated(t *testing.T) {
	server, store := newAWSHarness(t)
	payload, _ := json.Marshal(map[string]any{"DeliveryStreamName": "same-name"})
	for _, region := range []string{"us-east-1", "eu-west-1"} {
		status, body := doReq(t, http.MethodPost, server.URL+"/aws/", map[string]string{
			"Content-Type": "application/x-amz-json-1.1", "X-Amz-Target": "Firehose_20150804.CreateDeliveryStream",
			"X-Nimbus-Region": region,
		}, payload)
		requireAWSStatus(t, status, http.StatusOK, body)
	}
	rows, err := store.ListResources("aws", "firehose")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID == rows[1].ID {
		t.Fatalf("regional resources = %#v", rows)
	}
	for _, row := range rows {
		if row.Name != "same-name" || !strings.Contains(row.ID, "@aws:") {
			t.Fatalf("regional resource identity = %#v", row)
		}
	}
}
