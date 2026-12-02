package aws

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func decodeP1Object(t *testing.T, body []byte) map[string]any {
	t.Helper()
	value := map[string]any{}
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode JSON %q: %v", body, err)
	}
	return value
}

func TestECRNativeLifecycle(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		return jsonTarget(t, base, "AmazonEC2ContainerRegistry_V20150921."+operation, payload)
	}
	code, body := target("CreateRepository", map[string]any{"repositoryName": "images"})
	if code != http.StatusOK || !strings.Contains(string(body), `"repositoryName":"images"`) {
		t.Fatalf("CreateRepository: %d %s", code, body)
	}
	code, body = target("PutImage", map[string]any{"repositoryName": "images", "imageManifest": `{}`, "imageTag": "latest"})
	if code != http.StatusOK || !strings.Contains(string(body), `"imageDigest":"sha256:`) {
		t.Fatalf("PutImage: %d %s", code, body)
	}
	code, body = target("DescribeImages", map[string]any{"repositoryName": "images"})
	if code != http.StatusOK || !strings.Contains(string(body), `"latest"`) {
		t.Fatalf("DescribeImages: %d %s", code, body)
	}
	resources, _ := store.ListResources("aws", "ecr")
	if len(resources) != 1 || resources[0].Type != "repository" {
		t.Fatalf("registry: %+v", resources)
	}
	code, _ = target("DeleteRepository", map[string]any{"repositoryName": "images", "force": true})
	if code != http.StatusOK {
		t.Fatalf("DeleteRepository: %d", code)
	}
}

func TestKMSNativeCryptoLifecycle(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		return jsonTarget(t, base, "TrentService."+operation, payload)
	}
	code, body := target("CreateKey", map[string]any{"Description": "test key"})
	created := decodeP1Object(t, body)
	metadata, _ := created["KeyMetadata"].(map[string]any)
	keyID := str(metadata["KeyId"])
	if code != http.StatusOK || keyID == "" {
		t.Fatalf("CreateKey: %d %s", code, body)
	}
	code, _ = target("CreateAlias", map[string]any{"AliasName": "alias/test", "TargetKeyId": keyID})
	if code != http.StatusOK {
		t.Fatalf("CreateAlias: %d", code)
	}
	plaintext := base64.StdEncoding.EncodeToString([]byte("nimbus-secret"))
	code, body = target("Encrypt", map[string]any{"KeyId": "alias/test", "Plaintext": plaintext})
	ciphertext := str(decodeP1Object(t, body)["CiphertextBlob"])
	if code != http.StatusOK || ciphertext == "" || strings.Contains(ciphertext, "nimbus-secret") {
		t.Fatalf("Encrypt: %d %s", code, body)
	}
	code, body = target("Decrypt", map[string]any{"CiphertextBlob": ciphertext})
	if code != http.StatusOK || str(decodeP1Object(t, body)["Plaintext"]) != plaintext {
		t.Fatalf("Decrypt: %d %s", code, body)
	}
	resources, _ := store.ListResources("aws", "kms")
	if len(resources) != 2 {
		t.Fatalf("registry: %+v", resources)
	}
	for _, resource := range resources {
		if strings.Contains(resource.Attributes, plaintext) {
			t.Fatalf("registry leaked key plaintext: %+v", resource)
		}
	}
	code, _ = target("ScheduleKeyDeletion", map[string]any{"KeyId": keyID, "PendingWindowInDays": 7})
	if code != http.StatusOK {
		t.Fatalf("ScheduleKeyDeletion: %d", code)
	}
}

func TestSSMNativeLifecycle(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		return jsonTarget(t, base, "AmazonSSM."+operation, payload)
	}
	code, body := target("PutParameter", map[string]any{"Name": "/app/key", "Value": "secret", "Type": "SecureString"})
	if code != http.StatusOK || !strings.Contains(string(body), `"Version":1`) {
		t.Fatalf("PutParameter: %d %s", code, body)
	}
	code, body = target("GetParameter", map[string]any{"Name": "/app/key", "WithDecryption": true})
	if code != http.StatusOK || !strings.Contains(string(body), `"Value":"secret"`) {
		t.Fatalf("GetParameter: %d %s", code, body)
	}
	resources, _ := store.ListResources("aws", "ssm")
	if len(resources) != 1 || strings.Contains(resources[0].Attributes, "secret") {
		t.Fatalf("registry/value leak: %+v", resources)
	}
	code, _ = target("DeleteParameter", map[string]any{"Name": "/app/key"})
	if code != http.StatusOK {
		t.Fatalf("DeleteParameter: %d", code)
	}
}

func TestEventBridgeNativeLifecycle(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		return jsonTarget(t, base, "AWSEvents."+operation, payload)
	}
	code, body := target("PutRule", map[string]any{"Name": "orders", "EventPattern": `{\"source\":[\"shop\"]}`})
	if code != http.StatusOK || !strings.Contains(string(body), `rule/orders`) {
		t.Fatalf("PutRule: %d %s", code, body)
	}
	code, body = target("PutTargets", map[string]any{"Rule": "orders", "Targets": []any{map[string]any{"Id": "sink", "Arn": "arn:aws:sqs:us-east-1:000000000000:sink"}}})
	if code != http.StatusOK || !strings.Contains(string(body), `"FailedEntryCount":0`) {
		t.Fatalf("PutTargets: %d %s", code, body)
	}
	code, body = target("PutEvents", map[string]any{"Entries": []any{map[string]any{"Source": "shop", "DetailType": "Order", "Detail": `{}`}}})
	if code != http.StatusOK || !strings.Contains(string(body), `"EventId"`) {
		t.Fatalf("PutEvents: %d %s", code, body)
	}
	resources, _ := store.ListResources("aws", "events")
	if len(resources) != 1 || resources[0].Type != "rule" {
		t.Fatalf("registry: %+v", resources)
	}
	code, _ = target("DeleteRule", map[string]any{"Name": "orders"})
	if code != http.StatusOK {
		t.Fatalf("DeleteRule: %d", code)
	}
}

func TestKinesisNativeLifecycle(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		return jsonTarget(t, base, "Kinesis_20131202."+operation, payload)
	}
	code, _ := target("CreateStream", map[string]any{"StreamName": "events", "ShardCount": 1})
	if code != http.StatusOK {
		t.Fatalf("CreateStream: %d", code)
	}
	data := base64.StdEncoding.EncodeToString([]byte("hello"))
	code, body := target("PutRecord", map[string]any{"StreamName": "events", "PartitionKey": "p1", "Data": data})
	if code != http.StatusOK || !strings.Contains(string(body), `"SequenceNumber":"1"`) {
		t.Fatalf("PutRecord: %d %s", code, body)
	}
	_, body = target("GetShardIterator", map[string]any{"StreamName": "events", "ShardId": "shardId-000000000000", "ShardIteratorType": "TRIM_HORIZON"})
	iterator := str(decodeP1Object(t, body)["ShardIterator"])
	code, body = target("GetRecords", map[string]any{"ShardIterator": iterator})
	if code != http.StatusOK || !strings.Contains(string(body), data) {
		t.Fatalf("GetRecords: %d %s", code, body)
	}
	resources, _ := store.ListResources("aws", "kinesis")
	if len(resources) != 1 {
		t.Fatalf("registry: %+v", resources)
	}
	code, _ = target("DeleteStream", map[string]any{"StreamName": "events"})
	if code != http.StatusOK {
		t.Fatalf("DeleteStream: %d", code)
	}
}

func TestCloudWatchQueryLifecycle(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	code, body := formPost(t, base, map[string]string{
		"Action": "PutMetricData", "Namespace": "Nimbus/Test",
		"MetricData.member.1.MetricName": "Requests", "MetricData.member.1.Value": "7", "MetricData.member.1.Unit": "Count",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "PutMetricDataResponse") {
		t.Fatalf("PutMetricData: %d %s", code, body)
	}
	code, body = formPost(t, base, map[string]string{"Action": "ListMetrics", "Namespace": "Nimbus/Test"})
	if code != http.StatusOK || !strings.Contains(string(body), "Requests") {
		t.Fatalf("ListMetrics: %d %s", code, body)
	}
	code, body = formPost(t, base, map[string]string{
		"Action": "GetMetricStatistics", "Namespace": "Nimbus/Test", "MetricName": "Requests",
		"Statistics.member.1": "Average", "StartTime": "2000-01-01T00:00:00Z", "EndTime": "2100-01-01T00:00:00Z", "Period": "60",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "<Average>7</Average>") {
		t.Fatalf("GetMetricStatistics: %d %s", code, body)
	}
	resources, _ := store.ListResources("aws", "cloudwatch")
	if len(resources) != 1 || resources[0].Name != "Nimbus/Test/Requests" {
		t.Fatalf("registry: %+v", resources)
	}
}

func TestStepFunctionsNativeLifecycle(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		return jsonTarget(t, base, "AWSStepFunctions."+operation, payload)
	}
	code, body := target("CreateStateMachine", map[string]any{"name": "workflow", "definition": `{\"StartAt\":\"Done\",\"States\":{\"Done\":{\"Type\":\"Succeed\"}}}`, "roleArn": "arn:aws:iam::000000000000:role/sfn"})
	machineARN := str(decodeP1Object(t, body)["stateMachineArn"])
	if code != http.StatusOK || machineARN == "" {
		t.Fatalf("CreateStateMachine: %d %s", code, body)
	}
	code, body = target("StartExecution", map[string]any{"stateMachineArn": machineARN, "name": "run-1", "input": `{\"ok\":true}`})
	executionARN := str(decodeP1Object(t, body)["executionArn"])
	if code != http.StatusOK || executionARN == "" {
		t.Fatalf("StartExecution: %d %s", code, body)
	}
	code, body = target("DescribeExecution", map[string]any{"executionArn": executionARN})
	if code != http.StatusOK || !strings.Contains(string(body), `"status":"SUCCEEDED"`) {
		t.Fatalf("DescribeExecution: %d %s", code, body)
	}
	code, body = target("GetExecutionHistory", map[string]any{"executionArn": executionARN})
	if code != http.StatusOK || !strings.Contains(string(body), "ExecutionSucceeded") {
		t.Fatalf("GetExecutionHistory: %d %s", code, body)
	}
	resources, _ := store.ListResources("aws", "stepfunctions")
	if len(resources) != 2 {
		t.Fatalf("registry: %+v", resources)
	}
	code, _ = target("DeleteStateMachine", map[string]any{"stateMachineArn": machineARN})
	if code != http.StatusOK {
		t.Fatalf("DeleteStateMachine: %d", code)
	}
}

func TestCloudWatchSigningAlias(t *testing.T) {
	srv, _ := newAWSHarness(t)
	values := url.Values{
		"Action":                         {"PutMetricData"},
		"Namespace":                      {"Nimbus/Alias"},
		"MetricData.member.1.MetricName": {"Count"},
		"MetricData.member.1.Value":      {"1"},
		"MetricData.member.1.Unit":       {"Count"},
	}
	code, body := doReq(t, http.MethodPost, srv.URL+"/aws/", map[string]string{
		"Content-Type": "application/x-www-form-urlencoded", "Authorization": sigV4("monitoring")["Authorization"],
	}, []byte(values.Encode()))
	if code != http.StatusOK || !strings.Contains(string(body), "PutMetricDataResponse") {
		t.Fatalf("monitoring SigV4 alias: %d %s", code, body)
	}
}
