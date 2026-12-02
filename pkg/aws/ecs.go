package aws

// ECS emulates the AWS JSON control plane for clusters, task definitions,
// services, and tasks. Task execution is deterministic and simulated; the
// returned resources use the same lifecycle/status shapes as ECS so SDK and
// Terraform control-plane workflows can converge without a container agent.

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

type ecsService struct{ svc }

func newECS(d gateway.Deps) gateway.Service { return &ecsService{svc{deps: d}} }

func (s *ecsService) Provider() string { return "aws" }
func (s *ecsService) Name() string     { return "ecs" }
func (s *ecsService) Migrations() []db.Migration {
	return nil
}

func (s *ecsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("POST /", s.serve)
}

func (s *ecsService) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "invalid JSON body: "+err.Error())
		return
	}
	switch targetOp(r) {
	case "CreateCluster":
		s.createCluster(r.Context(), w, body)
	case "DeleteCluster":
		s.deleteCluster(r.Context(), w, body)
	case "DescribeClusters":
		s.describeClusters(r.Context(), w, body)
	case "ListClusters":
		s.listClusters(r.Context(), w)
	case "UpdateCluster", "UpdateClusterSettings", "PutClusterCapacityProviders":
		s.updateCluster(r.Context(), w, body)
	case "RegisterTaskDefinition":
		s.registerTaskDefinition(r.Context(), w, body)
	case "DeregisterTaskDefinition":
		s.deregisterTaskDefinition(r.Context(), w, body)
	case "DescribeTaskDefinition":
		s.describeTaskDefinition(r.Context(), w, body)
	case "ListTaskDefinitions":
		s.listTaskDefinitions(r.Context(), w, body)
	case "ListTaskDefinitionFamilies":
		s.listTaskDefinitionFamilies(r.Context(), w, body)
	case "CreateService":
		s.createService(r.Context(), w, body)
	case "UpdateService":
		s.updateService(r.Context(), w, body)
	case "DeleteService":
		s.deleteService(r.Context(), w, body)
	case "DescribeServices":
		s.describeServices(r.Context(), w, body)
	case "ListServices", "ListServicesByNamespace":
		s.listServices(r.Context(), w, body)
	case "RunTask":
		s.runTask(r.Context(), w, body)
	case "StopTask":
		s.stopTask(r.Context(), w, body)
	case "DescribeTasks":
		s.describeTasks(r.Context(), w, body)
	case "ListTasks":
		s.listTasks(r.Context(), w, body)
	case "TagResource", "UntagResource":
		s.tagResource(r.Context(), w, body, targetOp(r) == "TagResource")
	case "ListTagsForResource":
		s.listTags(r.Context(), w, body)
	case "ListAccountSettings":
		writeJSON(w, http.StatusOK, map[string]any{"settings": []any{}})
	default:
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "unknown or unsupported ECS operation: "+targetOp(r))
	}
}

func (s *ecsService) createCluster(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := stringOr(body["clusterName"], "default")
	if row, _, err := s.controlPlaneResource(ctx, "ecs", "cluster", name); err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	} else if row != nil {
		jsonError(w, http.StatusBadRequest, "ClusterAlreadyExistsException", "cluster already exists: "+name)
		return
	}
	cluster := map[string]any{
		"clusterArn": arn("ecs", s.region(), "cluster/"+name), "clusterName": name,
		"status": "ACTIVE", "registeredContainerInstancesCount": 0,
		"runningTasksCount": 0, "pendingTasksCount": 0, "activeServicesCount": 0,
		"statistics": []any{}, "tags": valueOr(body["tags"], []any{}),
		"settings": valueOr(body["settings"], []any{}), "capacityProviders": valueOr(body["capacityProviders"], []any{}),
	}
	s.register(ctx, "ecs", "cluster", name, s.region(), cluster)
	writeJSON(w, http.StatusOK, map[string]any{"cluster": cluster})
}

func (s *ecsService) clusterByIdentifier(ctx context.Context, identifier string) (*db.Resource, map[string]any, error) {
	name := awsNameFromARN(identifier)
	return s.controlPlaneResource(ctx, "ecs", "cluster", name)
}

func (s *ecsService) listClusters(ctx context.Context, w http.ResponseWriter) {
	rows, err := s.controlPlaneRows(ctx, "ecs", "cluster")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	arns := make([]string, 0, len(rows))
	for _, row := range rows {
		arns = append(arns, fmt.Sprint(controlPlaneAttrs(row)["clusterArn"]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"clusterArns": arns})
}

func (s *ecsService) describeClusters(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	wanted := stringList(body["clusters"])
	if len(wanted) == 0 {
		rows, _ := s.controlPlaneRows(ctx, "ecs", "cluster")
		for _, row := range rows {
			wanted = append(wanted, row.Name)
		}
	}
	clusters := []any{}
	failures := []any{}
	for _, identifier := range wanted {
		_, attrs, err := s.clusterByIdentifier(ctx, identifier)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
			return
		}
		if attrs == nil {
			failures = append(failures, map[string]any{"arn": identifier, "reason": "MISSING"})
			continue
		}
		attrs = s.ecsClusterCounts(ctx, attrs)
		clusters = append(clusters, attrs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"clusters": clusters, "failures": failures})
}

func (s *ecsService) ecsClusterCounts(ctx context.Context, cluster map[string]any) map[string]any {
	name := fmt.Sprint(cluster["clusterName"])
	services, _ := s.controlPlaneRows(ctx, "ecs", "service")
	tasks, _ := s.controlPlaneRows(ctx, "ecs", "task")
	activeServices, running, pending := 0, 0, 0
	for _, row := range services {
		attrs := controlPlaneAttrs(row)
		if attrs["clusterName"] == name && attrs["status"] == "ACTIVE" {
			activeServices++
		}
	}
	for _, row := range tasks {
		attrs := controlPlaneAttrs(row)
		if attrs["clusterName"] != name {
			continue
		}
		switch attrs["lastStatus"] {
		case "RUNNING":
			running++
		case "PENDING":
			pending++
		}
	}
	cluster["activeServicesCount"] = activeServices
	cluster["runningTasksCount"] = running
	cluster["pendingTasksCount"] = pending
	return cluster
}

func (s *ecsService) deleteCluster(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	identifier := stringOr(body["cluster"], "default")
	row, attrs, err := s.clusterByIdentifier(ctx, identifier)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ClusterNotFoundException", "cluster not found: "+identifier)
		return
	}
	attrs["status"] = "INACTIVE"
	_ = s.deleteControlPlaneResource(ctx, "ecs", "cluster", row.Name)
	writeJSON(w, http.StatusOK, map[string]any{"cluster": attrs})
}

func (s *ecsService) updateCluster(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	identifier := stringOr(body["cluster"], "default")
	row, attrs, _ := s.clusterByIdentifier(ctx, identifier)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ClusterNotFoundException", "cluster not found: "+identifier)
		return
	}
	for _, key := range []string{"settings", "configuration", "capacityProviders", "defaultCapacityProviderStrategy"} {
		if value, ok := body[key]; ok {
			attrs[key] = value
		}
	}
	s.register(ctx, "ecs", "cluster", row.Name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{"cluster": s.ecsClusterCounts(ctx, attrs)})
}

func (s *ecsService) registerTaskDefinition(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	family, _ := body["family"].(string)
	if family == "" {
		jsonError(w, http.StatusBadRequest, "ClientException", "family is required")
		return
	}
	rows, err := s.controlPlaneRows(ctx, "ecs", "task_definition")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	revision := 1
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["family"] == family {
			if current := intValue(attrs["revision"]); current >= revision {
				revision = current + 1
			}
		}
	}
	name := family + ":" + strconv.Itoa(revision)
	taskDefinition := map[string]any{
		"taskDefinitionArn": arn("ecs", s.region(), "task-definition/"+name),
		"family":            family, "revision": revision, "status": "ACTIVE",
		"containerDefinitions": valueOr(body["containerDefinitions"], []any{}),
		"taskRoleArn":          stringOr(body["taskRoleArn"], ""), "executionRoleArn": stringOr(body["executionRoleArn"], ""),
		"networkMode":             stringOr(body["networkMode"], "bridge"),
		"requiresCompatibilities": valueOr(body["requiresCompatibilities"], []any{}),
		"cpu":                     stringOr(body["cpu"], "256"), "memory": stringOr(body["memory"], "512"),
		"registeredAt": s.nowTS(ctx), "registeredBy": arn("iam", "", "user/nimbus"),
		"volumes": valueOr(body["volumes"], []any{}), "placementConstraints": valueOr(body["placementConstraints"], []any{}),
		"tags": valueOr(body["tags"], []any{}),
	}
	s.register(ctx, "ecs", "task_definition", name, s.region(), taskDefinition)
	writeJSON(w, http.StatusOK, map[string]any{"taskDefinition": taskDefinition, "tags": valueOr(body["tags"], []any{})})
}

func (s *ecsService) taskDefinitionByIdentifier(ctx context.Context, identifier string) (*db.Resource, map[string]any, error) {
	name := awsNameFromARN(identifier)
	if strings.Contains(identifier, "task-definition/") {
		name = identifier[strings.LastIndex(identifier, "task-definition/")+len("task-definition/"):]
	}
	if strings.Contains(name, ":") {
		return s.controlPlaneResource(ctx, "ecs", "task_definition", name)
	}
	rows, err := s.controlPlaneRows(ctx, "ecs", "task_definition")
	if err != nil {
		return nil, nil, err
	}
	var best *db.Resource
	bestRevision := -1
	for i := range rows {
		attrs := controlPlaneAttrs(rows[i])
		if attrs["family"] == name && intValue(attrs["revision"]) > bestRevision {
			best, bestRevision = &rows[i], intValue(attrs["revision"])
		}
	}
	if best == nil {
		return nil, nil, nil
	}
	return best, controlPlaneAttrs(*best), nil
}

func (s *ecsService) describeTaskDefinition(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	identifier := stringOr(body["taskDefinition"], "")
	_, attrs, err := s.taskDefinitionByIdentifier(ctx, identifier)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	if attrs == nil {
		jsonError(w, http.StatusBadRequest, "ClientException", "task definition not found: "+identifier)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"taskDefinition": attrs, "tags": []any{}})
}

func (s *ecsService) deregisterTaskDefinition(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	identifier := stringOr(body["taskDefinition"], "")
	row, attrs, _ := s.taskDefinitionByIdentifier(ctx, identifier)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ClientException", "task definition not found: "+identifier)
		return
	}
	attrs["status"] = "INACTIVE"
	s.register(ctx, "ecs", "task_definition", row.Name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{"taskDefinition": attrs})
}

func (s *ecsService) listTaskDefinitions(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	rows, err := s.controlPlaneRows(ctx, "ecs", "task_definition")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	prefix := stringOr(body["familyPrefix"], "")
	arns := []string{}
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if prefix != "" && !strings.HasPrefix(fmt.Sprint(attrs["family"]), prefix) {
			continue
		}
		if status := stringOr(body["status"], "ACTIVE"); status != "" && attrs["status"] != status {
			continue
		}
		arns = append(arns, fmt.Sprint(attrs["taskDefinitionArn"]))
	}
	sort.Strings(arns)
	writeJSON(w, http.StatusOK, map[string]any{"taskDefinitionArns": arns})
}

func (s *ecsService) listTaskDefinitionFamilies(ctx context.Context, w http.ResponseWriter, _ map[string]any) {
	rows, _ := s.controlPlaneRows(ctx, "ecs", "task_definition")
	seen := map[string]bool{}
	for _, row := range rows {
		seen[fmt.Sprint(controlPlaneAttrs(row)["family"])] = true
	}
	families := make([]string, 0, len(seen))
	for family := range seen {
		families = append(families, family)
	}
	sort.Strings(families)
	writeJSON(w, http.StatusOK, map[string]any{"families": families})
}

func ecsClusterName(body map[string]any) string {
	return awsNameFromARN(stringOr(body["cluster"], "default"))
}

func ecsServiceKey(cluster, service string) string { return cluster + ":" + service }

func (s *ecsService) createService(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster := ecsClusterName(body)
	if row, _, _ := s.controlPlaneResource(ctx, "ecs", "cluster", cluster); row == nil {
		jsonError(w, http.StatusBadRequest, "ClusterNotFoundException", "cluster not found: "+cluster)
		return
	}
	name, _ := body["serviceName"].(string)
	if name == "" {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "serviceName is required")
		return
	}
	key := ecsServiceKey(cluster, name)
	if row, _, _ := s.controlPlaneResource(ctx, "ecs", "service", key); row != nil {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "service already exists: "+name)
		return
	}
	desired := intValue(valueOr(body["desiredCount"], 1))
	service := map[string]any{
		"serviceArn": arn("ecs", s.region(), "service/"+cluster+"/"+name), "serviceName": name,
		"clusterArn": arn("ecs", s.region(), "cluster/"+cluster), "clusterName": cluster,
		"status": "ACTIVE", "desiredCount": desired, "runningCount": desired, "pendingCount": 0,
		"taskDefinition": stringOr(body["taskDefinition"], ""), "launchType": stringOr(body["launchType"], "FARGATE"),
		"platformVersion": stringOr(body["platformVersion"], "LATEST"),
		"createdAt":       s.nowTS(ctx), "deployments": []any{}, "events": []any{},
		"networkConfiguration": valueOr(body["networkConfiguration"], map[string]any{}),
		"tags":                 valueOr(body["tags"], []any{}),
	}
	s.register(ctx, "ecs", "service", key, s.region(), service)
	writeJSON(w, http.StatusOK, map[string]any{"service": service})
}

func (s *ecsService) serviceByIdentifier(ctx context.Context, cluster, identifier string) (*db.Resource, map[string]any, error) {
	name := awsNameFromARN(identifier)
	return s.controlPlaneResource(ctx, "ecs", "service", ecsServiceKey(cluster, name))
}

func (s *ecsService) describeServices(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster := ecsClusterName(body)
	services := []any{}
	failures := []any{}
	for _, identifier := range stringList(body["services"]) {
		_, attrs, err := s.serviceByIdentifier(ctx, cluster, identifier)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
			return
		}
		if attrs == nil {
			failures = append(failures, map[string]any{"arn": identifier, "reason": "MISSING"})
		} else {
			services = append(services, attrs)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": services, "failures": failures})
}

func (s *ecsService) listServices(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster := ecsClusterName(body)
	rows, err := s.controlPlaneRows(ctx, "ecs", "service")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	arns := []string{}
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["clusterName"] == cluster && attrs["status"] == "ACTIVE" {
			arns = append(arns, fmt.Sprint(attrs["serviceArn"]))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"serviceArns": arns})
}

func (s *ecsService) updateService(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster, identifier := ecsClusterName(body), stringOr(body["service"], "")
	row, attrs, _ := s.serviceByIdentifier(ctx, cluster, identifier)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ServiceNotFoundException", "service not found: "+identifier)
		return
	}
	for _, key := range []string{"desiredCount", "taskDefinition", "networkConfiguration", "capacityProviderStrategy", "platformVersion"} {
		if value, ok := body[key]; ok {
			attrs[key] = value
		}
	}
	if desired, ok := body["desiredCount"]; ok {
		attrs["runningCount"] = intValue(desired)
	}
	s.register(ctx, "ecs", "service", row.Name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{"service": attrs})
}

func (s *ecsService) deleteService(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster, identifier := ecsClusterName(body), stringOr(body["service"], "")
	row, attrs, _ := s.serviceByIdentifier(ctx, cluster, identifier)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "ServiceNotFoundException", "service not found: "+identifier)
		return
	}
	attrs["status"] = "INACTIVE"
	attrs["desiredCount"], attrs["runningCount"] = 0, 0
	_ = s.deleteControlPlaneResource(ctx, "ecs", "service", row.Name)
	writeJSON(w, http.StatusOK, map[string]any{"service": attrs})
}

func (s *ecsService) runTask(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster := ecsClusterName(body)
	if row, _, _ := s.controlPlaneResource(ctx, "ecs", "cluster", cluster); row == nil {
		jsonError(w, http.StatusBadRequest, "ClusterNotFoundException", "cluster not found: "+cluster)
		return
	}
	taskDefinition := stringOr(body["taskDefinition"], "")
	if taskDefinition == "" {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "taskDefinition is required")
		return
	}
	count := intValue(valueOr(body["count"], 1))
	if count < 1 {
		count = 1
	}
	tasks := make([]any, 0, count)
	for i := 0; i < count; i++ {
		id := randHex(16)
		key := ecsServiceKey(cluster, id)
		task := map[string]any{
			"taskArn":    arn("ecs", s.region(), "task/"+cluster+"/"+id),
			"clusterArn": arn("ecs", s.region(), "cluster/"+cluster), "clusterName": cluster,
			"taskDefinitionArn": taskDefinition, "lastStatus": "RUNNING", "desiredStatus": "RUNNING",
			"healthStatus": "UNKNOWN", "launchType": stringOr(body["launchType"], "FARGATE"),
			"platformVersion": stringOr(body["platformVersion"], "1.4.0"), "createdAt": s.nowTS(ctx), "startedAt": s.nowTS(ctx),
			"containers": []any{}, "attachments": []any{}, "overrides": valueOr(body["overrides"], map[string]any{}),
			"simulated": true,
		}
		s.register(ctx, "ecs", "task", key, s.region(), task)
		tasks = append(tasks, task)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks, "failures": []any{}})
}

func (s *ecsService) taskByIdentifier(ctx context.Context, cluster, identifier string) (*db.Resource, map[string]any, error) {
	id := awsNameFromARN(identifier)
	return s.controlPlaneResource(ctx, "ecs", "task", ecsServiceKey(cluster, id))
}

func (s *ecsService) describeTasks(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster := ecsClusterName(body)
	tasks, failures := []any{}, []any{}
	for _, identifier := range stringList(body["tasks"]) {
		_, attrs, err := s.taskByIdentifier(ctx, cluster, identifier)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
			return
		}
		if attrs == nil {
			failures = append(failures, map[string]any{"arn": identifier, "reason": "MISSING"})
		} else {
			tasks = append(tasks, attrs)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks, "failures": failures})
}

func (s *ecsService) listTasks(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster := ecsClusterName(body)
	rows, err := s.controlPlaneRows(ctx, "ecs", "task")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	arns := []string{}
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["clusterName"] != cluster {
			continue
		}
		if desired := stringOr(body["desiredStatus"], ""); desired != "" && attrs["desiredStatus"] != desired {
			continue
		}
		arns = append(arns, fmt.Sprint(attrs["taskArn"]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"taskArns": arns})
}

func (s *ecsService) stopTask(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	cluster, identifier := ecsClusterName(body), stringOr(body["task"], "")
	row, attrs, _ := s.taskByIdentifier(ctx, cluster, identifier)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "task not found: "+identifier)
		return
	}
	attrs["desiredStatus"], attrs["lastStatus"], attrs["stoppedAt"] = "STOPPED", "STOPPED", s.nowTS(ctx)
	attrs["stoppedReason"] = stringOr(body["reason"], "Stopped by Nimbus")
	s.register(ctx, "ecs", "task", row.Name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{"task": attrs})
}

func (s *ecsService) resourceByARN(ctx context.Context, resourceARN string) (*db.Resource, map[string]any, error) {
	rows, err := s.controlPlaneRows(ctx, "ecs", "")
	if err != nil {
		return nil, nil, err
	}
	for i := range rows {
		attrs := controlPlaneAttrs(rows[i])
		for _, key := range []string{"clusterArn", "serviceArn", "taskArn", "taskDefinitionArn"} {
			if attrs[key] == resourceARN {
				return &rows[i], attrs, nil
			}
		}
	}
	return nil, nil, nil
}

func (s *ecsService) tagResource(ctx context.Context, w http.ResponseWriter, body map[string]any, add bool) {
	resourceARN := stringOr(body["resourceArn"], "")
	row, attrs, err := s.resourceByARN(ctx, resourceARN)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	if row == nil {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "resource not found: "+resourceARN)
		return
	}
	tags := tagSliceToMap(attrs["tags"])
	if add {
		for key, value := range tagSliceToMap(body["tags"]) {
			tags[key] = value
		}
	} else {
		for _, key := range stringList(body["tagKeys"]) {
			delete(tags, key)
		}
	}
	attrs["tags"] = tagMapToSlice(tags)
	s.register(ctx, "ecs", row.Type, row.Name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *ecsService) listTags(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	_, attrs, _ := s.resourceByARN(ctx, stringOr(body["resourceArn"], ""))
	if attrs == nil {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "resource not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": valueOr(attrs["tags"], []any{})})
}

func intValue(v any) int {
	switch value := v.(type) {
	case int:
		return value
	case float64:
		return int(value)
	case jsonNumber:
		n, _ := strconv.Atoi(string(value))
		return n
	case string:
		n, _ := strconv.Atoi(value)
		return n
	default:
		return 0
	}
}

type jsonNumber string

func tagSliceToMap(v any) map[string]string {
	out := map[string]string{}
	for _, item := range valueSlice(v) {
		m, _ := item.(map[string]any)
		key := stringOr(valueOr(m["key"], m["Key"]), "")
		value := stringOr(valueOr(m["value"], m["Value"]), "")
		if key != "" {
			out[key] = value
		}
	}
	return out
}

func tagMapToSlice(tags map[string]string) []any {
	keys := make([]string, 0, len(tags))
	for key := range tags {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]any, 0, len(keys))
	for _, key := range keys {
		out = append(out, map[string]any{"key": key, "value": tags[key]})
	}
	return out
}

func valueSlice(v any) []any {
	items, _ := v.([]any)
	return items
}
