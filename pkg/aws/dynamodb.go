package aws

// DynamoDB emulation: AWS JSON protocol (X-Amz-Target: DynamoDB_20120810.*)
// per SPEC §5. Tables, items-as-JSON, Put/Get/Delete/Query/Scan/UpdateItem.

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type dynamodbService struct{ svc }

func newDynamoDB(d gateway.Deps) gateway.Service { return &dynamodbService{svc{deps: d}} }

func (s *dynamodbService) Provider() string { return "aws" }
func (s *dynamodbService) Name() string     { return "dynamodb" }

func (s *dynamodbService) Migrations() []db.Migration {
	return []db.Migration{{
		Name: "aws/dynamodb/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_dynamodb_tables (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_dynamodb_items (
	workspace TEXT NOT NULL DEFAULT 'default',
	table_name TEXT NOT NULL,
	pk TEXT NOT NULL,
	hash TEXT NOT NULL DEFAULT '',
	sort_key TEXT NOT NULL DEFAULT '',
	item TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, table_name, pk)
);`}}
}

func (s *dynamodbService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

// ddbValue is one DynamoDB typed attribute value, e.g. {"S":"x"} / {"N":"1"}.
type ddbValue = map[string]any

// ddbItem is a full item: attribute name -> typed value.
type ddbItem = map[string]ddbValue

type keySchemaEntry struct {
	AttributeName string `json:"AttributeName"`
	KeyType       string `json:"KeyType"` // HASH | RANGE
}

type attrDef struct {
	AttributeName string `json:"AttributeName"`
	AttributeType string `json:"AttributeType"` // S | N | B
}

type tableMeta struct {
	TableName             string           `json:"TableName"`
	TableStatus           string           `json:"TableStatus"`
	TableArn              string           `json:"TableArn"`
	KeySchema             []keySchemaEntry `json:"KeySchema"`
	AttributeDefinitions  []attrDef        `json:"AttributeDefinitions"`
	CreationDateTime      float64          `json:"CreationDateTime"`
	ItemCount             int              `json:"ItemCount"`
	ProvisionedThroughput map[string]int   `json:"ProvisionedThroughput,omitempty"`
	StreamSpecification   map[string]any   `json:"StreamSpecification,omitempty"`
	LatestStreamLabel     string           `json:"LatestStreamLabel,omitempty"`
	LatestStreamArn       string           `json:"LatestStreamArn,omitempty"`
}

func (s *dynamodbService) serve(w http.ResponseWriter, r *http.Request) {
	op := targetOp(r)
	var req map[string]any
	if err := readJSONBody(r, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return
	}
	switch op {
	case "CreateTable":
		s.createTable(r.Context(), w, req)
	case "DeleteTable":
		s.deleteTable(r.Context(), w, req)
	case "ListTables":
		s.listTables(r.Context(), w)
	case "DescribeTable":
		s.describeTable(r.Context(), w, req)
	case "PutItem":
		s.putItem(r.Context(), w, req)
	case "GetItem":
		s.getItem(r.Context(), w, req)
	case "DeleteItem":
		s.deleteItem(r.Context(), w, req)
	case "Query":
		s.query(r.Context(), w, req)
	case "Scan":
		s.scan(r.Context(), w, req)
	case "UpdateItem":
		s.updateItem(r.Context(), w, req)
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unknown operation: "+op)
	}
}

func (s *dynamodbService) tableMeta(ctx context.Context, name string) *tableMeta {
	row, _ := s.getPrimary(ctx, "aws_dynamodb_tables", name)
	if row == nil {
		return nil
	}
	var m tableMeta
	unmarshalJSON(row.Attributes, &m)
	if m.TableName == "" {
		m.TableName = name
	}
	return &m
}

func (m *tableMeta) hashAttr() string {
	for _, k := range m.KeySchema {
		if k.KeyType == "HASH" {
			return k.AttributeName
		}
	}
	return ""
}

func (m *tableMeta) rangeAttr() string {
	for _, k := range m.KeySchema {
		if k.KeyType == "RANGE" {
			return k.AttributeName
		}
	}
	return ""
}

func (s *dynamodbService) createTable(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name, _ := req["TableName"].(string)
	if name == "" {
		jsonError(w, http.StatusBadRequest, "ValidationException", "TableName is required")
		return
	}
	if s.tableMeta(ctx, name) != nil {
		jsonError(w, http.StatusBadRequest, "ResourceInUseException", "Table already exists: "+name)
		return
	}
	meta := tableMeta{
		TableName:        name,
		TableStatus:      "ACTIVE",
		TableArn:         s.requestARN(ctx, "dynamodb", "table/"+name),
		CreationDateTime: float64(s.store().Now(ctx).Unix()),
	}
	if ks, ok := req["KeySchema"].([]any); ok {
		for _, e := range ks {
			if em, ok := e.(map[string]any); ok {
				meta.KeySchema = append(meta.KeySchema, keySchemaEntry{
					AttributeName: str(em["AttributeName"]), KeyType: str(em["KeyType"])})
			}
		}
	}
	if ad, ok := req["AttributeDefinitions"].([]any); ok {
		for _, e := range ad {
			if em, ok := e.(map[string]any); ok {
				meta.AttributeDefinitions = append(meta.AttributeDefinitions, attrDef{
					AttributeName: str(em["AttributeName"]), AttributeType: str(em["AttributeType"])})
			}
		}
	}
	if len(meta.KeySchema) == 0 {
		jsonError(w, http.StatusBadRequest, "ValidationException", "KeySchema is required")
		return
	}
	if pt, ok := req["ProvisionedThroughput"].(map[string]any); ok {
		meta.ProvisionedThroughput = map[string]int{
			"ReadCapacityUnits":  intOf(pt["ReadCapacityUnits"]),
			"WriteCapacityUnits": intOf(pt["WriteCapacityUnits"]),
		}
	}
	if specification, ok := req["StreamSpecification"].(map[string]any); ok {
		meta.StreamSpecification = specification
		if enabled, _ := specification["StreamEnabled"].(bool); enabled {
			meta.LatestStreamLabel = s.store().Now(ctx).UTC().Format("2006-01-02T15:04:05.000")
			meta.LatestStreamArn = s.requestARN(ctx, "dynamodb", "table/"+name+"/stream/"+meta.LatestStreamLabel)
			streams := &extendedAWSService{svc: s.svc, name: "dynamodbstreams", kind: "stream"}
			_ = streams.putRegionalResource(ctx, "", name, map[string]any{
				"TableName": name, "StreamArn": meta.LatestStreamArn,
				"StreamLabel":             meta.LatestStreamLabel,
				"StreamViewType":          stringOr(specification["StreamViewType"], "NEW_AND_OLD_IMAGES"),
				"CreationRequestDateTime": s.nowTS(ctx),
			})
		}
	}
	aj, _ := marshalJSON(meta)
	if err := s.putPrimary(ctx, "aws_dynamodb_tables", name, s.region(), aj, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "dynamodb", "table", name, s.region(), meta)
	writeJSON(w, http.StatusOK, map[string]any{"TableDescription": meta})
}

func (s *dynamodbService) deleteTable(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	name := str(req["TableName"])
	meta := s.tableMeta(ctx, name)
	if meta == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Cannot do operations on a non-existent table")
		return
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_dynamodb_items WHERE workspace = ? AND table_name = ?`), workspacectx.From(ctx), name)
	s.deletePrimary(ctx, "aws_dynamodb_tables", name)
	s.deregister(ctx, "dynamodb", "table", name)
	streams := &extendedAWSService{svc: s.svc, name: "dynamodbstreams", kind: "stream"}
	if streamRow, _, _ := streams.regionalResource(ctx, "", name); streamRow != nil {
		_ = streams.deleteRegionalResource(ctx, streamRow)
	}
	writeJSON(w, http.StatusOK, map[string]any{"TableDescription": meta})
}

func (s *dynamodbService) listTables(ctx context.Context, w http.ResponseWriter) {
	rows, err := s.listPrimary(ctx, "aws_dynamodb_tables")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	names := []string{}
	for _, row := range rows {
		names = append(names, row.Name)
	}
	writeJSON(w, http.StatusOK, map[string]any{"TableNames": names})
}

func (s *dynamodbService) describeTable(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	meta := s.tableMeta(ctx, str(req["TableName"]))
	if meta == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Requested resource not found")
		return
	}
	var n int
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_dynamodb_items WHERE workspace = ? AND table_name = ?`), workspacectx.From(ctx), meta.TableName).Scan(&n)
	meta.ItemCount = n
	writeJSON(w, http.StatusOK, map[string]any{"Table": meta})
}

// --- item helpers ---

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// asItem casts a JSON-decoded item map.
func asItem(v any) ddbItem {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	item := ddbItem{}
	for k, val := range m {
		if tv, ok := val.(map[string]any); ok {
			item[k] = ddbValue(tv)
		}
	}
	return item
}

// typedJSON renders one typed value canonically, e.g. {"S":"foo"}.
func typedJSON(v ddbValue) string {
	if len(v) == 0 {
		return ""
	}
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		vb, _ := marshalJSON(v[k])
		fmt.Fprintf(&b, `%s:%s`, strconv.Quote(k), vb)
	}
	b.WriteByte('}')
	return b.String()
}

// itemPK builds the canonical primary-key string for an item.
func itemPK(meta *tableMeta, item ddbItem) string {
	parts := []string{meta.hashAttr() + "=" + typedJSON(item[meta.hashAttr()])}
	if ra := meta.rangeAttr(); ra != "" {
		parts = append(parts, ra+"="+typedJSON(item[ra]))
	}
	return strings.Join(parts, "|")
}

// ddbCompare orders two typed values: numerically when both are N, else
// lexicographically on the rendered scalar.
func ddbCompare(a, b ddbValue) int {
	an, aok := a["N"].(string)
	bn, bok := b["N"].(string)
	if aok && bok {
		af, _ := strconv.ParseFloat(an, 64)
		bf, _ := strconv.ParseFloat(bn, 64)
		switch {
		case af < bf:
			return -1
		case af > bf:
			return 1
		}
		return 0
	}
	as, bs := scalarString(a), scalarString(b)
	return strings.Compare(as, bs)
}

func scalarString(v ddbValue) string {
	if s, ok := v["S"].(string); ok {
		return s
	}
	if n, ok := v["N"].(string); ok {
		return n
	}
	if b, ok := v["B"].(string); ok {
		return b
	}
	return typedJSON(v)
}

func (s *dynamodbService) putItem(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	table := str(req["TableName"])
	meta := s.tableMeta(ctx, table)
	if meta == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Cannot do operations on a non-existent table")
		return
	}
	item := asItem(req["Item"])
	if item == nil || item[meta.hashAttr()] == nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "Item missing partition key")
		return
	}
	ij, _ := marshalJSON(item)
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_dynamodb_items (workspace, table_name, pk, hash, sort_key, item, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, table_name, pk) DO UPDATE SET item=excluded.item,
			hash=excluded.hash, sort_key=excluded.sort_key, updated_at=excluded.updated_at`),
		workspacectx.From(ctx), table, itemPK(meta, item), typedJSON(item[meta.hashAttr()]), typedJSON(item[meta.rangeAttr()]),
		ij, s.nowTS(ctx), s.nowTS(ctx))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *dynamodbService) getItem(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	table := str(req["TableName"])
	meta := s.tableMeta(ctx, table)
	if meta == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Cannot do operations on a non-existent table")
		return
	}
	key := asItem(req["Key"])
	var itemJSON string
	err := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT item FROM aws_dynamodb_items WHERE workspace = ? AND table_name = ? AND pk = ?`),
		workspacectx.From(ctx), table, itemPK(meta, key)).Scan(&itemJSON)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	var item ddbItem
	unmarshalJSON(itemJSON, &item)
	writeJSON(w, http.StatusOK, map[string]any{"Item": item})
}

func (s *dynamodbService) deleteItem(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	table := str(req["TableName"])
	meta := s.tableMeta(ctx, table)
	if meta == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Cannot do operations on a non-existent table")
		return
	}
	key := asItem(req["Key"])
	s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM aws_dynamodb_items WHERE workspace = ? AND table_name = ? AND pk = ?`), workspacectx.From(ctx), table, itemPK(meta, key))
	writeJSON(w, http.StatusOK, map[string]any{})
}

// --- expression helpers ---

// resolveAttrName maps #tokens through ExpressionAttributeNames.
func resolveAttrName(tok string, names map[string]any) string {
	tok = strings.TrimSpace(tok)
	if strings.HasPrefix(tok, "#") {
		if n, ok := names[tok].(string); ok {
			return n
		}
	}
	return tok
}

func exprValues(req map[string]any) map[string]ddbValue {
	out := map[string]ddbValue{}
	if vs, ok := req["ExpressionAttributeValues"].(map[string]any); ok {
		for k, v := range vs {
			if tv, ok := v.(map[string]any); ok {
				out[k] = ddbValue(tv)
			}
		}
	}
	return out
}

func (s *dynamodbService) query(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	table := str(req["TableName"])
	meta := s.tableMeta(ctx, table)
	if meta == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Cannot do operations on a non-existent table")
		return
	}
	keyCond := str(req["KeyConditionExpression"])
	if keyCond == "" {
		jsonError(w, http.StatusBadRequest, "ValidationException", "KeyConditionExpression is required")
		return
	}
	names, _ := req["ExpressionAttributeNames"].(map[string]any)
	values := exprValues(req)

	// Split conditions on top-level AND (BETWEEN consumes its own AND).
	conds := splitKeyConditions(keyCond)
	var hashVal ddbValue
	var sortOp, sortA, sortB string
	hashName, rangeName := meta.hashAttr(), meta.rangeAttr()
	for _, c := range conds {
		c = strings.TrimSpace(c)
		upper := strings.ToUpper(c)
		if i := strings.Index(upper, " BETWEEN "); i >= 0 {
			attr := resolveAttrName(strings.TrimSpace(c[:i]), names)
			rest := c[i+len(" BETWEEN "):]
			j := strings.Index(strings.ToUpper(rest), " AND ")
			if attr == rangeName && j >= 0 {
				sortOp, sortA, sortB = "BETWEEN", strings.TrimSpace(rest[:j]), strings.TrimSpace(rest[j+5:])
			}
			continue
		}
		if strings.HasPrefix(strings.ToLower(c), "begins_with(") {
			inner := c[len("begins_with("):strings.LastIndex(c, ")")]
			parts := strings.SplitN(inner, ",", 2)
			attr := resolveAttrName(strings.TrimSpace(parts[0]), names)
			if attr == rangeName && len(parts) == 2 {
				sortOp, sortA = "BEGINS_WITH", strings.TrimSpace(parts[1])
			}
			continue
		}
		for _, op := range []string{"<=", ">=", "<", ">", "="} {
			if i := strings.Index(c, op); i >= 0 {
				attr := resolveAttrName(strings.TrimSpace(c[:i]), names)
				valTok := strings.TrimSpace(c[i+len(op):])
				switch attr {
				case hashName:
					hashVal = values[valTok]
				case rangeName:
					sortOp, sortA = op, valTok
				}
				break
			}
		}
	}
	if hashVal == nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "Query condition missed key schema element: "+hashName)
		return
	}

	limit := intOf(req["Limit"])
	if limit <= 0 {
		limit = 1 << 20
	}
	scanForward := true
	if v, ok := req["ScanIndexForward"].(bool); ok {
		scanForward = v
	}

	items, err := s.itemsForHash(ctx, table, typedJSON(hashVal))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	var matched []ddbItem
	for _, it := range items {
		if rangeName != "" && sortOp != "" {
			sv := it.item[rangeName]
			if sv == nil || !matchSort(sv, sortOp, values[sortA], values[sortB]) {
				continue
			}
		}
		matched = append(matched, it.item)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if rangeName == "" {
			return false
		}
		cmp := ddbCompare(matched[i][rangeName], matched[j][rangeName])
		if !scanForward {
			return cmp > 0
		}
		return cmp < 0
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	if matched == nil {
		matched = []ddbItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"Items": matched, "Count": len(matched), "ScannedCount": len(matched),
	})
}

func matchSort(sv ddbValue, op string, a, b ddbValue) bool {
	switch op {
	case "=":
		return ddbCompare(sv, a) == 0
	case "<":
		return ddbCompare(sv, a) < 0
	case "<=":
		return ddbCompare(sv, a) <= 0
	case ">":
		return ddbCompare(sv, a) > 0
	case ">=":
		return ddbCompare(sv, a) >= 0
	case "BETWEEN":
		return ddbCompare(sv, a) >= 0 && ddbCompare(sv, b) <= 0
	case "BEGINS_WITH":
		return strings.HasPrefix(scalarString(sv), scalarString(a))
	}
	return true
}

// splitKeyConditions splits a KeyConditionExpression into conditions on
// top-level " AND " boundaries, keeping BETWEEN ... AND ... together.
func splitKeyConditions(expr string) []string {
	var conds []string
	rest := expr
	for {
		upper := strings.ToUpper(rest)
		i := strings.Index(upper, " AND ")
		if i < 0 {
			conds = append(conds, rest)
			break
		}
		head := rest[:i]
		if strings.Contains(strings.ToUpper(head), " BETWEEN ") {
			// The AND belongs to the BETWEEN clause; keep scanning after it.
			if j := strings.Index(strings.ToUpper(rest[i+5:]), " AND "); j >= 0 {
				conds = append(conds, rest[:i+5+j])
				rest = rest[i+5+j+5:]
				continue
			}
			conds = append(conds, rest)
			break
		}
		conds = append(conds, head)
		rest = rest[i+5:]
	}
	return conds
}

type storedItem struct {
	pk   string
	item ddbItem
}

func (s *dynamodbService) itemsForHash(ctx context.Context, table, hash string) ([]storedItem, error) {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT pk, item FROM aws_dynamodb_items WHERE workspace = ? AND table_name = ? AND hash = ?`), workspacectx.From(ctx), table, hash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedItem
	for rows.Next() {
		var si storedItem
		var ij string
		if err := rows.Scan(&si.pk, &ij); err != nil {
			return nil, err
		}
		unmarshalJSON(ij, &si.item)
		out = append(out, si)
	}
	return out, rows.Err()
}

func (s *dynamodbService) scan(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	table := str(req["TableName"])
	if s.tableMeta(ctx, table) == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Cannot do operations on a non-existent table")
		return
	}
	limit := intOf(req["Limit"])
	if limit <= 0 {
		limit = 1 << 20
	}
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT item FROM aws_dynamodb_items WHERE workspace = ? AND table_name = ? ORDER BY pk`), workspacectx.From(ctx), table)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	defer rows.Close()
	var items []ddbItem
	total := 0
	for rows.Next() {
		var ij string
		rows.Scan(&ij)
		total++
		if len(items) < limit {
			var it ddbItem
			unmarshalJSON(ij, &it)
			items = append(items, it)
		}
	}
	if items == nil {
		items = []ddbItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"Items": items, "Count": len(items), "ScannedCount": total,
	})
}

func (s *dynamodbService) updateItem(ctx context.Context, w http.ResponseWriter, req map[string]any) {
	table := str(req["TableName"])
	meta := s.tableMeta(ctx, table)
	if meta == nil {
		jsonError(w, http.StatusBadRequest, "ResourceNotFoundException", "Cannot do operations on a non-existent table")
		return
	}
	key := asItem(req["Key"])
	pk := itemPK(meta, key)
	var itemJSON string
	err := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT item FROM aws_dynamodb_items WHERE workspace = ? AND table_name = ? AND pk = ?`), workspacectx.From(ctx), table, pk).Scan(&itemJSON)
	item := ddbItem{}
	if err == nil {
		unmarshalJSON(itemJSON, &item)
	} else {
		// Upsert semantics: start from the key attributes.
		for k, v := range key {
			item[k] = v
		}
	}

	names, _ := req["ExpressionAttributeNames"].(map[string]any)
	values := exprValues(req)
	expr := str(req["UpdateExpression"])
	upper := strings.ToUpper(expr)
	if strings.HasPrefix(upper, "SET ") {
		setExpr := expr[4:]
		// Strip any trailing clause (REMOVE etc.) — only basic SET is required.
		for _, clause := range []string{" REMOVE ", " ADD ", " DELETE "} {
			if i := strings.Index(strings.ToUpper(setExpr), clause); i >= 0 {
				setExpr = setExpr[:i]
			}
		}
		for _, assign := range strings.Split(setExpr, ",") {
			parts := strings.SplitN(assign, "=", 2)
			if len(parts) != 2 {
				continue
			}
			attr := resolveAttrName(parts[0], names)
			tok := strings.TrimSpace(parts[1])
			if v, ok := values[tok]; ok {
				item[attr] = v
			}
		}
	} else if strings.HasPrefix(upper, "REMOVE ") {
		for _, a := range strings.Split(expr[7:], ",") {
			delete(item, resolveAttrName(a, names))
		}
	} else if expr != "" {
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported UpdateExpression")
		return
	}

	ij, _ := marshalJSON(item)
	_, err = s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_dynamodb_items (workspace, table_name, pk, hash, sort_key, item, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, table_name, pk) DO UPDATE SET item=excluded.item, updated_at=excluded.updated_at`),
		workspacectx.From(ctx), table, pk, typedJSON(item[meta.hashAttr()]), typedJSON(item[meta.rangeAttr()]), ij, s.nowTS(ctx), s.nowTS(ctx))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	ret := str(req["ReturnValues"])
	if ret == "ALL_NEW" {
		writeJSON(w, http.StatusOK, map[string]any{"Attributes": item})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
