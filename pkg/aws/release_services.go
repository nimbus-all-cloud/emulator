package aws

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// releaseAWSServiceSpec describes the stable control-plane subset for the
// P4/P5 services added in Nimbus 1.0. Every entry is backed by the shared
// regional resource registry, so workspace, region, partition, Terraform,
// cost, governance, events, and dashboard behavior stays consistent.
type releaseAWSServiceSpec struct {
	Create      string
	Get         string
	List        string
	Delete      string
	NameFields  []string
	IDField     string
	ARNField    string
	ObjectField string
	ListField   string
}

var releaseAWSServiceSpecs = map[string]releaseAWSServiceSpec{
	"cognito":        {"CreateUserPool", "DescribeUserPool", "ListUserPools", "DeleteUserPool", []string{"Name"}, "Id", "Arn", "UserPool", "UserPools"},
	"appsync":        {"CreateGraphqlApi", "GetGraphqlApi", "ListGraphqlApis", "DeleteGraphqlApi", []string{"name", "Name"}, "apiId", "arn", "graphqlApi", "graphqlApis"},
	"cloudmap":       {"CreateService", "GetService", "ListServices", "DeleteService", []string{"Name"}, "Id", "Arn", "Service", "Services"},
	"appconfig":      {"CreateApplication", "GetApplication", "ListApplications", "DeleteApplication", []string{"Name"}, "Id", "Arn", "Application", "Items"},
	"backup":         {"CreateBackupVault", "DescribeBackupVault", "ListBackupVaults", "DeleteBackupVault", []string{"BackupVaultName"}, "BackupVaultName", "BackupVaultArn", "", "BackupVaultList"},
	"cloudtrail":     {"CreateTrail", "GetTrail", "ListTrails", "DeleteTrail", []string{"Name"}, "Name", "TrailARN", "Trail", "Trails"},
	"config":         {"PutConfigurationRecorder", "DescribeConfigurationRecorder", "DescribeConfigurationRecorders", "DeleteConfigurationRecorder", []string{"ConfigurationRecorder.Name", "ConfigurationRecorderName", "Name"}, "Name", "Arn", "ConfigurationRecorder", "ConfigurationRecorders"},
	"resourcegroups": {"CreateGroup", "GetGroup", "ListGroups", "DeleteGroup", []string{"Name"}, "Name", "GroupArn", "Group", "Groups"},
	"cloudcontrol":   {"CreateResource", "GetResource", "ListResources", "DeleteResource", []string{"Identifier", "TypeName"}, "Identifier", "Arn", "ProgressEvent", "ResourceDescriptions"},
	"inspector2":     {"CreateFilter", "GetFilter", "ListFilters", "DeleteFilter", []string{"name", "Name"}, "filterArn", "filterArn", "filter", "filters"},
	"organizations":  {"CreateOrganizationalUnit", "DescribeOrganizationalUnit", "ListOrganizationalUnitsForParent", "DeleteOrganizationalUnit", []string{"Name"}, "Id", "Arn", "OrganizationalUnit", "OrganizationalUnits"},
	"account":        {"PutAlternateContact", "GetAlternateContact", "ListAlternateContacts", "DeleteAlternateContact", []string{"AlternateContactType"}, "AlternateContactType", "Arn", "AlternateContact", "AlternateContacts"},
	"bedrock":        {"CreateGuardrail", "GetGuardrail", "ListGuardrails", "DeleteGuardrail", []string{"name", "Name"}, "guardrailId", "guardrailArn", "guardrail", "guardrails"},
	"iot":            {"CreateThing", "DescribeThing", "ListThings", "DeleteThing", []string{"thingName", "ThingName"}, "thingName", "thingArn", "", "things"},
	"scheduler":      {"CreateSchedule", "GetSchedule", "ListSchedules", "DeleteSchedule", []string{"Name", "name"}, "Name", "Arn", "", "Schedules"},
	"transfer":       {"CreateServer", "DescribeServer", "ListServers", "DeleteServer", []string{"ServerId", "IdentityProviderDetails.Name"}, "ServerId", "Arn", "Server", "Servers"},
	"batch":          {"CreateComputeEnvironment", "DescribeComputeEnvironments", "ListComputeEnvironments", "DeleteComputeEnvironment", []string{"computeEnvironmentName", "ComputeEnvironmentName"}, "computeEnvironmentName", "computeEnvironmentArn", "computeEnvironment", "computeEnvironments"},
	"dsql":           {"CreateCluster", "GetCluster", "ListClusters", "DeleteCluster", []string{"identifier", "Identifier"}, "identifier", "arn", "cluster", "clusters"},
	"rdsdata":        {"ExecuteStatement", "GetStatementResult", "ListStatements", "DeleteStatement", []string{"resourceArn", "sql"}, "statementId", "resourceArn", "", "statements"},
	"s3tables":       {"CreateTableBucket", "GetTableBucket", "ListTableBuckets", "DeleteTableBucket", []string{"name", "Name"}, "name", "arn", "tableBucket", "tableBuckets"},
	"s3files":        {"CreateFileSystem", "GetFileSystem", "ListFileSystems", "DeleteFileSystem", []string{"name", "Name", "fileSystemId"}, "fileSystemId", "arn", "fileSystem", "fileSystems"},
	"waf":            {"CreateWebACL", "GetWebACL", "ListWebACLs", "DeleteWebACL", []string{"Name"}, "WebACLId", "WebACLArn", "WebACL", "WebACLs"},
}

func nestedReleaseString(value map[string]any, field string) string {
	current := any(value)
	for _, part := range strings.Split(field, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[part]
	}
	return strings.TrimSpace(str(current))
}

func releaseResourceName(body map[string]any, fields []string) string {
	for _, field := range fields {
		if value := nestedReleaseString(body, field); value != "" {
			return value
		}
	}
	return ""
}

func releasePathName(r *http.Request) string {
	path := strings.Trim(r.URL.Path, "/")
	if path == "" {
		return ""
	}
	parts := strings.Split(path, "/")
	value, err := url.PathUnescape(parts[len(parts)-1])
	if err != nil {
		return parts[len(parts)-1]
	}
	return value
}

func releaseOperation(r *http.Request, spec releaseAWSServiceSpec) string {
	if operation := targetOp(r); operation != "" {
		return operation
	}
	if action := r.URL.Query().Get("Action"); action != "" {
		return action
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut:
		return spec.Create
	case http.MethodGet:
		if releasePathName(r) == "" {
			return spec.List
		}
		return spec.Get
	case http.MethodDelete:
		return spec.Delete
	default:
		return ""
	}
}

func releaseRequestBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	if r.Body == nil || r.ContentLength == 0 || r.Method == http.MethodGet {
		return map[string]any{}, true
	}
	var body map[string]any
	if err := readJSONBody(r, &body); err != nil {
		extendedError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return nil, false
	}
	return body, true
}

func (s *extendedAWSService) serveReleaseAWSService(w http.ResponseWriter, r *http.Request) {
	spec := releaseAWSServiceSpecs[s.name]
	body, ok := releaseRequestBody(w, r)
	if !ok {
		return
	}
	operation := releaseOperation(r, spec)
	ctx := r.Context()
	switch operation {
	case spec.Create:
		name := releaseResourceName(body, spec.NameFields)
		if name == "" {
			name = s.name + "-" + strings.ToLower(randHex(6))
		}
		if s.name == "rdsdata" {
			name += "-" + strings.ToLower(randHex(4))
		}
		if row, _, _ := s.regionalResource(ctx, "", name); row != nil {
			extendedError(w, http.StatusConflict, "ConflictException", s.kind+" already exists")
			return
		}
		resource := map[string]any{}
		for key, value := range body {
			resource[key] = value
		}
		identifier := name
		if spec.IDField != "" && nestedReleaseString(body, spec.IDField) == "" && spec.IDField != spec.NameFields[0] {
			identifier = strings.ToLower(randHex(8))
		}
		if spec.IDField != "" && spec.IDField == spec.ARNField {
			identifier = s.requestARN(ctx, s.name, s.kind+"/"+identifier)
		}
		resource[spec.IDField] = identifier
		if _, exists := resource["Name"]; !exists {
			resource["Name"] = name
		}
		if spec.ARNField != "" && str(resource[spec.ARNField]) == "" {
			resource[spec.ARNField] = s.requestARN(ctx, s.name, s.kind+"/"+identifier)
		}
		resource["Status"] = "ACTIVE"
		resource["CreatedAt"] = s.nowTS(ctx)
		if err := s.putRegionalResource(ctx, "", name, resource); err != nil {
			extendedError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		writeExtendedJSON(w, http.StatusOK, releaseObjectResponse(spec.ObjectField, resource))
	case spec.Get:
		name := releaseLookupName(body, r, spec)
		_, resource, err := s.findRegionalResource(ctx, "", func(candidate map[string]any) bool {
			return releaseResourceMatches(candidate, name, spec)
		})
		if err != nil {
			extendedError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		if resource == nil {
			extendedError(w, http.StatusNotFound, "ResourceNotFoundException", s.kind+" not found")
			return
		}
		writeExtendedJSON(w, http.StatusOK, releaseObjectResponse(spec.ObjectField, resource))
	case spec.List:
		rows, err := s.regionalRows(ctx, "")
		if err != nil {
			extendedError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		items := make([]any, 0, len(rows))
		for _, row := range rows {
			items = append(items, extendedAttributes(row))
		}
		writeExtendedJSON(w, http.StatusOK, map[string]any{spec.ListField: items})
	case spec.Delete:
		name := releaseLookupName(body, r, spec)
		row, _, err := s.findRegionalResource(ctx, "", func(candidate map[string]any) bool {
			return releaseResourceMatches(candidate, name, spec)
		})
		if err != nil {
			extendedError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		if row == nil {
			extendedError(w, http.StatusNotFound, "ResourceNotFoundException", s.kind+" not found")
			return
		}
		if err := s.deleteRegionalResource(ctx, row); err != nil {
			extendedError(w, http.StatusInternalServerError, "InternalServerException", err.Error())
			return
		}
		writeExtendedJSON(w, http.StatusOK, map[string]any{})
	default:
		extendedError(w, http.StatusBadRequest, "ValidationException", fmt.Sprintf("unsupported %s operation: %s", s.name, operation))
	}
}

func releaseObjectResponse(field string, resource map[string]any) map[string]any {
	if field == "" {
		return resource
	}
	return map[string]any{field: resource}
}

func releaseLookupName(body map[string]any, r *http.Request, spec releaseAWSServiceSpec) string {
	for _, field := range append([]string{spec.IDField, spec.ARNField}, spec.NameFields...) {
		if value := nestedReleaseString(body, field); value != "" {
			return value
		}
	}
	return releasePathName(r)
}

func releaseResourceMatches(candidate map[string]any, value string, spec releaseAWSServiceSpec) bool {
	if value == "" {
		return false
	}
	for _, field := range append([]string{spec.IDField, spec.ARNField, "Name"}, spec.NameFields...) {
		if nestedReleaseString(candidate, field) == value {
			return true
		}
	}
	return false
}
