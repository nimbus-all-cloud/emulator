package aws

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func decodeObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode JSON response %q: %v", body, err)
	}
	return out
}

func TestEKSClusterNodegroupAndAddonFlow(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws"

	code, body := doReq(t, http.MethodPost, base+"/clusters", sigV4("eks"), []byte(`{
		"name":"dev-cluster",
		"roleArn":"arn:aws:iam::000000000000:role/eks-control-plane",
		"resourcesVpcConfig":{"subnetIds":["subnet-a","subnet-b"]}
	}`))
	if code != http.StatusOK || !strings.Contains(string(body), `"status":"ACTIVE"`) {
		t.Fatalf("CreateCluster: %d %s", code, body)
	}

	code, body = doReq(t, http.MethodPost, base+"/clusters/dev-cluster/node-groups", sigV4("eks"), []byte(`{
		"nodegroupName":"workers",
		"subnets":["subnet-a"],
		"nodeRole":"arn:aws:iam::000000000000:role/eks-workers"
	}`))
	if code != http.StatusOK || !strings.Contains(string(body), `"nodegroupName":"workers"`) {
		t.Fatalf("CreateNodegroup: %d %s", code, body)
	}

	code, body = doReq(t, http.MethodPost, base+"/clusters/dev-cluster/addons", sigV4("eks"), []byte(`{
		"addonName":"vpc-cni","addonVersion":"v1.19.0-eksbuild.1"
	}`))
	if code != http.StatusOK || !strings.Contains(string(body), `"addonName":"vpc-cni"`) {
		t.Fatalf("CreateAddon: %d %s", code, body)
	}

	code, body = doReq(t, http.MethodGet, base+"/clusters", sigV4("eks"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "dev-cluster") {
		t.Fatalf("ListClusters: %d %s", code, body)
	}
	code, body = doReq(t, http.MethodGet, base+"/clusters/dev-cluster/node-groups", sigV4("eks"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "workers") {
		t.Fatalf("ListNodegroups: %d %s", code, body)
	}
	code, body = doReq(t, http.MethodGet, base+"/clusters/dev-cluster/addons/vpc-cni", sigV4("eks"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "v1.19.0-eksbuild.1") {
		t.Fatalf("DescribeAddon: %d %s", code, body)
	}

	resources, err := store.ListResources("aws", "eks")
	if err != nil || len(resources) != 3 {
		t.Fatalf("EKS resource registry: %+v, err=%v", resources, err)
	}

	code, body = doReq(t, http.MethodDelete, base+"/clusters/dev-cluster", sigV4("eks"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"status":"DELETING"`) {
		t.Fatalf("DeleteCluster: %d %s", code, body)
	}
	resources, _ = store.ListResources("aws", "eks")
	if len(resources) != 0 {
		t.Fatalf("EKS registry after cascading delete: %+v", resources)
	}
}

func TestECSControlPlaneFlow(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		t.Helper()
		return jsonTarget(t, base, "AmazonEC2ContainerServiceV20141113."+operation, payload)
	}

	code, body := target("CreateCluster", map[string]any{"clusterName": "dev-cluster"})
	if code != http.StatusOK || !strings.Contains(string(body), `"clusterName":"dev-cluster"`) {
		t.Fatalf("CreateCluster: %d %s", code, body)
	}

	code, body = target("RegisterTaskDefinition", map[string]any{
		"family": "web",
		"containerDefinitions": []any{map[string]any{
			"name": "web", "image": "nginx:alpine", "essential": true,
		}},
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"family":"web"`) {
		t.Fatalf("RegisterTaskDefinition: %d %s", code, body)
	}
	taskDefinition := decodeObject(t, body)["taskDefinition"].(map[string]any)
	taskDefinitionARN := fmt.Sprint(taskDefinition["taskDefinitionArn"])

	code, body = target("CreateService", map[string]any{
		"cluster": "dev-cluster", "serviceName": "web-service",
		"taskDefinition": taskDefinitionARN, "desiredCount": 2,
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"runningCount":2`) {
		t.Fatalf("CreateService: %d %s", code, body)
	}

	code, body = target("RunTask", map[string]any{
		"cluster": "dev-cluster", "taskDefinition": taskDefinitionARN, "count": 1,
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"lastStatus":"RUNNING"`) ||
		!strings.Contains(string(body), `"simulated":true`) {
		t.Fatalf("RunTask: %d %s", code, body)
	}
	tasks := decodeObject(t, body)["tasks"].([]any)
	taskARN := fmt.Sprint(tasks[0].(map[string]any)["taskArn"])

	code, body = target("DescribeTasks", map[string]any{"cluster": "dev-cluster", "tasks": []string{taskARN}})
	if code != http.StatusOK || !strings.Contains(string(body), taskARN) {
		t.Fatalf("DescribeTasks: %d %s", code, body)
	}
	code, body = target("DescribeClusters", map[string]any{"clusters": []string{"dev-cluster"}})
	if code != http.StatusOK || !strings.Contains(string(body), `"activeServicesCount":1`) ||
		!strings.Contains(string(body), `"runningTasksCount":1`) {
		t.Fatalf("DescribeClusters: %d %s", code, body)
	}

	resources, err := store.ListResources("aws", "ecs")
	if err != nil || len(resources) != 4 {
		t.Fatalf("ECS resource registry: %+v, err=%v", resources, err)
	}
	wantTypes := map[string]bool{"cluster": false, "task_definition": false, "service": false, "task": false}
	for _, resource := range resources {
		wantTypes[resource.Type] = true
	}
	for resourceType, found := range wantTypes {
		if !found {
			t.Errorf("ECS registry is missing %s: %+v", resourceType, resources)
		}
	}
}

func TestWAFv2LockingAssociationsAndResourceFamilies(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws/"
	target := func(operation string, payload any) (int, []byte) {
		t.Helper()
		return jsonTarget(t, base, "AWSWAF_20190729."+operation, payload)
	}

	code, body := target("CreateWebACL", map[string]any{
		"Name": "edge-acl", "Scope": "REGIONAL",
		"DefaultAction": map[string]any{"Allow": map[string]any{}},
		"Rules":         []any{},
		"VisibilityConfig": map[string]any{
			"CloudWatchMetricsEnabled": false, "MetricName": "edge-acl", "SampledRequestsEnabled": false,
		},
	})
	if code != http.StatusOK {
		t.Fatalf("CreateWebACL: %d %s", code, body)
	}
	created := decodeObject(t, body)
	summary, ok := created["Summary"].(map[string]any)
	if !ok {
		t.Fatalf("CreateWebACL did not return AWS Summary: %s", body)
	}
	id, aclARN, lock := fmt.Sprint(summary["Id"]), fmt.Sprint(summary["ARN"]), fmt.Sprint(summary["LockToken"])

	code, body = target("GetWebACL", map[string]any{"Name": "edge-acl", "Id": id, "Scope": "REGIONAL"})
	if code != http.StatusOK || !strings.Contains(string(body), aclARN) {
		t.Fatalf("GetWebACL: %d %s", code, body)
	}

	update := map[string]any{
		"Name": "edge-acl", "Id": id, "Scope": "REGIONAL",
		"DefaultAction": map[string]any{"Block": map[string]any{}}, "Rules": []any{},
		"VisibilityConfig": map[string]any{
			"CloudWatchMetricsEnabled": false, "MetricName": "edge-acl", "SampledRequestsEnabled": false,
		},
	}
	update["LockToken"] = "stale-token"
	code, body = target("UpdateWebACL", update)
	if code != http.StatusBadRequest || !strings.Contains(string(body), "WAFOptimisticLockException") {
		t.Fatalf("UpdateWebACL stale token: %d %s", code, body)
	}
	update["LockToken"] = lock
	code, body = target("UpdateWebACL", update)
	if code != http.StatusOK {
		t.Fatalf("UpdateWebACL: %d %s", code, body)
	}
	nextLock := fmt.Sprint(decodeObject(t, body)["NextLockToken"])
	if nextLock == "" || nextLock == lock {
		t.Fatalf("UpdateWebACL did not rotate lock token: %s", body)
	}

	resourceARN := "arn:aws:elasticloadbalancing:us-east-1:000000000000:loadbalancer/app/demo/1234"
	code, body = target("AssociateWebACL", map[string]any{"WebACLArn": aclARN, "ResourceArn": resourceARN})
	if code != http.StatusOK {
		t.Fatalf("AssociateWebACL: %d %s", code, body)
	}
	code, body = target("GetWebACLForResource", map[string]any{"ResourceArn": resourceARN})
	if code != http.StatusOK || !strings.Contains(string(body), aclARN) {
		t.Fatalf("GetWebACLForResource: %d %s", code, body)
	}

	code, body = target("CreateIPSet", map[string]any{
		"Name": "office", "Scope": "REGIONAL", "IPAddressVersion": "IPV4", "Addresses": []string{"192.0.2.0/24"},
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"Summary"`) {
		t.Fatalf("CreateIPSet: %d %s", code, body)
	}
	code, body = target("CreateRuleGroup", map[string]any{
		"Name": "common-rules", "Scope": "REGIONAL", "Capacity": 10, "Rules": []any{},
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"Summary"`) {
		t.Fatalf("CreateRuleGroup: %d %s", code, body)
	}

	resources, err := store.ListResources("aws", "wafv2")
	if err != nil || len(resources) != 4 {
		t.Fatalf("WAFv2 resource registry: %+v, err=%v", resources, err)
	}

	code, body = target("DisassociateWebACL", map[string]any{"ResourceArn": resourceARN})
	if code != http.StatusOK {
		t.Fatalf("DisassociateWebACL: %d %s", code, body)
	}
	code, body = target("DeleteWebACL", map[string]any{
		"Name": "edge-acl", "Id": id, "Scope": "REGIONAL", "LockToken": nextLock,
	})
	if code != http.StatusOK {
		t.Fatalf("DeleteWebACL: %d %s", code, body)
	}
}

func TestAWSExpandedServiceRegistry(t *testing.T) {
	services := Services(gateway.Deps{})
	names := make(map[string]bool, len(services))
	for _, service := range services {
		names[service.Name()] = true
	}
	for _, name := range []string{"ecs", "eks", "wafv2", "ecr", "kms", "ssm", "events", "kinesis", "cloudwatch", "stepfunctions"} {
		if !names[name] {
			t.Errorf("AWS service registry is missing %s", name)
		}
	}
	if len(services) != 63 {
		t.Errorf("AWS service count = %d, want 63", len(services))
	}
}
