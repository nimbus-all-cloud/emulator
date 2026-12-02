package aws

// Shared helpers for all AWS service emulations: form parsing, AWS-accurate
// XML/JSON error formats, ARN/id/timestamp helpers and resource-registry
// write-through per SPEC §5 and contract addendum A.

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/admissionctx"
	"github.com/nimbus-all-cloud/emulator/pkg/cloudctx"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const accountID = "000000000000"

const internalWorkspaceFormKey = "__nimbus_internal_workspace"
const internalAdmissionFormKey = "__nimbus_internal_admission"

const (
	internalRegionFormKey    = "__nimbus_internal_region"
	internalPartitionFormKey = "__nimbus_internal_partition"
)

// svc is embedded by every AWS service implementation.
type svc struct {
	deps gateway.Deps
}

func (s *svc) store() *db.Store { return s.deps.Store }

func (s *svc) region() string {
	if s.deps.Config.DefaultRegion != "" {
		return s.deps.Config.DefaultRegion
	}
	return "us-east-1"
}

// providerURL is the endpoint returned in provider-owned URLs. Containers
// advertise their authenticated SDK proxy here so follow-up calls (notably
// SQS QueueUrl operations) do not accidentally bypass it and hit the
// dashboard/control-plane port.
func (s *svc) providerURL() string {
	if base := strings.TrimRight(strings.TrimSpace(s.deps.Config.ProviderURL), "/"); base != "" {
		return base
	}
	if base := strings.TrimRight(strings.TrimSpace(s.deps.Config.PublicURL), "/"); base != "" {
		return base
	}
	port := s.deps.Config.Port
	if port == "" {
		port = "1704"
	}
	return "http://localhost:" + port
}

func (s *svc) nowTS(ctx context.Context) string {
	return s.store().Now(ctx).Format(time.RFC3339Nano)
}

// uuid4 returns a random RFC 4122 v4 UUID.
func uuid4() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func md5hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

// arn builds an AWS ARN for the account.
func arn(service, region, resource string) string {
	partition := "aws"
	if strings.HasPrefix(region, "us-gov-") {
		partition = "aws-us-gov"
	} else if strings.HasPrefix(region, "cn-") {
		partition = "aws-cn"
	}
	return "arn:" + partition + ":" + service + ":" + region + ":" + accountID + ":" + resource
}

func (s *svc) requestRegion(ctx context.Context) string {
	return cloudctx.Region(ctx, s.region())
}

func (s *svc) requestPartition(ctx context.Context) string {
	return cloudctx.Partition(ctx, "aws")
}

func (s *svc) requestARN(ctx context.Context, service, resource string) string {
	return "arn:" + s.requestPartition(ctx) + ":" + service + ":" + s.requestRegion(ctx) + ":" + accountID + ":" + resource
}

// blobType returns the dialect-correct binary column type (SPEC §2 allows
// TEXT/INTEGER/BLOB/REAL; Postgres spells it BYTEA).
func blobType(s *db.Store) string {
	if s.Dialect() == db.DialectPostgres {
		return "BYTEA"
	}
	return "BLOB"
}

var xmlEscaper = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;",
)

func xmlEsc(s string) string { return xmlEscaper.Replace(s) }

const xmlDecl = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"

// --- query protocol (form POST + Action=) helpers ---

// parseForm reads a query-protocol request: form POST body merged with URL
// query params (GET-style query calls are also accepted).
func parseForm(r *http.Request) (url.Values, error) {
	vals := url.Values{}
	for k, v := range r.URL.Query() {
		vals[k] = append([]string(nil), v...)
	}
	if r.Body != nil && r.Method == http.MethodPost {
		body, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
		if err != nil {
			return nil, err
		}
		ct := r.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "application/x-www-form-urlencoded") || ct == "" {
			fv, err := url.ParseQuery(string(body))
			if err == nil {
				for k, v := range fv {
					vals[k] = v
				}
			}
		}
	}
	// Query-protocol handlers pass url.Values through several operation
	// helpers. Carry only the already-authorized workspace identifier in an
	// internal key so those helpers can retain the request scope without
	// exposing it in protocol responses or persisted attributes.
	vals.Set(internalWorkspaceFormKey, workspacectx.From(r.Context()))
	vals.Set(internalAdmissionFormKey, admissionctx.Token(r.Context()))
	vals.Set(internalRegionFormKey, cloudctx.Region(r.Context(), ""))
	vals.Set(internalPartitionFormKey, cloudctx.Partition(r.Context(), ""))
	return vals, nil
}

func formContext(values url.Values) context.Context {
	ctx := workspacectx.With(context.Background(), values.Get(internalWorkspaceFormKey))
	ctx = cloudctx.With(ctx, values.Get(internalRegionFormKey), values.Get(internalPartitionFormKey))
	return admissionctx.Attach(ctx, values.Get(internalAdmissionFormKey))
}

// queryResponse writes a successful query-protocol XML response:
// <ActionResponse xmlns=...>inner<ResponseMetadata>...</ActionResponse>.
func queryResponse(w http.ResponseWriter, action, xmlns, inner string) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	fmt.Fprintf(w, "%s<%sResponse xmlns=\"%s\">%s<ResponseMetadata><RequestId>%s</RequestId></ResponseMetadata></%sResponse>",
		xmlDecl, action, xmlns, inner, uuid4(), action)
}

// ec2Response writes a successful EC2 query-protocol XML response (no <Result> or <ResponseMetadata> wrapper, requestId directly under root).
func ec2Response(w http.ResponseWriter, action, inner string) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	fmt.Fprintf(w, "%s<%sResponse xmlns=\"%s\">%s<requestId>%s</requestId></%sResponse>",
		xmlDecl, action, ec2XMLNS, inner, uuid4(), action)
}

// ec2Error writes an AWS EC2 query-protocol error envelope (<Response><Errors><Error>...</Error></Errors><RequestID>...</RequestID></Response>).
func ec2Error(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, "%s<Response><Errors><Error><Code>%s</Code><Message>%s</Message></Error></Errors><RequestID>%s</RequestID></Response>",
		xmlDecl, xmlEsc(code), xmlEsc(msg), uuid4())
}

// queryError writes an AWS query-protocol error envelope.
func queryError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, "%s<ErrorResponse><Error><Type>Sender</Type><Code>%s</Code><Message>%s</Message></Error><RequestId>%s</RequestId></ErrorResponse>",
		xmlDecl, xmlEsc(code), xmlEsc(msg), uuid4())
}

// --- JSON protocol (X-Amz-Target) helpers ---

func targetOp(r *http.Request) string {
	t := r.Header.Get("X-Amz-Target")
	if i := strings.LastIndexByte(t, '.'); i >= 0 {
		return t[i+1:]
	}
	return t
}

func readJSONBody(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, v)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.WriteHeader(status)
	if v != nil {
		json.NewEncoder(w).Encode(v)
	}
}

// jsonError writes an AWS JSON-protocol error (x-amzn-errortype + __type).
func jsonError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.Header().Set("X-Amzn-Errortype", typ)
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"__type": typ, "message": msg})
}

// --- S3 (REST-XML) error format ---

func s3Error(w http.ResponseWriter, status int, code, msg, resource string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	fmt.Fprintf(w, "%s<Error><Code>%s</Code><Message>%s</Message><Resource>%s</Resource><RequestId>%s</RequestId></Error>",
		xmlDecl, xmlEsc(code), xmlEsc(msg), xmlEsc(resource), uuid4())
}

// --- generic resource registry write-through (SPEC §4.3 contract) ---

// register upserts the uniform resource row with the complete attributes JSON.
func (s *svc) register(ctx context.Context, service, typ, name, region string, attrs any) {
	region = cloudctx.Region(ctx, region)
	b, err := json.Marshal(attrs)
	if err != nil {
		b = []byte("{}")
	}
	err = s.store().RegisterResourceContext(ctx, db.Resource{
		Provider:   "aws",
		Service:    service,
		Type:       typ,
		Name:       name,
		Region:     region,
		Attributes: string(b),
	})
	if err != nil {
		if admissionctx.Err(ctx) != nil {
			s.rollbackRejectedResource(ctx, service, typ, name)
		}
		s.deps.LoggerOrDefault().Warn("aws: register resource failed",
			"service", service, "type", typ, "name", name, "err", err)
	}
}

// rollbackRejectedResource compensates native primary-table writes made by
// legacy handlers before the shared registry admission hook runs. Services
// whose canonical state is already the registry need no compensation.
func (s *svc) rollbackRejectedResource(ctx context.Context, service, typ, name string) {
	table := awsResourceTable(service, typ)
	if table == "" {
		return
	}
	workspace := workspacectx.From(ctx)
	// Child rows can only exist for handlers that create initial secret state;
	// remove them first so future foreign-key additions remain safe.
	if service == "secretsmanager" && typ == "secret" {
		_, _ = s.store().DB().ExecContext(ctx, s.store().Rebind(`DELETE FROM aws_secret_versions WHERE workspace=? AND secret_name=?`), workspace, name)
	}
	if _, err := s.store().DB().ExecContext(ctx, s.store().Rebind(`DELETE FROM `+table+` WHERE workspace=? AND name=?`), workspace, name); err != nil {
		s.deps.LoggerOrDefault().Warn("aws: compensate quota-rejected resource", "service", service, "type", typ, "name", name, "err", err)
	}
}

func awsResourceTable(service, typ string) string {
	switch service + "/" + typ {
	case "s3/bucket":
		return "aws_s3_buckets"
	case "sqs/queue":
		return "aws_sqs_queues"
	case "sns/topic":
		return "aws_sns_topics"
	case "dynamodb/table":
		return "aws_dynamodb_tables"
	case "iam/user":
		return "aws_iam_users"
	case "iam/role":
		return "aws_iam_roles"
	case "iam/group":
		return "aws_iam_groups"
	case "ec2/instance":
		return "aws_ec2_instances"
	case "ec2/security_group":
		return "aws_ec2_security_groups"
	case "ec2/vpc":
		return "aws_ec2_vpcs"
	case "ec2/subnet":
		return "aws_ec2_subnets"
	case "ec2/route_table":
		return "aws_ec2_route_tables"
	case "ec2/internet_gateway":
		return "aws_ec2_internet_gateways"
	case "ec2/nat_gateway":
		return "aws_ec2_nat_gateways"
	case "ec2/network_acl":
		return "aws_ec2_network_acls"
	case "ec2/eip":
		return "aws_ec2_eips"
	case "ec2/vpn_gateway":
		return "aws_ec2_vpn_gateways"
	case "secretsmanager/secret":
		return "aws_secrets"
	case "logs/log_group":
		return "aws_cw_log_groups"
	case "lambda/function":
		return "aws_lambda_functions"
	case "rds/db_instance":
		return "aws_rds_instances"
	case "ecr/repository":
		return "aws_ecr_repositories"
	case "kms/key":
		return "aws_kms_keys"
	case "kms/alias":
		return "aws_kms_aliases"
	case "ssm/parameter":
		return "aws_ssm_parameters"
	case "events/rule":
		return "aws_eventbridge_rules"
	case "kinesis/stream":
		return "aws_kinesis_streams"
	case "cloudwatch/metric":
		return "aws_cloudwatch_metrics"
	case "stepfunctions/state_machine":
		return "aws_sfn_state_machines"
	case "stepfunctions/execution":
		return "aws_sfn_executions"
	}
	return ""
}

// DeleteServiceResource implements gateway.ServiceResourceDeleter for AWS
// services whose durable state follows the shared primary-table convention.
// Container-backed EKS/RDS handlers override this fallback.
func (s *svc) DeleteServiceResource(ctx context.Context, service, typ, name string) error {
	table := awsResourceTable(service, typ)
	if table == "" {
		return nil // registry-canonical control-plane resource
	}
	workspace := workspacectx.From(ctx)
	exec := func(query string, args ...any) error {
		_, err := s.store().DB().ExecContext(ctx, s.store().Rebind(query), args...)
		return err
	}
	type deleteStep struct {
		query string
		args  []any
	}
	var cascades []deleteStep
	switch service + "/" + typ {
	case "s3/bucket":
		cascades = append(cascades,
			deleteStep{`DELETE FROM aws_s3_parts WHERE workspace=? AND upload_id IN (SELECT upload_id FROM aws_s3_uploads WHERE workspace=? AND bucket=?)`, []any{workspace, workspace, name}},
			deleteStep{`DELETE FROM aws_s3_uploads WHERE workspace=? AND bucket=?`, []any{workspace, name}},
			deleteStep{`DELETE FROM aws_s3_objects WHERE workspace=? AND bucket=?`, []any{workspace, name}},
		)
	case "sqs/queue":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_sqs_messages WHERE workspace=? AND queue_name=?`, []any{workspace, name}})
	case "sns/topic":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_sns_subscriptions WHERE workspace=? AND topic_arn IN (SELECT arn FROM aws_sns_topics WHERE workspace=? AND name=?)`, []any{workspace, workspace, name}})
	case "dynamodb/table":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_dynamodb_items WHERE workspace=? AND table_name=?`, []any{workspace, name}})
	case "secretsmanager/secret":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_secret_versions WHERE workspace=? AND secret_name=?`, []any{workspace, name}})
	case "logs/log_group":
		cascades = append(cascades,
			deleteStep{`DELETE FROM aws_cw_log_events WHERE workspace=? AND log_group=?`, []any{workspace, name}},
			deleteStep{`DELETE FROM aws_cw_log_streams WHERE workspace=? AND log_group=?`, []any{workspace, name}},
		)
	case "lambda/function":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_lambda_invocations WHERE workspace=? AND function_name=?`, []any{workspace, name}})
	case "ecr/repository":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_ecr_images WHERE workspace=? AND repository=?`, []any{workspace, name}})
	case "events/rule":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_eventbridge_targets WHERE workspace=? AND rule_name=?`, []any{workspace, name}})
	case "kinesis/stream":
		cascades = append(cascades, deleteStep{`DELETE FROM aws_kinesis_records WHERE workspace=? AND stream_name=?`, []any{workspace, name}})
	}
	for _, cascade := range cascades {
		if err := exec(cascade.query, cascade.args...); err != nil {
			return err
		}
	}
	return exec(`DELETE FROM `+table+` WHERE workspace=? AND name=?`, workspace, name)
}

func (s *svc) deregister(ctx context.Context, service, typ, name string) {
	if err := s.store().DeregisterResourceContext(ctx, "aws", service, typ, name); err != nil {
		s.deps.LoggerOrDefault().Warn("aws: deregister resource failed",
			"service", service, "type", typ, "name", name, "err", err)
	}
}

// marshalJSON marshals v, returning "{}" on error.
func marshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}", err
	}
	return string(b), nil
}

// unmarshalJSON unmarshals s into v, tolerating empty/invalid input.
func unmarshalJSON(s string, v any) {
	if s != "" {
		_ = json.Unmarshal([]byte(s), v)
	}
}

// putRow inserts/updates a service primary-table row per contract addendum A:
// (name, region, attributes, created_at, updated_at) plus optional extra columns.
func (s *svc) putPrimary(ctx context.Context, table, name, region, attributes string, extraCols []string, extraVals []any) error {
	region = cloudctx.Region(ctx, region)
	cols := "(workspace, name, region, attributes, created_at, updated_at"
	vals := "(?, ?, ?, ?, ?, ?"
	timestamp := s.nowTS(ctx)
	args := []any{workspacectx.From(ctx), name, region, attributes, timestamp, timestamp}
	for i, c := range extraCols {
		cols += ", " + c
		vals += ", ?"
		args = append(args, extraVals[i])
	}
	cols += ")"
	vals += ")"
	q := fmt.Sprintf(`INSERT INTO %s %s VALUES %s
		ON CONFLICT(workspace, name) DO UPDATE SET region=excluded.region,
		attributes=excluded.attributes, updated_at=excluded.updated_at`, table, cols, vals)
	for _, c := range extraCols {
		q += ", " + c + "=excluded." + c
	}
	_, err := s.store().DB().Exec(s.store().Rebind(q), args...)
	return err
}

// primaryRow is one row of a primary table scanned for list/describe ops.
type primaryRow struct {
	Name       string
	Region     string
	Attributes string
	CreatedAt  string
	UpdatedAt  string
}

// listPrimary scans a primary table so externally imported rows appear in
// List/Describe responses (contract addendum A).
func (s *svc) listPrimary(ctx context.Context, table string) ([]primaryRow, error) {
	rows, err := s.store().DB().Query(s.store().Rebind(fmt.Sprintf(
		`SELECT name, region, attributes, COALESCE(created_at,''), COALESCE(updated_at,'') FROM %s WHERE workspace = ? ORDER BY name`, table)), workspacectx.From(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []primaryRow
	for rows.Next() {
		var r primaryRow
		if err := rows.Scan(&r.Name, &r.Region, &r.Attributes, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// getPrimary fetches one primary-table row, or nil when absent.
func (s *svc) getPrimary(ctx context.Context, table, name string) (*primaryRow, error) {
	row := s.store().DB().QueryRow(s.store().Rebind(fmt.Sprintf(
		`SELECT name, region, attributes, COALESCE(created_at,''), COALESCE(updated_at,'') FROM %s WHERE workspace = ? AND name = ?`, table)), workspacectx.From(ctx), name)
	var r primaryRow
	err := row.Scan(&r.Name, &r.Region, &r.Attributes, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, nil
	}
	return &r, nil
}

func (s *svc) deletePrimary(ctx context.Context, table, name string) error {
	_, err := s.store().DB().Exec(s.store().Rebind(
		fmt.Sprintf(`DELETE FROM %s WHERE workspace = ? AND name = ?`, table)), workspacectx.From(ctx), name)
	return err
}

// updateAttrs merges keys into the attributes JSON of a primary-table row in a transaction with row-locking.
func (s *svc) updateAttrs(ctx context.Context, table, name string, mutate func(attrs map[string]any)) error {
	tx, err := s.store().DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var attrStr string
	query := fmt.Sprintf(`SELECT attributes FROM %s WHERE workspace = ? AND name = ? FOR UPDATE`, table)
	if s.store().Dialect() == db.DialectSQLite {
		query = fmt.Sprintf(`SELECT attributes FROM %s WHERE workspace = ? AND name = ?`, table)
	}
	err = tx.QueryRowContext(ctx, s.store().Rebind(query), workspacectx.From(ctx), name).Scan(&attrStr)
	if err != nil {
		return err
	}

	attrs := map[string]any{}
	json.Unmarshal([]byte(attrStr), &attrs)
	mutate(attrs)
	b, _ := json.Marshal(attrs)

	updateQuery := fmt.Sprintf(`UPDATE %s SET attributes = ?, updated_at = ? WHERE workspace = ? AND name = ?`, table)
	_, err = tx.ExecContext(ctx, s.store().Rebind(updateQuery), string(b), s.nowTS(ctx), workspacectx.From(ctx), name)
	if err != nil {
		return err
	}
	return tx.Commit()
}
