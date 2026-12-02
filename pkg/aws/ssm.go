package aws

// SSM Parameter Store emulation. Values are kept in the service table (not
// the generic registry), while parameter metadata remains visible to the
// dashboard/Terraform layers.

import (
	"context"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type ssmService struct{ svc }

func newSSM(d gateway.Deps) gateway.Service { return &ssmService{svc{deps: d}} }
func (s *ssmService) Provider() string      { return "aws" }
func (s *ssmService) Name() string          { return "ssm" }
func (s *ssmService) Migrations() []db.Migration {
	return []db.Migration{{Name: "aws/ssm/001_init", SQL: `
CREATE TABLE IF NOT EXISTS aws_ssm_parameters (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  value TEXT NOT NULL, version INTEGER NOT NULL DEFAULT 1,
  created_at TEXT, updated_at TEXT, PRIMARY KEY (workspace,name)
);
`}}
}
func (s *ssmService) RegisterHTTP(mux *http.ServeMux) { mux.HandleFunc("POST /", s.serve) }

type ssmParameter struct {
	Name       string
	Value      string
	Version    int
	Attributes map[string]any
	UpdatedAt  string
}

func (s *ssmService) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "PutParameter":
		s.putParameter(r.Context(), w, body)
	case "GetParameter":
		s.getParameter(r.Context(), w, body)
	case "GetParameters":
		s.getParameters(r.Context(), w, body)
	case "GetParametersByPath":
		s.getParametersByPath(r.Context(), w, body)
	case "DescribeParameters":
		s.describeParameters(r.Context(), w, body)
	case "DeleteParameter":
		s.deleteParameter(r.Context(), w, str(body["Name"]))
	case "DeleteParameters":
		s.deleteParameters(r.Context(), w, body)
	case "GetParameterHistory":
		s.getParameterHistory(r.Context(), w, body)
	case "AddTagsToResource", "RemoveTagsFromResource", "ListTagsForResource":
		s.tags(r.Context(), w, body, targetOp(r))
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported SSM operation: "+targetOp(r))
	}
}

func (s *ssmService) parameter(ctx context.Context, name string) *ssmParameter {
	name = strings.TrimSpace(name)
	if index := strings.LastIndex(name, ":"); index > 0 {
		name = name[:index] // tolerate version/label selectors
	}
	var attrs string
	var parameter ssmParameter
	err := s.store().DB().QueryRow(s.store().Rebind(`SELECT name,value,version,attributes,COALESCE(updated_at,'')
		FROM aws_ssm_parameters WHERE workspace=? AND name=?`), workspacectx.From(ctx), name).
		Scan(&parameter.Name, &parameter.Value, &parameter.Version, &attrs, &parameter.UpdatedAt)
	if err != nil {
		return nil
	}
	parameter.Attributes = map[string]any{}
	unmarshalJSON(attrs, &parameter.Attributes)
	return &parameter
}

func (s *ssmService) parameterOutput(parameter *ssmParameter, includeValue bool) map[string]any {
	output := map[string]any{
		"Name": parameter.Name, "Type": stringOr(parameter.Attributes["Type"], "String"),
		"Version": parameter.Version, "ARN": arn("ssm", s.region(), "parameter"+parameter.Name),
		"DataType": stringOr(parameter.Attributes["DataType"], "text"),
	}
	if includeValue {
		output["Value"] = parameter.Value
	}
	return output
}

func (s *ssmService) putParameter(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name, value := str(body["Name"]), str(body["Value"])
	if name == "" || value == "" || !strings.HasPrefix(name, "/") {
		jsonError(w, http.StatusBadRequest, "ValidationException", "Name must be an absolute path and Value is required")
		return
	}
	existing := s.parameter(ctx, name)
	overwrite, _ := body["Overwrite"].(bool)
	if existing != nil && !overwrite {
		jsonError(w, http.StatusBadRequest, "ParameterAlreadyExists", "parameter already exists")
		return
	}
	version := 1
	createdAt := s.nowTS(ctx)
	if existing != nil {
		version = existing.Version + 1
		createdAt = stringOr(existing.Attributes["CreatedAt"], createdAt)
	}
	metadata := map[string]any{
		"Name": name, "Type": stringOr(body["Type"], "String"), "DataType": stringOr(body["DataType"], "text"),
		"Tier": stringOr(body["Tier"], "Standard"), "Version": version,
		"ARN": arn("ssm", s.region(), "parameter"+name), "Description": str(body["Description"]),
		"Policies": str(body["Policies"]), "Tags": valueOr(body["Tags"], []any{}), "CreatedAt": createdAt,
	}
	attrs, _ := marshalJSON(metadata)
	now := s.nowTS(ctx)
	_, err := s.store().DB().Exec(s.store().Rebind(`INSERT INTO aws_ssm_parameters(workspace,name,region,attributes,value,version,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(workspace,name) DO UPDATE SET region=excluded.region,attributes=excluded.attributes,
		value=excluded.value,version=excluded.version,updated_at=excluded.updated_at`),
		workspacectx.From(ctx), name, s.region(), attrs, value, version, createdAt, now)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	registryMetadata := map[string]any{}
	for key, item := range metadata {
		registryMetadata[key] = item
	}
	delete(registryMetadata, "Policies")
	s.register(ctx, "ssm", "parameter", name, s.region(), registryMetadata)
	writeJSON(w, http.StatusOK, map[string]any{"Version": version, "Tier": metadata["Tier"]})
}

func (s *ssmService) getParameter(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	parameter := s.parameter(ctx, str(body["Name"]))
	if parameter == nil {
		jsonError(w, http.StatusBadRequest, "ParameterNotFound", "parameter not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"Parameter": s.parameterOutput(parameter, true)})
}

func (s *ssmService) getParameters(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	parameters := []any{}
	invalid := []string{}
	for _, name := range stringList(body["Names"]) {
		parameter := s.parameter(ctx, name)
		if parameter == nil {
			invalid = append(invalid, name)
			continue
		}
		parameters = append(parameters, s.parameterOutput(parameter, true))
	}
	writeJSON(w, http.StatusOK, map[string]any{"Parameters": parameters, "InvalidParameters": invalid})
}

func (s *ssmService) allParameters(ctx context.Context) ([]*ssmParameter, error) {
	rows, err := s.store().DB().Query(s.store().Rebind(`SELECT name,value,version,attributes,COALESCE(updated_at,'') FROM aws_ssm_parameters WHERE workspace=? ORDER BY name`), workspacectx.From(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	parameters := []*ssmParameter{}
	for rows.Next() {
		parameter := &ssmParameter{Attributes: map[string]any{}}
		var attrs string
		if err := rows.Scan(&parameter.Name, &parameter.Value, &parameter.Version, &attrs, &parameter.UpdatedAt); err != nil {
			return nil, err
		}
		unmarshalJSON(attrs, &parameter.Attributes)
		parameters = append(parameters, parameter)
	}
	return parameters, rows.Err()
}

func (s *ssmService) getParametersByPath(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	path := str(body["Path"])
	recursive, _ := body["Recursive"].(bool)
	all, err := s.allParameters(ctx)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	parameters := []any{}
	for _, parameter := range all {
		if !strings.HasPrefix(parameter.Name, strings.TrimRight(path, "/")+"/") {
			continue
		}
		remainder := strings.TrimPrefix(parameter.Name, strings.TrimRight(path, "/")+"/")
		if !recursive && strings.Contains(remainder, "/") {
			continue
		}
		parameters = append(parameters, s.parameterOutput(parameter, true))
	}
	writeJSON(w, http.StatusOK, map[string]any{"Parameters": parameters})
}

func (s *ssmService) describeParameters(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	all, err := s.allParameters(ctx)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	metadata := []any{}
	for _, parameter := range all {
		item := s.parameterOutput(parameter, false)
		item["Description"] = parameter.Attributes["Description"]
		item["Tier"] = parameter.Attributes["Tier"]
		item["LastModifiedDate"] = parameter.UpdatedAt
		metadata = append(metadata, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"Parameters": metadata})
}

func (s *ssmService) deleteParameter(ctx context.Context, w http.ResponseWriter, name string) {
	result, err := s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_ssm_parameters WHERE workspace=? AND name=?`), workspacectx.From(ctx), name)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		jsonError(w, http.StatusBadRequest, "ParameterNotFound", "parameter not found")
		return
	}
	s.deregister(ctx, "ssm", "parameter", name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *ssmService) deleteParameters(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	deleted, invalid := []string{}, []string{}
	for _, name := range stringList(body["Names"]) {
		result, err := s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_ssm_parameters WHERE workspace=? AND name=?`), workspacectx.From(ctx), name)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
			return
		}
		if count, _ := result.RowsAffected(); count == 0 {
			invalid = append(invalid, name)
		} else {
			deleted = append(deleted, name)
			s.deregister(ctx, "ssm", "parameter", name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"DeletedParameters": deleted, "InvalidParameters": invalid})
}

func (s *ssmService) getParameterHistory(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	parameter := s.parameter(ctx, str(body["Name"]))
	if parameter == nil {
		jsonError(w, http.StatusBadRequest, "ParameterNotFound", "parameter not found")
		return
	}
	item := s.parameterOutput(parameter, true)
	item["LastModifiedDate"] = parameter.UpdatedAt
	writeJSON(w, http.StatusOK, map[string]any{"Parameters": []any{item}})
}

func (s *ssmService) tags(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	name := str(body["ResourceId"])
	parameter := s.parameter(ctx, name)
	if parameter == nil {
		jsonError(w, http.StatusBadRequest, "InvalidResourceId", "parameter not found")
		return
	}
	tags := asList(parameter.Attributes["Tags"])
	if operation == "AddTagsToResource" {
		tags = append(tags, asList(body["Tags"])...)
	} else if operation == "RemoveTagsFromResource" {
		remove := map[string]bool{}
		for _, key := range stringList(body["TagKeys"]) {
			remove[key] = true
		}
		filtered := []any{}
		for _, tag := range tags {
			if !remove[mapString(tag, "Key")] {
				filtered = append(filtered, tag)
			}
		}
		tags = filtered
	}
	parameter.Attributes["Tags"] = tags
	attrs, _ := marshalJSON(parameter.Attributes)
	_, err := s.store().DB().Exec(s.store().Rebind(`UPDATE aws_ssm_parameters SET attributes=?,updated_at=? WHERE workspace=? AND name=?`), attrs, s.nowTS(ctx), workspacectx.From(ctx), name)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	registryMetadata := map[string]any{}
	for key, value := range parameter.Attributes {
		registryMetadata[key] = value
	}
	s.register(ctx, "ssm", "parameter", name, s.region(), registryMetadata)
	if operation == "ListTagsForResource" {
		writeJSON(w, http.StatusOK, map[string]any{"TagList": tags})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
