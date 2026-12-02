package aws

// WAFv2 emulates the AWS JSON control plane for Web ACLs, IP sets, rule
// groups, resource associations, and tags. Lock tokens are rotated on every
// update and enforced on update/delete operations like AWS.

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

type wafv2Service struct{ svc }

func newWAFv2(d gateway.Deps) gateway.Service { return &wafv2Service{svc{deps: d}} }

func (s *wafv2Service) Provider() string { return "aws" }
func (s *wafv2Service) Name() string     { return "wafv2" }
func (s *wafv2Service) Migrations() []db.Migration {
	return nil
}

func (s *wafv2Service) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("POST /", s.serve)
}

func (s *wafv2Service) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		s.wafError(w, http.StatusBadRequest, "WAFInvalidParameterException", "invalid JSON body: "+err.Error())
		return
	}
	switch targetOp(r) {
	case "CreateWebACL":
		s.createResource(r.Context(), w, body, "web_acl", "WebACL", "Summary")
	case "GetWebACL":
		s.getResource(r.Context(), w, body, "web_acl", "WebACL")
	case "UpdateWebACL":
		s.updateResource(r.Context(), w, body, "web_acl", "WebACL")
	case "DeleteWebACL":
		s.deleteResource(r.Context(), w, body, "web_acl")
	case "ListWebACLs":
		s.listResources(r.Context(), w, body, "web_acl", "WebACLs")
	case "CreateIPSet":
		s.createResource(r.Context(), w, body, "ip_set", "IPSet", "Summary")
	case "GetIPSet":
		s.getResource(r.Context(), w, body, "ip_set", "IPSet")
	case "UpdateIPSet":
		s.updateResource(r.Context(), w, body, "ip_set", "IPSet")
	case "DeleteIPSet":
		s.deleteResource(r.Context(), w, body, "ip_set")
	case "ListIPSets":
		s.listResources(r.Context(), w, body, "ip_set", "IPSets")
	case "CreateRuleGroup":
		s.createResource(r.Context(), w, body, "rule_group", "RuleGroup", "Summary")
	case "GetRuleGroup":
		s.getResource(r.Context(), w, body, "rule_group", "RuleGroup")
	case "UpdateRuleGroup":
		s.updateResource(r.Context(), w, body, "rule_group", "RuleGroup")
	case "DeleteRuleGroup":
		s.deleteResource(r.Context(), w, body, "rule_group")
	case "ListRuleGroups":
		s.listResources(r.Context(), w, body, "rule_group", "RuleGroups")
	case "AssociateWebACL":
		s.associateWebACL(r.Context(), w, body)
	case "DisassociateWebACL":
		s.disassociateWebACL(r.Context(), w, body)
	case "GetWebACLForResource":
		s.getWebACLForResource(r.Context(), w, body)
	case "ListResourcesForWebACL":
		s.listResourcesForWebACL(r.Context(), w, body)
	case "TagResource":
		s.tagResource(r.Context(), w, body, true)
	case "UntagResource":
		s.tagResource(r.Context(), w, body, false)
	case "ListTagsForResource":
		s.listTags(r.Context(), w, body)
	case "CheckCapacity":
		rules, _ := body["Rules"].([]any)
		capacity := len(rules)
		if capacity < 1 {
			capacity = 1
		}
		writeJSON(w, http.StatusOK, map[string]any{"Capacity": capacity})
	case "DescribeManagedRuleGroup":
		writeJSON(w, http.StatusOK, map[string]any{
			"Capacity": 100, "LabelNamespace": "awswaf:managed:aws:nimbus:", "Rules": []any{},
		})
	default:
		s.wafError(w, http.StatusBadRequest, "WAFInvalidOperationException", "unknown or unsupported WAFv2 operation: "+targetOp(r))
	}
}

func (s *wafv2Service) wafError(w http.ResponseWriter, status int, typ, message string) {
	jsonError(w, status, typ, message)
}

func wafScope(body map[string]any) string {
	scope := strings.ToUpper(stringOr(body["Scope"], "REGIONAL"))
	if scope != "CLOUDFRONT" {
		return "REGIONAL"
	}
	return scope
}

func wafResourceKind(typ string) string {
	switch typ {
	case "web_acl":
		return "webacl"
	case "ip_set":
		return "ipset"
	case "rule_group":
		return "rulegroup"
	default:
		return typ
	}
}

func wafStorageName(scope, name string) string { return strings.ToLower(scope) + ":" + name }

func (s *wafv2Service) wafARN(typ, scope, name, id string) string {
	region := s.region()
	prefix := "regional"
	if scope == "CLOUDFRONT" {
		region, prefix = "us-east-1", "global"
	}
	return arn("wafv2", region, prefix+"/"+wafResourceKind(typ)+"/"+name+"/"+id)
}

func (s *wafv2Service) createResource(ctx context.Context, w http.ResponseWriter, body map[string]any, typ, responseKey, summaryKey string) {
	name, _ := body["Name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		s.wafError(w, http.StatusBadRequest, "WAFInvalidParameterException", "Name is required")
		return
	}
	scope := wafScope(body)
	storageName := wafStorageName(scope, name)
	if row, _, err := s.controlPlaneResource(ctx, "wafv2", typ, storageName); err != nil {
		s.wafError(w, http.StatusInternalServerError, "WAFInternalErrorException", err.Error())
		return
	} else if row != nil {
		s.wafError(w, http.StatusBadRequest, "WAFDuplicateItemException", responseKey+" already exists: "+name)
		return
	}
	id, lock := uuid4(), uuid4()
	resource := map[string]any{}
	for key, value := range body {
		resource[key] = value
	}
	resource["Name"], resource["Id"], resource["ARN"], resource["LockToken"] = name, id, s.wafARN(typ, scope, name, id), lock
	resource["Scope"] = scope
	resource["Description"] = stringOr(body["Description"], "")
	resource["Capacity"] = maxInt(1, len(valueSlice(body["Rules"])))
	if _, ok := resource["Rules"]; !ok {
		resource["Rules"] = []any{}
	}
	if _, ok := resource["VisibilityConfig"]; !ok {
		resource["VisibilityConfig"] = map[string]any{
			"CloudWatchMetricsEnabled": false, "MetricName": "nimbus-" + name, "SampledRequestsEnabled": false,
		}
	}
	s.register(ctx, "wafv2", typ, storageName, scopeRegion(scope, s.region()), resource)
	summary := wafSummary(resource)
	if typ == "web_acl" {
		writeJSON(w, http.StatusOK, map[string]any{summaryKey: summary})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{summaryKey: summary})
}

func scopeRegion(scope, defaultRegion string) string {
	if scope == "CLOUDFRONT" {
		return "us-east-1"
	}
	return defaultRegion
}

func wafSummary(resource map[string]any) map[string]any {
	return map[string]any{
		"Name": resource["Name"], "Id": resource["Id"], "ARN": resource["ARN"],
		"Description": stringOr(resource["Description"], ""), "LockToken": resource["LockToken"],
	}
}

func (s *wafv2Service) findResource(ctx context.Context, body map[string]any, typ string) (*db.Resource, map[string]any, error) {
	name, id, scope := stringOr(body["Name"], ""), stringOr(body["Id"], ""), wafScope(body)
	if name != "" {
		row, attrs, err := s.controlPlaneResource(ctx, "wafv2", typ, wafStorageName(scope, name))
		if row != nil || err != nil {
			return row, attrs, err
		}
	}
	return s.findControlPlaneResource(ctx, "wafv2", typ, func(attrs map[string]any) bool {
		return (id == "" || attrs["Id"] == id) && (scope == "" || attrs["Scope"] == scope)
	})
}

func (s *wafv2Service) getResource(ctx context.Context, w http.ResponseWriter, body map[string]any, typ, responseKey string) {
	_, attrs, err := s.findResource(ctx, body, typ)
	if err != nil {
		s.wafError(w, http.StatusInternalServerError, "WAFInternalErrorException", err.Error())
		return
	}
	if attrs == nil {
		s.wafError(w, http.StatusBadRequest, "WAFNonexistentItemException", responseKey+" does not exist")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{responseKey: attrs, "LockToken": attrs["LockToken"]})
}

func (s *wafv2Service) updateResource(ctx context.Context, w http.ResponseWriter, body map[string]any, typ, responseKey string) {
	row, attrs, err := s.findResource(ctx, body, typ)
	if err != nil {
		s.wafError(w, http.StatusInternalServerError, "WAFInternalErrorException", err.Error())
		return
	}
	if row == nil {
		s.wafError(w, http.StatusBadRequest, "WAFNonexistentItemException", responseKey+" does not exist")
		return
	}
	if token := stringOr(body["LockToken"], ""); token == "" || token != attrs["LockToken"] {
		s.wafError(w, http.StatusBadRequest, "WAFOptimisticLockException", "LockToken is stale or missing")
		return
	}
	for _, key := range []string{"Description", "DefaultAction", "Rules", "VisibilityConfig", "Addresses", "IPAddressVersion", "CustomResponseBodies"} {
		if value, ok := body[key]; ok {
			attrs[key] = value
		}
	}
	attrs["Capacity"] = maxInt(1, len(valueSlice(attrs["Rules"])))
	attrs["LockToken"] = uuid4()
	s.register(ctx, "wafv2", typ, row.Name, row.Region, attrs)
	writeJSON(w, http.StatusOK, map[string]any{"NextLockToken": attrs["LockToken"]})
}

func (s *wafv2Service) deleteResource(ctx context.Context, w http.ResponseWriter, body map[string]any, typ string) {
	row, attrs, err := s.findResource(ctx, body, typ)
	if err != nil {
		s.wafError(w, http.StatusInternalServerError, "WAFInternalErrorException", err.Error())
		return
	}
	if row == nil {
		s.wafError(w, http.StatusBadRequest, "WAFNonexistentItemException", "resource does not exist")
		return
	}
	if token := stringOr(body["LockToken"], ""); token == "" || token != attrs["LockToken"] {
		s.wafError(w, http.StatusBadRequest, "WAFOptimisticLockException", "LockToken is stale or missing")
		return
	}
	if typ == "web_acl" {
		associations, _ := s.controlPlaneRows(ctx, "wafv2", "association")
		for _, association := range associations {
			if controlPlaneAttrs(association)["WebACLArn"] == attrs["ARN"] {
				s.wafError(w, http.StatusBadRequest, "WAFAssociatedItemException", "WebACL is still associated with a resource")
				return
			}
		}
	}
	_ = s.deleteControlPlaneResource(ctx, "wafv2", typ, row.Name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *wafv2Service) listResources(ctx context.Context, w http.ResponseWriter, body map[string]any, typ, responseKey string) {
	rows, err := s.controlPlaneRows(ctx, "wafv2", typ)
	if err != nil {
		s.wafError(w, http.StatusInternalServerError, "WAFInternalErrorException", err.Error())
		return
	}
	scope := wafScope(body)
	out := []any{}
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["Scope"] == scope {
			out = append(out, wafSummary(attrs))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{responseKey: out})
}

func (s *wafv2Service) associateWebACL(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	webACLARN, resourceARN := stringOr(body["WebACLArn"], ""), stringOr(body["ResourceArn"], "")
	if webACLARN == "" || resourceARN == "" {
		s.wafError(w, http.StatusBadRequest, "WAFInvalidParameterException", "WebACLArn and ResourceArn are required")
		return
	}
	_, acl, err := s.findControlPlaneResource(ctx, "wafv2", "web_acl", func(attrs map[string]any) bool { return attrs["ARN"] == webACLARN })
	if err != nil || acl == nil {
		s.wafError(w, http.StatusBadRequest, "WAFNonexistentItemException", "WebACL does not exist")
		return
	}
	// AWS allows one Web ACL per resource; replace an existing association.
	associations, _ := s.controlPlaneRows(ctx, "wafv2", "association")
	for _, row := range associations {
		if controlPlaneAttrs(row)["ResourceArn"] == resourceARN {
			_ = s.deleteControlPlaneResource(ctx, "wafv2", "association", row.Name)
		}
	}
	name := randHex(16)
	association := map[string]any{"WebACLArn": webACLARN, "ResourceArn": resourceARN}
	s.register(ctx, "wafv2", "association", name, s.region(), association)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *wafv2Service) disassociateWebACL(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	resourceARN := stringOr(body["ResourceArn"], "")
	rows, _ := s.controlPlaneRows(ctx, "wafv2", "association")
	for _, row := range rows {
		if controlPlaneAttrs(row)["ResourceArn"] == resourceARN {
			_ = s.deleteControlPlaneResource(ctx, "wafv2", "association", row.Name)
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
	}
	s.wafError(w, http.StatusBadRequest, "WAFNonexistentItemException", "resource has no WebACL association")
}

func (s *wafv2Service) associationForResource(ctx context.Context, resourceARN string) map[string]any {
	rows, _ := s.controlPlaneRows(ctx, "wafv2", "association")
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["ResourceArn"] == resourceARN {
			return attrs
		}
	}
	return nil
}

func (s *wafv2Service) getWebACLForResource(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	association := s.associationForResource(ctx, stringOr(body["ResourceArn"], ""))
	if association == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	_, acl, _ := s.findControlPlaneResource(ctx, "wafv2", "web_acl", func(attrs map[string]any) bool {
		return attrs["ARN"] == association["WebACLArn"]
	})
	writeJSON(w, http.StatusOK, map[string]any{"WebACL": acl})
}

func (s *wafv2Service) listResourcesForWebACL(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	webACLARN := stringOr(body["WebACLArn"], "")
	rows, _ := s.controlPlaneRows(ctx, "wafv2", "association")
	arns := []string{}
	for _, row := range rows {
		attrs := controlPlaneAttrs(row)
		if attrs["WebACLArn"] == webACLARN {
			arns = append(arns, fmt.Sprint(attrs["ResourceArn"]))
		}
	}
	sort.Strings(arns)
	writeJSON(w, http.StatusOK, map[string]any{"ResourceArns": arns})
}

func (s *wafv2Service) wafResourceByARN(ctx context.Context, resourceARN string) (*db.Resource, map[string]any, error) {
	return s.findControlPlaneResource(ctx, "wafv2", "", func(attrs map[string]any) bool { return attrs["ARN"] == resourceARN })
}

func (s *wafv2Service) tagResource(ctx context.Context, w http.ResponseWriter, body map[string]any, add bool) {
	resourceARN := stringOr(body["ResourceARN"], stringOr(body["ResourceArn"], ""))
	row, attrs, err := s.wafResourceByARN(ctx, resourceARN)
	if err != nil || row == nil {
		s.wafError(w, http.StatusBadRequest, "WAFNonexistentItemException", "resource does not exist")
		return
	}
	tags := wafTagSliceToMap(attrs["Tags"])
	if add {
		for key, value := range wafTagSliceToMap(body["Tags"]) {
			tags[key] = value
		}
	} else {
		for _, key := range stringList(body["TagKeys"]) {
			delete(tags, key)
		}
	}
	attrs["Tags"] = wafTagMapToSlice(tags)
	s.register(ctx, "wafv2", row.Type, row.Name, row.Region, attrs)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *wafv2Service) listTags(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	resourceARN := stringOr(body["ResourceARN"], stringOr(body["ResourceArn"], ""))
	_, attrs, _ := s.wafResourceByARN(ctx, resourceARN)
	if attrs == nil {
		s.wafError(w, http.StatusBadRequest, "WAFNonexistentItemException", "resource does not exist")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"TagInfoForResource": map[string]any{
		"ResourceARN": resourceARN, "TagList": valueOr(attrs["Tags"], []any{}),
	}})
}

func wafTagSliceToMap(v any) map[string]string {
	out := map[string]string{}
	for _, item := range valueSlice(v) {
		m, _ := item.(map[string]any)
		key := stringOr(m["Key"], "")
		if key != "" {
			out[key] = stringOr(m["Value"], "")
		}
	}
	return out
}

func wafTagMapToSlice(tags map[string]string) []any {
	keys := make([]string, 0, len(tags))
	for key := range tags {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]any, 0, len(keys))
	for _, key := range keys {
		out = append(out, map[string]any{"Key": key, "Value": tags[key]})
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
