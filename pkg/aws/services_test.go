package aws

// Smoke coverage for the remaining services: Lambda, IAM/STS, EC2, RDS,
// Secrets Manager, CloudWatch Logs — create/list/get/delete happy paths and
// error shapes.

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

func TestLambdaSimulatedInvoke(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws"

	// CreateFunction with a zip placeholder.
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	f, _ := zw.Create("handler.py")
	f.Write([]byte("def handler(event, context):\n    return {'ok': True}\n"))
	zw.Close()

	code, body := doReq(t, http.MethodPost, base+"/2015-03-31/functions", sigV4("lambda"),
		[]byte(`{"FunctionName":"fn1","Runtime":"python3.12","Handler":"handler.handler","Role":"arn:aws:iam::000000000000:role/x","Code":{"ZipFile":"`+
			base64.StdEncoding.EncodeToString(zbuf.Bytes())+`"}}`))
	if code != http.StatusCreated || !strings.Contains(string(body), `"FunctionArn"`) {
		t.Fatalf("CreateFunction: %d %s", code, body)
	}
	res, _ := store.ListResources("aws", "lambda")
	if len(res) != 1 || res[0].Type != "function" {
		t.Fatalf("registry: %+v", res)
	}

	// ListFunctions / GetFunction.
	code, body = doReq(t, http.MethodGet, base+"/2015-03-31/functions", sigV4("lambda"), nil)
	if !strings.Contains(string(body), "fn1") {
		t.Fatalf("ListFunctions: %d %s", code, body)
	}
	code, body = doReq(t, http.MethodGet, base+"/2015-03-31/functions/fn1", sigV4("lambda"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "Configuration") {
		t.Fatalf("GetFunction: %d %s", code, body)
	}

	// Invoke — python3 may or may not exist in the sandbox; either local or
	// simulated must yield HTTP 200 with a JSON payload.
	code, body = doReq(t, http.MethodPost, base+"/2015-03-31/functions/fn1/invocations", sigV4("lambda"),
		[]byte(`{"k":"v"}`))
	if code != http.StatusOK {
		t.Fatalf("Invoke: %d %s", code, body)
	}
	var n int
	store.DB().QueryRow(`SELECT COUNT(*) FROM aws_lambda_invocations WHERE function_name = 'fn1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("invocation log row missing")
	}

	// DeleteFunction.
	code, _ = doReq(t, http.MethodDelete, base+"/2015-03-31/functions/fn1", sigV4("lambda"), nil)
	if code != http.StatusNoContent {
		t.Fatalf("DeleteFunction: %d", code)
	}
}

func TestIAMAndSTS(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	code, body := formPost(t, base, map[string]string{"Action": "CreateUser", "UserName": "alice"})
	if code != http.StatusOK || !strings.Contains(string(body), "<Arn>arn:aws:iam::000000000000:user/alice</Arn>") {
		t.Fatalf("CreateUser: %d %s", code, body)
	}
	code, body = formPost(t, base, map[string]string{"Action": "CreateRole", "RoleName": "deploy",
		"AssumeRolePolicyDocument": `{"Version":"2012-10-17"}`})
	if code != http.StatusOK || !strings.Contains(string(body), "deploy") {
		t.Fatalf("CreateRole: %d %s", code, body)
	}
	code, _ = formPost(t, base, map[string]string{
		"Action": "PutRolePolicy", "RoleName": "deploy", "PolicyName": "p1", "PolicyDocument": `{}`,
	})
	if code != http.StatusOK {
		t.Fatalf("PutRolePolicy: %d", code)
	}
	code, _ = formPost(t, base, map[string]string{
		"Action": "AttachRolePolicy", "RoleName": "deploy", "PolicyArn": "arn:aws:iam::aws:policy/ReadOnlyAccess",
	})
	if code != http.StatusOK {
		t.Fatalf("AttachRolePolicy: %d", code)
	}
	code, body = formPost(t, base, map[string]string{"Action": "ListUsers"})
	if !strings.Contains(string(body), "alice") {
		t.Fatalf("ListUsers: %s", body)
	}
	res, _ := store.ListResources("aws", "iam")
	if len(res) != 2 {
		t.Fatalf("registry: %+v", res)
	}

	// STS AssumeRole → temp creds XML.
	code, body = formPost(t, base, map[string]string{
		"Action": "AssumeRole", "RoleArn": "arn:aws:iam::000000000000:role/deploy", "RoleSessionName": "s1",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "<AccessKeyId>ASIA") ||
		!strings.Contains(string(body), "<SessionToken>") {
		t.Fatalf("AssumeRole: %d %s", code, body)
	}
	code, body = formPost(t, base, map[string]string{"Action": "GetCallerIdentity"})
	if !strings.Contains(string(body), "<Account>000000000000</Account>") {
		t.Fatalf("GetCallerIdentity: %s", body)
	}

	code, _ = formPost(t, base, map[string]string{"Action": "DeleteUser", "UserName": "alice"})
	if code != http.StatusOK {
		t.Fatalf("DeleteUser: %d", code)
	}
}

func TestEC2Flow(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	code, body := formPost(t, base, map[string]string{"Action": "CreateVpc", "CidrBlock": "10.0.0.0/16"})
	if code != http.StatusOK || !strings.Contains(string(body), "vpc-") {
		t.Fatalf("CreateVpc: %d %s", code, body)
	}
	vpcID := between(string(body), "<vpcId>", "</vpcId>")

	code, body = formPost(t, base, map[string]string{
		"Action": "CreateSubnet", "VpcId": vpcID, "CidrBlock": "10.0.1.0/24",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "subnet-") {
		t.Fatalf("CreateSubnet: %d %s", code, body)
	}
	subnetID := between(string(body), "<subnetId>", "</subnetId>")

	code, body = formPost(t, base, map[string]string{
		"Action": "CreateSecurityGroup", "GroupName": "web", "GroupDescription": "web sg", "VpcId": vpcID,
	})
	if code != http.StatusOK {
		t.Fatalf("CreateSecurityGroup: %d %s", code, body)
	}
	code, _ = formPost(t, base, map[string]string{
		"Action": "AuthorizeSecurityGroupIngress", "GroupName": "web",
		"IpPermissions.1.IpProtocol": "tcp", "IpPermissions.1.FromPort": "443",
		"IpPermissions.1.ToPort": "443", "IpPermissions.1.IpRanges.1.CidrIp": "0.0.0.0/0",
	})
	if code != http.StatusOK {
		t.Fatalf("AuthorizeSecurityGroupIngress: %d", code)
	}
	code, body = formPost(t, base, map[string]string{"Action": "DescribeSecurityGroups"})
	if !strings.Contains(string(body), "<fromPort>443</fromPort>") {
		t.Fatalf("DescribeSecurityGroups: %s", body)
	}

	code, body = formPost(t, base, map[string]string{
		"Action": "RunInstances", "ImageId": "ami-12345", "InstanceType": "t3.micro",
		"MinCount": "1", "MaxCount": "1", "SubnetId": subnetID,
	})
	if code != http.StatusOK || !strings.Contains(string(body), "<instanceId>i-") {
		t.Fatalf("RunInstances: %d %s", code, body)
	}
	instID := between(string(body), "<instanceId>", "</instanceId>")
	code, body = formPost(t, base, map[string]string{"Action": "DescribeInstances"})
	if !strings.Contains(string(body), instID) || !strings.Contains(string(body), "running") {
		t.Fatalf("DescribeInstances: %s", body)
	}
	res, _ := store.ListResources("aws", "ec2")
	if len(res) != 4 { // vpc + subnet + sg + instance
		t.Fatalf("registry: %+v", res)
	}

	code, body = formPost(t, base, map[string]string{"Action": "TerminateInstances", "InstanceId.1": instID})
	if !strings.Contains(string(body), "shutting-down") {
		t.Fatalf("TerminateInstances: %d %s", code, body)
	}
	code, _ = formPost(t, base, map[string]string{"Action": "DeleteSubnet", "SubnetId": subnetID})
	code, _ = formPost(t, base, map[string]string{"Action": "DeleteVpc", "VpcId": vpcID})
	code, _ = formPost(t, base, map[string]string{"Action": "DeleteSecurityGroup", "GroupName": "web"})
	res, _ = store.ListResources("aws", "ec2")
	if len(res) != 0 {
		t.Fatalf("registry after cleanup: %+v", res)
	}
}

func TestRDSSimulated(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	code, body := formPost(t, base, map[string]string{
		"Action": "CreateDBInstance", "DBInstanceIdentifier": "db1", "Engine": "postgres",
		"DBInstanceClass": "db.t3.micro", "MasterUsername": "pg",
	})
	if code != http.StatusOK || !strings.Contains(string(body), "<DBInstanceStatus>available</DBInstanceStatus>") ||
		!strings.Contains(string(body), "<Port>") {
		t.Fatalf("CreateDBInstance: %d %s", code, body)
	}
	res, _ := store.ListResources("aws", "rds")
	if len(res) != 1 || !strings.Contains(res[0].Attributes, `"simulated":true`) {
		t.Fatalf("registry/simulated flag: %+v", res)
	}
	code, body = formPost(t, base, map[string]string{"Action": "DescribeDBInstances"})
	if !strings.Contains(string(body), "db1") {
		t.Fatalf("DescribeDBInstances: %s", body)
	}
	code, _ = formPost(t, base, map[string]string{"Action": "DeleteDBInstance", "DBInstanceIdentifier": "db1"})
	if code != http.StatusOK {
		t.Fatalf("DeleteDBInstance: %d", code)
	}
	res, _ = store.ListResources("aws", "rds")
	if len(res) != 0 {
		t.Fatalf("registry after delete: %+v", res)
	}
}

func TestSecretsManagerFlow(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	code, body := jsonTarget(t, base, "secretsmanager.CreateSecret", map[string]any{
		"Name": "api-key", "SecretString": "s3cr3t", "Description": "test",
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"ARN"`) {
		t.Fatalf("CreateSecret: %d %s", code, body)
	}
	res, _ := store.ListResources("aws", "secretsmanager")
	if len(res) != 1 || res[0].Type != "secret" {
		t.Fatalf("registry: %+v", res)
	}

	code, body = jsonTarget(t, base, "secretsmanager.GetSecretValue", map[string]any{"SecretId": "api-key"})
	if !strings.Contains(string(body), `"SecretString":"s3cr3t"`) {
		t.Fatalf("GetSecretValue: %d %s", code, body)
	}

	// Rotate: PutSecretValue → new current version.
	code, body = jsonTarget(t, base, "secretsmanager.PutSecretValue", map[string]any{
		"SecretId": "api-key", "SecretString": "rotated",
	})
	if code != http.StatusOK {
		t.Fatalf("PutSecretValue: %d %s", code, body)
	}
	code, body = jsonTarget(t, base, "secretsmanager.GetSecretValue", map[string]any{"SecretId": "api-key"})
	if !strings.Contains(string(body), "rotated") {
		t.Fatalf("GetSecretValue after rotate: %s", body)
	}

	code, body = jsonTarget(t, base, "secretsmanager.ListSecrets", map[string]any{})
	if !strings.Contains(string(body), "api-key") {
		t.Fatalf("ListSecrets: %s", body)
	}
	code, _ = jsonTarget(t, base, "secretsmanager.DeleteSecret", map[string]any{
		"SecretId": "api-key", "ForceDeleteWithoutRecovery": true,
	})
	if code != http.StatusOK {
		t.Fatalf("DeleteSecret: %d", code)
	}
	code, body = jsonTarget(t, base, "secretsmanager.GetSecretValue", map[string]any{"SecretId": "api-key"})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "ResourceNotFoundException") {
		t.Fatalf("deleted secret readable: %d %s", code, body)
	}
}

func TestCloudWatchLogsFlow(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"

	code, body := jsonTarget(t, base, "logs_20140328.CreateLogGroup", map[string]any{"logGroupName": "/app/web"})
	if code != http.StatusOK {
		t.Fatalf("CreateLogGroup: %d %s", code, body)
	}
	res, _ := store.ListResources("aws", "logs")
	if len(res) != 1 || res[0].Type != "log_group" {
		t.Fatalf("registry: %+v", res)
	}
	code, _ = jsonTarget(t, base, "logs_20140328.CreateLogStream", map[string]any{
		"logGroupName": "/app/web", "logStreamName": "s1",
	})
	if code != http.StatusOK {
		t.Fatalf("CreateLogStream: %d", code)
	}
	code, body = jsonTarget(t, base, "logs_20140328.PutLogEvents", map[string]any{
		"logGroupName": "/app/web", "logStreamName": "s1",
		"logEvents": []any{
			map[string]any{"timestamp": 1000, "message": "INFO started"},
			map[string]any{"timestamp": 2000, "message": "ERROR boom"},
		},
	})
	if code != http.StatusOK || !strings.Contains(string(body), "nextSequenceToken") {
		t.Fatalf("PutLogEvents: %d %s", code, body)
	}
	code, body = jsonTarget(t, base, "logs_20140328.GetLogEvents", map[string]any{
		"logGroupName": "/app/web", "logStreamName": "s1", "startFromHead": true,
	})
	if !strings.Contains(string(body), "INFO started") || !strings.Contains(string(body), "ERROR boom") {
		t.Fatalf("GetLogEvents: %s", body)
	}
	// Substring filter matches only the ERROR line.
	code, body = jsonTarget(t, base, "logs_20140328.FilterLogEvents", map[string]any{
		"logGroupName": "/app/web", "filterPattern": "ERROR",
	})
	if strings.Contains(string(body), "INFO started") || !strings.Contains(string(body), "ERROR boom") {
		t.Fatalf("FilterLogEvents: %s", body)
	}
	code, body = jsonTarget(t, base, "logs_20140328.DescribeLogGroups", map[string]any{})
	if !strings.Contains(string(body), "/app/web") {
		t.Fatalf("DescribeLogGroups: %s", body)
	}
	code, _ = jsonTarget(t, base, "logs_20140328.DeleteLogGroup", map[string]any{"logGroupName": "/app/web"})
	if code != http.StatusOK {
		t.Fatalf("DeleteLogGroup: %d", code)
	}
	res, _ = store.ListResources("aws", "logs")
	if len(res) != 0 {
		t.Fatalf("registry after delete: %+v", res)
	}
}
