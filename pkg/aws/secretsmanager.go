package aws

// Secrets Manager emulation: AWS JSON protocol (X-Amz-Target: secretsmanager.*)
// per SPEC §5. Secrets with versioned values.

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type secretsService struct{ svc }

func newSecretsManager(d gateway.Deps) gateway.Service { return &secretsService{svc{deps: d}} }

func (s *secretsService) Provider() string { return "aws" }
func (s *secretsService) Name() string     { return "secretsmanager" }

func (s *secretsService) Migrations() []db.Migration {
	return []db.Migration{{
		Name: "aws/secretsmanager/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_secrets (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_secret_versions (
	workspace TEXT NOT NULL DEFAULT 'default',
	secret_name TEXT NOT NULL,
	version_id TEXT NOT NULL,
	secret_string TEXT NOT NULL DEFAULT '',
	secret_binary TEXT NOT NULL DEFAULT '',
	stages TEXT NOT NULL DEFAULT '[]',
	created_at TEXT,
	PRIMARY KEY (workspace, secret_name, version_id)
);`}}
}

func (s *secretsService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *secretsService) serve(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	if err := readJSONBody(r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "CreateSecret":
		s.createSecret(r.Context(), w, req)
	case "GetSecretValue":
		s.getSecretValue(r.Context(), w, req)
	case "DescribeSecret":
		s.describeSecret(r.Context(), w, req)
	case "ListSecrets":
		s.listSecrets(r.Context(), w)
	case "DeleteSecret":
		s.deleteSecret(r.Context(), w, req)
	case "PutSecretValue":
		s.putSecretValue(r.Context(), w, req)
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unknown operation: "+targetOp(r))
	}
}

func (s *secretsService) secretARN(name string) string {
	return arn("secretsmanager", s.region(), "secret:"+name+"-"+randHex(3))
}

// secretAttrs returns the decoded attributes for a live (non-deleted) secret.
func (s *secretsService) secretAttrs(ctx context.Context, name string) map[string]any {
	row, _ := s.getPrimary(ctx, "aws_secrets", name)
	if row == nil {
		return nil
	}
	a := map[string]any{}
	unmarshalJSON(row.Attributes, &a)
	if a["ARN"] == nil {
		a["ARN"] = arn("secretsmanager", s.region(), "secret:"+name)
		a["Name"] = name
	}
	return a
}

func (s *secretsService) createSecret(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["Name"])
	if name == "" {
		jsonError(w, http.StatusBadRequest, "ValidationException", "Name is required")
		return
	}
	if a := s.secretAttrs(ctx, name); a != nil && a["DeletedDate"] == nil {
		jsonError(w, http.StatusBadRequest, "ResourceExistsException", "A secret with the name "+name+" already exists")
		return
	}
	versionID := uuid4()
	attrs := map[string]any{
		"ARN":            s.secretARN(name),
		"Name":           name,
		"Description":    str(req["Description"]),
		"KmsKeyId":       str(req["KmsKeyId"]),
		"CreatedDate":    float64(s.store().Now(ctx).Unix()),
		"CurrentVersion": versionID,
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_secrets", name, s.region(), aj, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalFailureException", err.Error())
		return
	}
	if sv, ok := req["SecretString"].(string); ok && sv != "" {
		s.putVersion(ctx, name, versionID, sv, "", []string{"AWSCURRENT"})
	}
	s.register(ctx, "secretsmanager", "secret", name, s.region(), attrs)
	writeJSON(w, http.StatusOK, map[string]any{
		"ARN": attrs["ARN"], "Name": name, "VersionId": versionID,
	})
}

func (s *secretsService) putVersion(ctx context.Context, name, versionID, secretString, secretBinary string, stages []string) {
	sj, _ := marshalJSON(stages)
	s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_secret_versions (workspace, secret_name, version_id, secret_string, secret_binary, stages, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, secret_name, version_id) DO UPDATE SET
			secret_string=excluded.secret_string, secret_binary=excluded.secret_binary, stages=excluded.stages`),
		workspacectx.From(ctx), name, versionID, secretString, secretBinary, sj, s.nowTS(ctx))
}

func (s *secretsService) getSecretValue(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["SecretId"])
	a := s.secretAttrs(ctx, name)
	if a == nil || a["DeletedDate"] != nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	versionID := str(req["VersionId"])
	if versionID == "" {
		versionID = fmt.Sprint(a["CurrentVersion"])
	}
	var secretString, secretBinary string
	err := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT secret_string, secret_binary FROM aws_secret_versions WHERE workspace = ? AND secret_name = ? AND version_id = ?`),
		workspacectx.From(ctx), name, versionID).Scan(&secretString, &secretBinary)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Secrets Manager can't find the specified secret value.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ARN": a["ARN"], "Name": name, "VersionId": versionID,
		"SecretString": secretString, "SecretBinary": secretBinary,
		"VersionStages": []string{"AWSCURRENT"},
		"CreatedDate":   float64(s.store().Now(ctx).Unix()),
	})
}

func (s *secretsService) describeSecret(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["SecretId"])
	a := s.secretAttrs(ctx, name)
	if a == nil || a["DeletedDate"] != nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *secretsService) listSecrets(ctx context.Context, w http.ResponseWriter) {
	rows, err := s.listPrimary(ctx, "aws_secrets")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalFailureException", err.Error())
		return
	}
	list := []any{}
	for _, row := range rows {
		a := map[string]any{}
		unmarshalJSON(row.Attributes, &a)
		if a["DeletedDate"] != nil {
			continue
		}
		if a["ARN"] == nil {
			a["ARN"] = arn("secretsmanager", s.region(), "secret:"+row.Name)
			a["Name"] = row.Name
		}
		list = append(list, a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"SecretList": list})
}

func (s *secretsService) deleteSecret(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["SecretId"])
	a := s.secretAttrs(ctx, name)
	if a == nil || a["DeletedDate"] != nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	force, _ := req["ForceDeleteWithoutRecovery"].(bool)
	window := 30.0
	if d, ok := req["RecoveryWindowInDays"].(float64); ok && d > 0 {
		window = d
	}
	deletedDate := float64(s.store().Now(ctx).Add(time.Duration(window*24) * time.Hour).Unix())
	if force {
		deletedDate = float64(s.store().Now(ctx).Unix())
		s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_secret_versions WHERE workspace = ? AND secret_name = ?`), workspacectx.From(ctx), name)
		s.deletePrimary(ctx, "aws_secrets", name)
	} else {
		s.updateAttrs(ctx, "aws_secrets", name, func(m map[string]any) { m["DeletedDate"] = deletedDate })
	}
	s.deregister(ctx, "secretsmanager", "secret", name)
	writeJSON(w, http.StatusOK, map[string]any{
		"ARN": a["ARN"], "Name": name, "DeletionDate": deletedDate,
	})
}

func (s *secretsService) putSecretValue(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["SecretId"])
	a := s.secretAttrs(ctx, name)
	if a == nil || a["DeletedDate"] != nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Secrets Manager can't find the specified secret.")
		return
	}
	versionID := uuid4()
	s.putVersion(ctx, name, versionID, str(req["SecretString"]), str(req["SecretBinary"]), []string{"AWSCURRENT"})
	// Demote the previous current version.
	if prev := fmt.Sprint(a["CurrentVersion"]); prev != "" && prev != "<nil>" {
		s.store().DB().Exec(s.store().Rebind(
			`UPDATE aws_secret_versions SET stages = '["AWSPREVIOUS"]' WHERE workspace = ? AND secret_name = ? AND version_id = ?`),
			workspacectx.From(ctx), name, prev)
	}
	s.updateAttrs(ctx, "aws_secrets", name, func(m map[string]any) { m["CurrentVersion"] = versionID })
	writeJSON(w, http.StatusOK, map[string]any{
		"ARN": a["ARN"], "Name": name, "VersionId": versionID,
		"VersionStages": []string{"AWSCURRENT"},
	})
}
