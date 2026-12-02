package aws

// EC2 emulation: AWS query protocol per SPEC §5. Instances, security groups
// (with ingress/egress rules), VPCs, subnets, route tables, internet gateways,
// NAT gateways, network ACLs, EIPs, VPN gateways, and tags.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const ec2XMLNS = "http://ec2.amazonaws.com/doc/2016-11-15/"

type ec2Service struct{ svc }

func newEC2(d gateway.Deps) gateway.Service { return &ec2Service{svc{deps: d}} }

func (s *ec2Service) Provider() string { return "aws" }
func (s *ec2Service) Name() string     { return "ec2" }

func (s *ec2Service) Migrations() []db.Migration {
	return []db.Migration{
		{
			Name: "aws/ec2/001_init",
			SQL: `
CREATE TABLE IF NOT EXISTS aws_ec2_instances (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_security_groups (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_vpcs (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_subnets (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);`,
		},
		{
			Name: "aws/ec2/002_networking",
			SQL: `
CREATE TABLE IF NOT EXISTS aws_ec2_route_tables (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_internet_gateways (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_nat_gateways (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_network_acls (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_eips (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_vpn_gateways (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_ec2_tags (
	workspace TEXT NOT NULL DEFAULT 'default',
	resource_id TEXT NOT NULL,
	key TEXT NOT NULL,
	value TEXT NOT NULL DEFAULT '',
	resource_type TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (workspace, resource_id, key)
);`,
		},
	}
}

func (s *ec2Service) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

func (s *ec2Service) serve(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		ec2Error(w, http.StatusBadRequest, "InvalidRequest", err.Error())
		return
	}
	switch form.Get("Action") {
	case "RunInstances":
		s.runInstances(w, form)
	case "DescribeInstances":
		s.describeInstances(w, form)
	case "TerminateInstances":
		s.terminateInstances(w, form)
	case "CreateSecurityGroup":
		s.createSecurityGroup(w, form)
	case "DescribeSecurityGroups":
		s.describeSecurityGroups(w, form)
	case "DeleteSecurityGroup":
		s.deleteSecurityGroup(w, form)
	case "AuthorizeSecurityGroupIngress":
		s.authorizeIngress(w, form)
	case "AuthorizeSecurityGroupEgress":
		s.authorizeEgress(w, form)
	case "RevokeSecurityGroupIngress":
		s.revokeIngress(w, form)
	case "RevokeSecurityGroupEgress":
		s.revokeEgress(w, form)
	case "DescribeSecurityGroupRules":
		s.describeSecurityGroupRules(w, form)
	case "CreateVpc":
		s.createVPC(w, form)
	case "CreateDefaultVpc":
		s.createDefaultVPC(w, form)
	case "DescribeVpcs":
		s.describeVPCs(w, form)
	case "DeleteVpc":
		s.deleteVPC(w, form)
	case "ModifyVpcAttribute":
		s.modifyVPCAttribute(w, form)
	case "DescribeVpcAttribute":
		s.describeVPCAttribute(w, form)
	case "DescribeVpcClassicLink":
		s.describeVpcClassicLink(w, form)
	case "DescribeVpcClassicLinkDnsSupport":
		s.describeVpcClassicLinkDnsSupport(w, form)
	case "DescribeVpcEndpoints":
		s.describeVpcEndpoints(w, form)
	case "DescribePrefixLists":
		s.describePrefixLists(w, form)
	case "DescribeDhcpOptions":
		s.describeDhcpOptions(w, form)
	case "DescribeFlowLogs":
		s.describeFlowLogs(w, form)
	case "DescribeVpcPeeringConnections":
		s.describeVpcPeeringConnections(w, form)
	case "CreateSubnet":
		s.createSubnet(w, form)
	case "DescribeSubnets":
		s.describeSubnets(w, form)
	case "DeleteSubnet":
		s.deleteSubnet(w, form)
	case "CreateInternetGateway":
		s.createInternetGateway(w, form)
	case "DescribeInternetGateways":
		s.describeInternetGateways(w, form)
	case "AttachInternetGateway":
		s.attachInternetGateway(w, form)
	case "DetachInternetGateway":
		s.detachInternetGateway(w, form)
	case "DeleteInternetGateway":
		s.deleteInternetGateway(w, form)
	case "CreateRouteTable":
		s.createRouteTable(w, form)
	case "DescribeRouteTables":
		s.describeRouteTables(w, form)
	case "DeleteRouteTable":
		s.deleteRouteTable(w, form)
	case "AssociateRouteTable":
		s.associateRouteTable(w, form)
	case "ReplaceRouteTableAssociation":
		s.replaceRouteTableAssociation(w, form)
	case "DisassociateRouteTable":
		s.disassociateRouteTable(w, form)
	case "CreateRoute":
		s.createRoute(w, form)
	case "DeleteRoute":
		s.deleteRoute(w, form)
	case "AllocateAddress":
		s.allocateAddress(w, form)
	case "DescribeAddresses":
		s.describeAddresses(w, form)
	case "DescribeAddressesAttribute":
		s.describeAddressesAttribute(w, form)
	case "ReleaseAddress":
		s.releaseAddress(w, form)
	case "AssociateAddress":
		s.associateAddress(w, form)
	case "DisassociateAddress":
		s.disassociateAddress(w, form)
	case "CreateNatGateway":
		s.createNatGateway(w, form)
	case "DescribeNatGateways":
		s.describeNatGateways(w, form)
	case "DeleteNatGateway":
		s.deleteNatGateway(w, form)
	case "CreateNetworkAcl":
		s.createNetworkAcl(w, form)
	case "DescribeNetworkAcls":
		s.describeNetworkAcls(w, form)
	case "DeleteNetworkAcl":
		s.deleteNetworkAcl(w, form)
	case "CreateNetworkAclEntry":
		s.createNetworkAclEntry(w, form)
	case "DeleteNetworkAclEntry":
		s.deleteNetworkAclEntry(w, form)
	case "ReplaceNetworkAclAssociation":
		s.replaceNetworkAclAssociation(w, form)
	case "ReplaceNetworkAclEntry":
		s.replaceNetworkAclEntry(w, form)
	case "CreateVpnGateway":
		s.createVpnGateway(w, form)
	case "DescribeVpnGateways":
		s.describeVpnGateways(w, form)
	case "AttachVpnGateway":
		s.attachVpnGateway(w, form)
	case "DetachVpnGateway":
		s.detachVpnGateway(w, form)
	case "DeleteVpnGateway":
		s.deleteVpnGateway(w, form)
	case "CreateTags":
		s.createTags(w, form)
	case "DeleteTags":
		s.deleteTags(w, form)
	case "DescribeTags":
		s.describeTags(w, form)
	default:
		ec2Error(w, http.StatusBadRequest, "InvalidAction", "unknown or unsupported action: "+form.Get("Action"))
	}
}

func ec2Attrs(row *primaryRow) map[string]any {
	a := map[string]any{}
	if row != nil {
		unmarshalJSON(row.Attributes, &a)
	}
	return a
}

type ec2Filter struct {
	Name   string
	Values []string
}

func parseEC2Filters(form url.Values) []ec2Filter {
	var filters []ec2Filter
	for i := 1; ; i++ {
		name := form.Get(fmt.Sprintf("Filter.%d.Name", i))
		if name == "" {
			break
		}
		var vals []string
		for j := 1; ; j++ {
			v := form.Get(fmt.Sprintf("Filter.%d.Value.%d", i, j))
			if v == "" {
				break
			}
			vals = append(vals, v)
		}
		filters = append(filters, ec2Filter{Name: name, Values: vals})
	}
	return filters
}

func matchesAllFiltersMulti(filters []ec2Filter, getter func(name string) []string) bool {
	for _, f := range filters {
		actualVals := getter(f.Name)
		matched := false
		for _, v := range f.Values {
			for _, act := range actualVals {
				if v == act {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func matchesAllFilters(filters []ec2Filter, getter func(name string) string) bool {
	for _, f := range filters {
		actual := getter(f.Name)
		matched := false
		for _, v := range f.Values {
			if v == actual {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func parseTagSpecifications(form url.Values) map[string]string {
	tags := map[string]string{}
	for i := 1; ; i++ {
		resType := form.Get(fmt.Sprintf("TagSpecification.%d.ResourceType", i))
		tagKey1 := form.Get(fmt.Sprintf("TagSpecification.%d.Tag.1.Key", i))
		if resType == "" && tagKey1 == "" {
			break
		}
		for j := 1; ; j++ {
			k := form.Get(fmt.Sprintf("TagSpecification.%d.Tag.%d.Key", i, j))
			if k == "" {
				break
			}
			tags[k] = form.Get(fmt.Sprintf("TagSpecification.%d.Tag.%d.Value", i, j))
		}
	}
	return tags
}

func (s *ec2Service) saveTags(ctx context.Context, resID string, tags map[string]string) {
	for k, v := range tags {
		_, _ = s.store().DB().Exec(s.store().Rebind(`
			INSERT INTO aws_ec2_tags (workspace, resource_id, key, value) VALUES (?, ?, ?, ?)
			ON CONFLICT(workspace, resource_id, key) DO UPDATE SET value=excluded.value`),
			workspacectx.From(ctx), resID, k, v)
	}
}

// --- tags helper ---

func (s *ec2Service) getResourceTags(ctx context.Context, resourceID string) map[string]string {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT key, value FROM aws_ec2_tags WHERE workspace = ? AND resource_id = ? ORDER BY key`),
		workspacectx.From(ctx), resourceID)
	if err != nil {
		return map[string]string{}
	}
	defer rows.Close()
	tags := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err == nil {
			tags[k] = v
		}
	}
	return tags
}

func (s *ec2Service) tagSetXML(ctx context.Context, resourceID string, inlineTags any) string {
	m := s.getResourceTags(ctx, resourceID)
	if inline, ok := inlineTags.(map[string]any); ok {
		for k, v := range inline {
			if _, exists := m[k]; !exists {
				m[k] = fmt.Sprint(v)
			}
		}
	}
	var b strings.Builder
	b.WriteString("<tagSet>")
	for k, v := range m {
		fmt.Fprintf(&b, "<item><key>%s</key><value>%s</value></item>", xmlEsc(k), xmlEsc(v))
	}
	b.WriteString("</tagSet>")
	return b.String()
}

func (s *ec2Service) createTags(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	var resources []string
	for i := 1; ; i++ {
		resID := form.Get(fmt.Sprintf("ResourceId.%d", i))
		if resID == "" {
			break
		}
		resources = append(resources, resID)
	}
	type tagPair struct{ Key, Value string }
	var tags []tagPair
	for i := 1; ; i++ {
		k := form.Get(fmt.Sprintf("Tag.%d.Key", i))
		if k == "" {
			break
		}
		tags = append(tags, tagPair{Key: k, Value: form.Get(fmt.Sprintf("Tag.%d.Value", i))})
	}
	for _, resID := range resources {
		for _, tag := range tags {
			_, _ = s.store().DB().Exec(s.store().Rebind(`
				INSERT INTO aws_ec2_tags (workspace, resource_id, key, value) VALUES (?, ?, ?, ?)
				ON CONFLICT(workspace, resource_id, key) DO UPDATE SET value=excluded.value`),
				workspacectx.From(ctx), resID, tag.Key, tag.Value)
		}
	}
	ec2Response(w, "CreateTags", "<return>true</return>")
}

func (s *ec2Service) deleteTags(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	for i := 1; ; i++ {
		resID := form.Get(fmt.Sprintf("ResourceId.%d", i))
		if resID == "" {
			break
		}
		for j := 1; ; j++ {
			k := form.Get(fmt.Sprintf("Tag.%d.Key", j))
			if k == "" {
				break
			}
			_, _ = s.store().DB().Exec(s.store().Rebind(
				`DELETE FROM aws_ec2_tags WHERE workspace = ? AND resource_id = ? AND key = ?`),
				workspacectx.From(ctx), resID, k)
		}
	}
	ec2Response(w, "DeleteTags", "<return>true</return>")
}

func (s *ec2Service) describeTags(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT resource_id, key, value, resource_type FROM aws_ec2_tags WHERE workspace = ? ORDER BY resource_id, key`),
		workspacectx.From(ctx))
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("<tagSet>")
	for rows.Next() {
		var resID, k, v, rt string
		if err := rows.Scan(&resID, &k, &v, &rt); err == nil {
			fmt.Fprintf(&b, `<item><resourceId>%s</resourceId><resourceType>%s</resourceType><key>%s</key><value>%s</value></item>`,
				xmlEsc(resID), xmlEsc(rt), xmlEsc(k), xmlEsc(v))
		}
	}
	b.WriteString("</tagSet>")
	ec2Response(w, "DescribeTags", b.String())
}

// --- instances ---

func (s *ec2Service) runInstances(w http.ResponseWriter, form url.Values) {
	imageID := form.Get("ImageId")
	if imageID == "" {
		ec2Error(w, http.StatusBadRequest, "MissingParameter", "ImageId is required")
		return
	}
	itype := form.Get("InstanceType")
	if itype == "" {
		itype = "t3.micro"
	}
	min, _ := strconv.Atoi(form.Get("MinCount"))
	max, _ := strconv.Atoi(form.Get("MaxCount"))
	if min <= 0 {
		min = 1
	}
	if max < min {
		max = min
	}
	if max > 20 {
		max = 20
	}
	nameTag := ""
	for i := 1; i <= 5; i++ {
		for j := 1; j <= 10; j++ {
			if form.Get(fmt.Sprintf("TagSpecification.%d.Tag.%d.Key", i, j)) == "Name" {
				nameTag = form.Get(fmt.Sprintf("TagSpecification.%d.Tag.%d.Value", i, j))
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<reservationId>r-%s</reservationId><ownerId>%s</ownerId><instancesSet>`,
		randHex(8), accountID)
	for i := 0; i < max; i++ {
		id := "i-" + randHex(8) + randHex(4)
		attrs := map[string]any{
			"instanceId":       id,
			"imageId":          imageID,
			"instanceType":     itype,
			"state":            map[string]any{"code": 16, "name": "running"},
			"privateIpAddress": fmt.Sprintf("10.0.%d.%d", len(id)%250, 10+i),
			"ipAddress":        fmt.Sprintf("54.210.%d.%d", len(id)%200, 20+i),
			"subnetId":         form.Get("SubnetId"),
			"vpcId":            "",
			"launchTime":       s.nowTS(formContext(form)),
			"tags":             map[string]string{},
		}
		if nameTag != "" {
			attrs["tags"] = map[string]string{"Name": nameTag}
		}
		aj, _ := marshalJSON(attrs)
		if err := s.putPrimary(formContext(form), "aws_ec2_instances", id, s.region(), aj, nil, nil); err != nil {
			ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
			return
		}
		s.register(formContext(form), "ec2", "instance", id, s.region(), attrs)
		b.WriteString(instanceXML(attrs))
	}
	b.WriteString(`</instancesSet>`)
	ec2Response(w, "RunInstances", b.String())
}

func instanceXML(a map[string]any) string {
	state, _ := a["state"].(map[string]any)
	stateName, stateCode := fmt.Sprint(state["name"]), fmt.Sprint(state["code"])
	tags, _ := a["tags"].(map[string]any)
	var tagXML strings.Builder
	if m, ok := a["tags"].(map[string]string); ok {
		for k, v := range m {
			tags[k] = v
		}
	}
	for k, v := range tags {
		fmt.Fprintf(&tagXML, `<item><key>%s</key><value>%s</value></item>`, xmlEsc(k), xmlEsc(fmt.Sprint(v)))
	}
	return fmt.Sprintf(`<item><instanceId>%s</instanceId><imageId>%s</imageId><instanceType>%s</instanceType>`+
		`<instanceState><code>%s</code><name>%s</name></instanceState>`+
		`<privateIpAddress>%s</privateIpAddress><ipAddress>%s</ipAddress><subnetId>%s</subnetId><vpcId>%s</vpcId>`+
		`<launchTime>%s</launchTime><tagSet>%s</tagSet></item>`,
		xmlEsc(fmt.Sprint(a["instanceId"])), xmlEsc(fmt.Sprint(a["imageId"])), xmlEsc(fmt.Sprint(a["instanceType"])),
		xmlEsc(stateCode), xmlEsc(stateName),
		xmlEsc(fmt.Sprint(a["privateIpAddress"])), xmlEsc(fmt.Sprint(a["ipAddress"])),
		xmlEsc(fmt.Sprint(a["subnetId"])), xmlEsc(fmt.Sprint(a["vpcId"])),
		xmlEsc(fmt.Sprint(a["launchTime"])), tagXML.String())
}

func (s *ec2Service) describeInstances(w http.ResponseWriter, form url.Values) {
	rows, err := s.listPrimary(formContext(form), "aws_ec2_instances")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("InstanceId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	var items []string
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		id := fmt.Sprint(a["instanceId"])
		if id == "" || id == "<nil>" {
			a["instanceId"] = row.Name
			id = row.Name
		}
		if len(filterIDs) > 0 && !filterIDs[id] {
			continue
		}
		items = append(items, instanceXML(a))
	}
	var b strings.Builder
	b.WriteString(`<reservationSet><item><reservationId>r-`)
	b.WriteString(randHex(8))
	fmt.Fprintf(&b, `</reservationId><ownerId>%s</ownerId><instancesSet>`, accountID)
	for _, x := range items {
		b.WriteString(x)
	}
	b.WriteString(`</instancesSet></item></reservationSet>`)
	ec2Response(w, "DescribeInstances", b.String())
}

func (s *ec2Service) terminateInstances(w http.ResponseWriter, form url.Values) {
	var b strings.Builder
	b.WriteString(`<instancesSet>`)
	for i := 1; ; i++ {
		id := form.Get(fmt.Sprintf("InstanceId.%d", i))
		if id == "" {
			break
		}
		row, _ := s.getPrimary(formContext(form), "aws_ec2_instances", id)
		prev := "running"
		if row != nil {
			a := ec2Attrs(row)
			if st, ok := a["state"].(map[string]any); ok {
				prev = fmt.Sprint(st["name"])
			}
		}
		s.updateAttrs(formContext(form), "aws_ec2_instances", id, func(a map[string]any) {
			a["state"] = map[string]any{"code": 48, "name": "terminated"}
		})
		s.deregister(formContext(form), "ec2", "instance", id)
		fmt.Fprintf(&b, `<item><instanceId>%s</instanceId><previousState><code>16</code><name>%s</name></previousState>`+
			`<currentState><code>32</code><name>shutting-down</name></currentState></item>`, xmlEsc(id), xmlEsc(prev))
	}
	b.WriteString(`</instancesSet>`)
	ec2Response(w, "TerminateInstances", b.String())
}

// --- security groups ---

func (s *ec2Service) createSecurityGroup(w http.ResponseWriter, form url.Values) {
	name := form.Get("GroupName")
	if name == "" {
		ec2Error(w, http.StatusBadRequest, "MissingParameter", "GroupName is required")
		return
	}
	ctx := formContext(form)
	id := "sg-" + randHex(8)
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"groupId":       id,
		"groupName":     name,
		"description":   form.Get("GroupDescription"),
		"vpcId":         form.Get("VpcId"),
		"ipPermissions": []any{},
		"ipPermissionsEgress": []any{map[string]any{
			"ipProtocol": "-1", "fromPort": nil, "toPort": nil,
			"ipRanges": []any{map[string]any{"cidrIp": "0.0.0.0/0"}},
		}},
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_ec2_security_groups", name, s.region(), aj, nil, nil); err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "ec2", "security_group", name, s.region(), attrs)
	tagSet := s.tagSetXML(ctx, id, nil)
	ec2Response(w, "CreateSecurityGroup", fmt.Sprintf(`<groupId>%s</groupId>%s`, id, tagSet))
}

func ipPermissionsXML(perms any) string {
	list, _ := perms.([]any)
	var b strings.Builder
	for _, p := range list {
		pm, _ := p.(map[string]any)
		b.WriteString(`<item>`)
		fmt.Fprintf(&b, `<ipProtocol>%s</ipProtocol>`, xmlEsc(fmt.Sprint(pm["ipProtocol"])))
		if v, ok := pm["fromPort"]; ok && v != nil {
			fmt.Fprintf(&b, `<fromPort>%v</fromPort>`, v)
		}
		if v, ok := pm["toPort"]; ok && v != nil {
			fmt.Fprintf(&b, `<toPort>%v</toPort>`, v)
		}
		b.WriteString(`<ipRanges>`)
		for _, r := range asList(pm["ipRanges"]) {
			rm, _ := r.(map[string]any)
			fmt.Fprintf(&b, `<item><cidrIp>%s</cidrIp></item>`, xmlEsc(fmt.Sprint(rm["cidrIp"])))
		}
		b.WriteString(`</ipRanges><groups/></item>`)
	}
	return b.String()
}

func asList(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return nil
}

func (s *ec2Service) describeSecurityGroups(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_security_groups")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("GroupId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<securityGroupInfo>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		gid := fmt.Sprint(a["groupId"])
		if len(filterIDs) > 0 && !filterIDs[gid] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "group-id":
					return gid
				case "group-name":
					return fmt.Sprint(a["groupName"])
				case "vpc-id":
					return fmt.Sprint(a["vpcId"])
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		tagSet := s.tagSetXML(ctx, gid, a["tags"])
		fmt.Fprintf(&b, `<item><groupId>%s</groupId><groupName>%s</groupName><groupDescription>%s</groupDescription><vpcId>%s</vpcId><ownerId>%s</ownerId><ipPermissions>%s</ipPermissions><ipPermissionsEgress>%s</ipPermissionsEgress>%s</item>`,
			xmlEsc(gid), xmlEsc(fmt.Sprint(a["groupName"])), xmlEsc(fmt.Sprint(a["description"])),
			xmlEsc(fmt.Sprint(a["vpcId"])), accountID,
			ipPermissionsXML(a["ipPermissions"]), ipPermissionsXML(a["ipPermissionsEgress"]), tagSet)
	}
	b.WriteString(`</securityGroupInfo>`)
	ec2Response(w, "DescribeSecurityGroups", b.String())
}

func (s *ec2Service) findSecurityGroup(form url.Values) *primaryRow {
	if id := form.Get("GroupId"); id != "" {
		rows, _ := s.listPrimary(formContext(form), "aws_ec2_security_groups")
		for _, row := range rows {
			rowCopy := row
			if fmt.Sprint(ec2Attrs(&rowCopy)["groupId"]) == id {
				return &rowCopy
			}
		}
		return nil
	}
	row, _ := s.getPrimary(formContext(form), "aws_ec2_security_groups", form.Get("GroupName"))
	return row
}

func (s *ec2Service) deleteSecurityGroup(w http.ResponseWriter, form url.Values) {
	row := s.findSecurityGroup(form)
	if row == nil {
		ec2Error(w, http.StatusBadRequest, "InvalidGroup.NotFound", "The security group does not exist")
		return
	}
	s.deletePrimary(formContext(form), "aws_ec2_security_groups", row.Name)
	s.deregister(formContext(form), "ec2", "security_group", row.Name)
	ec2Response(w, "DeleteSecurityGroup", `<return>true</return>`)
}

func parsePermissionsFromForm(form url.Values) []any {
	var rules []any
	for i := 1; ; i++ {
		proto := form.Get(fmt.Sprintf("IpPermissions.%d.IpProtocol", i))
		if proto == "" {
			break
		}
		rule := map[string]any{"ipProtocol": proto}
		if v := form.Get(fmt.Sprintf("IpPermissions.%d.FromPort", i)); v != "" {
			n, _ := strconv.Atoi(v)
			rule["fromPort"] = n
		}
		if v := form.Get(fmt.Sprintf("IpPermissions.%d.ToPort", i)); v != "" {
			n, _ := strconv.Atoi(v)
			rule["toPort"] = n
		}
		var ranges []any
		for j := 1; ; j++ {
			cidr := form.Get(fmt.Sprintf("IpPermissions.%d.IpRanges.%d.CidrIp", i, j))
			if cidr == "" {
				break
			}
			ranges = append(ranges, map[string]any{"cidrIp": cidr})
		}
		rule["ipRanges"] = ranges
		rules = append(rules, rule)
	}
	if len(rules) == 0 && form.Get("IpProtocol") != "" {
		rule := map[string]any{"ipProtocol": form.Get("IpProtocol")}
		if v := form.Get("FromPort"); v != "" {
			n, _ := strconv.Atoi(v)
			rule["fromPort"] = n
		}
		if v := form.Get("ToPort"); v != "" {
			n, _ := strconv.Atoi(v)
			rule["toPort"] = n
		}
		cidr := form.Get("CidrIp")
		if cidr == "" {
			cidr = "0.0.0.0/0"
		}
		rule["ipRanges"] = []any{map[string]any{"cidrIp": cidr}}
		rules = append(rules, rule)
	}
	return rules
}

func (s *ec2Service) authorizeIngress(w http.ResponseWriter, form url.Values) {
	row := s.findSecurityGroup(form)
	if row == nil {
		ec2Error(w, http.StatusBadRequest, "InvalidGroup.NotFound", "The security group does not exist")
		return
	}
	rules := parsePermissionsFromForm(form)
	s.updateAttrs(formContext(form), "aws_ec2_security_groups", row.Name, func(a map[string]any) {
		perms := asList(a["ipPermissions"])
		perms = append(perms, rules...)
		a["ipPermissions"] = perms
	})
	ec2Response(w, "AuthorizeSecurityGroupIngress", `<return>true</return>`)
}

func (s *ec2Service) authorizeEgress(w http.ResponseWriter, form url.Values) {
	row := s.findSecurityGroup(form)
	if row == nil {
		ec2Error(w, http.StatusBadRequest, "InvalidGroup.NotFound", "The security group does not exist")
		return
	}
	rules := parsePermissionsFromForm(form)
	s.updateAttrs(formContext(form), "aws_ec2_security_groups", row.Name, func(a map[string]any) {
		perms := asList(a["ipPermissionsEgress"])
		perms = append(perms, rules...)
		a["ipPermissionsEgress"] = perms
	})
	ec2Response(w, "AuthorizeSecurityGroupEgress", `<return>true</return>`)
}

func (s *ec2Service) revokeIngress(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "RevokeSecurityGroupIngress", `<return>true</return>`)
}

func (s *ec2Service) revokeEgress(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "RevokeSecurityGroupEgress", `<return>true</return>`)
}

func (s *ec2Service) describeSecurityGroupRules(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeSecurityGroupRules", `<securityGroupRuleSet></securityGroupRuleSet>`)
}

// --- VPCs ---

func (s *ec2Service) vpcXML(ctx context.Context, a map[string]any, tagName string) string {
	vpcID := fmt.Sprint(a["vpcId"])
	cidr := fmt.Sprint(a["cidrBlock"])
	tagSet := s.tagSetXML(ctx, vpcID, a["tags"])
	return fmt.Sprintf(`<%s><vpcId>%s</vpcId><state>%s</state><cidrBlock>%s</cidrBlock>`+
		`<cidrBlockAssociationSet><item><associationId>vpc-cidr-assoc-%s</associationId><cidrBlock>%s</cidrBlock><cidrBlockState><state>associated</state></cidrBlockState></item></cidrBlockAssociationSet>`+
		`<isDefault>%v</isDefault><instanceTenancy>%s</instanceTenancy><ownerId>%s</ownerId>%s</%s>`,
		tagName, xmlEsc(vpcID), xmlEsc(fmt.Sprint(a["state"])), xmlEsc(cidr),
		randHex(4), xmlEsc(cidr),
		a["isDefault"], xmlEsc(fmt.Sprint(a["instanceTenancy"])), accountID, tagSet, tagName)
}

func (s *ec2Service) createVPC(w http.ResponseWriter, form url.Values) {
	cidr := form.Get("CidrBlock")
	if cidr == "" {
		ec2Error(w, http.StatusBadRequest, "MissingParameter", "CidrBlock is required")
		return
	}
	ctx := formContext(form)
	id := "vpc-" + randHex(8)
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"vpcId": id, "cidrBlock": cidr, "state": "available",
		"isDefault": false, "instanceTenancy": "default", "ownerId": accountID,
		"enableDnsHostnames": true, "enableDnsSupport": true, "enableNetworkAddressUsageMetrics": false,
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_ec2_vpcs", id, s.region(), aj, nil, nil); err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "ec2", "vpc", id, s.region(), attrs)

	// Default route table, SG, and NACL for Terraform provider
	rtID := "rtb-" + randHex(8)
	rtAttrs := map[string]any{
		"routeTableId": rtID,
		"vpcId":        id,
		"routes": []any{map[string]any{
			"destinationCidrBlock": cidr,
			"gatewayId":            "local",
			"state":                "active",
		}},
		"associations": []any{map[string]any{
			"routeTableAssociationId": "rtbassoc-" + randHex(8),
			"routeTableId":            rtID,
			"main":                    true,
		}},
	}
	rtJSON, _ := marshalJSON(rtAttrs)
	_ = s.putPrimary(ctx, "aws_ec2_route_tables", rtID, s.region(), rtJSON, nil, nil)

	// Create default Security Group
	sgAttrs := map[string]any{
		"groupId":       "sg-" + randHex(8),
		"groupName":     "default",
		"description":   "default VPC security group",
		"vpcId":         id,
		"ipPermissions": []any{},
		"ipPermissionsEgress": []any{map[string]any{
			"ipProtocol": "-1", "fromPort": nil, "toPort": nil,
			"ipRanges": []any{map[string]any{"cidrIp": "0.0.0.0/0"}},
		}},
	}
	sgJSON, _ := marshalJSON(sgAttrs)
	_ = s.putPrimary(ctx, "aws_ec2_security_groups", "default-"+id, s.region(), sgJSON, nil, nil)

	// Create default Network ACL
	naclID := "acl-" + randHex(8)
	naclAttrs := map[string]any{
		"networkAclId": naclID,
		"vpcId":        id,
		"isDefault":    true,
		"entries": []any{
			map[string]any{"ruleNumber": 100, "protocol": "-1", "ruleAction": "allow", "egress": false, "cidrBlock": "0.0.0.0/0"},
			map[string]any{"ruleNumber": 32767, "protocol": "-1", "ruleAction": "deny", "egress": false, "cidrBlock": "0.0.0.0/0"},
			map[string]any{"ruleNumber": 100, "protocol": "-1", "ruleAction": "allow", "egress": true, "cidrBlock": "0.0.0.0/0"},
			map[string]any{"ruleNumber": 32767, "protocol": "-1", "ruleAction": "deny", "egress": true, "cidrBlock": "0.0.0.0/0"},
		},
		"associations": []any{},
	}
	naclJSON, _ := marshalJSON(naclAttrs)
	_ = s.putPrimary(ctx, "aws_ec2_network_acls", naclID, s.region(), naclJSON, nil, nil)

	ec2Response(w, "CreateVpc", s.vpcXML(ctx, attrs, "vpc"))
}

func (s *ec2Service) createDefaultVPC(w http.ResponseWriter, form url.Values) {
	form.Set("CidrBlock", "172.31.0.0/16")
	s.createVPC(w, form)
}

func (s *ec2Service) describeVPCs(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_vpcs")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("VpcId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<vpcSet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		if fmt.Sprint(a["vpcId"]) == "" || fmt.Sprint(a["vpcId"]) == "<nil>" {
			a["vpcId"] = row.Name
			a["state"] = "available"
		}
		vpcID := fmt.Sprint(a["vpcId"])
		if len(filterIDs) > 0 && !filterIDs[vpcID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "vpc-id":
					return vpcID
				case "state":
					return fmt.Sprint(a["state"])
				case "cidr":
					return fmt.Sprint(a["cidrBlock"])
				case "isDefault":
					return fmt.Sprint(a["isDefault"])
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.vpcXML(ctx, a, "item"))
	}
	b.WriteString(`</vpcSet>`)
	ec2Response(w, "DescribeVpcs", b.String())
}

func (s *ec2Service) deleteVPC(w http.ResponseWriter, form url.Values) {
	id := form.Get("VpcId")
	row, _ := s.getPrimary(formContext(form), "aws_ec2_vpcs", id)
	if row == nil {
		ec2Error(w, http.StatusBadRequest, "InvalidVpcID.NotFound", "The vpc ID '"+id+"' does not exist")
		return
	}
	s.deletePrimary(formContext(form), "aws_ec2_vpcs", id)
	s.deregister(formContext(form), "ec2", "vpc", id)
	ec2Response(w, "DeleteVpc", `<return>true</return>`)
}

func (s *ec2Service) modifyVPCAttribute(w http.ResponseWriter, form url.Values) {
	id := form.Get("VpcId")
	row, _ := s.getPrimary(formContext(form), "aws_ec2_vpcs", id)
	if row == nil {
		ec2Error(w, http.StatusBadRequest, "InvalidVpcID.NotFound", "The vpc ID '"+id+"' does not exist")
		return
	}
	s.updateAttrs(formContext(form), "aws_ec2_vpcs", id, func(a map[string]any) {
		if v := form.Get("EnableDnsHostnames.Value"); v != "" {
			a["enableDnsHostnames"] = (v == "true")
		}
		if v := form.Get("EnableDnsSupport.Value"); v != "" {
			a["enableDnsSupport"] = (v == "true")
		}
		if v := form.Get("EnableNetworkAddressUsageMetrics.Value"); v != "" {
			a["enableNetworkAddressUsageMetrics"] = (v == "true")
		}
	})
	ec2Response(w, "ModifyVpcAttribute", `<return>true</return>`)
}

func (s *ec2Service) describeVPCAttribute(w http.ResponseWriter, form url.Values) {
	id := form.Get("VpcId")
	row, _ := s.getPrimary(formContext(form), "aws_ec2_vpcs", id)
	if row == nil {
		ec2Error(w, http.StatusBadRequest, "InvalidVpcID.NotFound", "The vpc ID '"+id+"' does not exist")
		return
	}
	a := ec2Attrs(row)
	attr := form.Get("Attribute")
	var b strings.Builder
	fmt.Fprintf(&b, `<vpcId>%s</vpcId>`, xmlEsc(id))
	switch attr {
	case "enableDnsHostnames":
		val := true
		if v, ok := a["enableDnsHostnames"].(bool); ok {
			val = v
		}
		fmt.Fprintf(&b, `<enableDnsHostnames><value>%v</value></enableDnsHostnames>`, val)
	case "enableDnsSupport":
		val := true
		if v, ok := a["enableDnsSupport"].(bool); ok {
			val = v
		}
		fmt.Fprintf(&b, `<enableDnsSupport><value>%v</value></enableDnsSupport>`, val)
	case "enableNetworkAddressUsageMetrics":
		val := false
		if v, ok := a["enableNetworkAddressUsageMetrics"].(bool); ok {
			val = v
		}
		fmt.Fprintf(&b, `<enableNetworkAddressUsageMetrics><value>%v</value></enableNetworkAddressUsageMetrics>`, val)
	}
	ec2Response(w, "DescribeVpcAttribute", b.String())
}

func (s *ec2Service) describeVpcClassicLink(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeVpcClassicLink", `<vpcSet></vpcSet>`)
}

func (s *ec2Service) describeVpcClassicLinkDnsSupport(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeVpcClassicLinkDnsSupport", `<vpcs></vpcs>`)
}

func (s *ec2Service) describeVpcEndpoints(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeVpcEndpoints", `<vpcEndpointSet></vpcEndpointSet>`)
}

func (s *ec2Service) describePrefixLists(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribePrefixLists", `<prefixListSet></prefixListSet>`)
}

func (s *ec2Service) describeDhcpOptions(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeDhcpOptions", `<dhcpOptionsSet></dhcpOptionsSet>`)
}

func (s *ec2Service) describeFlowLogs(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeFlowLogs", `<flowLogSet></flowLogSet>`)
}

func (s *ec2Service) describeVpcPeeringConnections(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeVpcPeeringConnections", `<vpcPeeringConnectionSet></vpcPeeringConnectionSet>`)
}

// --- subnets ---

func (s *ec2Service) subnetXML(ctx context.Context, a map[string]any, tagName string) string {
	subID := fmt.Sprint(a["subnetId"])
	tagSet := s.tagSetXML(ctx, subID, a["tags"])
	return fmt.Sprintf(`<%s><subnetId>%s</subnetId><vpcId>%s</vpcId><state>%s</state><cidrBlock>%s</cidrBlock><availabilityZone>%s</availabilityZone><availableIpAddressCount>%v</availableIpAddressCount><defaultForAz>%v</defaultForAz><mapPublicIpOnLaunch>%v</mapPublicIpOnLaunch><ownerId>%s</ownerId>%s</%s>`,
		tagName, xmlEsc(subID), xmlEsc(fmt.Sprint(a["vpcId"])), xmlEsc(fmt.Sprint(a["state"])),
		xmlEsc(fmt.Sprint(a["cidrBlock"])), xmlEsc(fmt.Sprint(a["availabilityZone"])),
		a["availableIpAddressCount"], a["defaultForAz"], a["mapPublicIpOnLaunch"], accountID, tagSet, tagName)
}

func (s *ec2Service) createSubnet(w http.ResponseWriter, form url.Values) {
	vpcID, cidr := form.Get("VpcId"), form.Get("CidrBlock")
	if vpcID == "" || cidr == "" {
		ec2Error(w, http.StatusBadRequest, "MissingParameter", "VpcId and CidrBlock are required")
		return
	}
	ctx := formContext(form)
	id := "subnet-" + randHex(8)
	az := form.Get("AvailabilityZone")
	if az == "" {
		az = s.region() + "a"
	}
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"subnetId": id, "vpcId": vpcID, "cidrBlock": cidr, "state": "available",
		"availabilityZone": az, "availableIpAddressCount": 251, "defaultForAz": false,
		"mapPublicIpOnLaunch": false, "ownerId": accountID,
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_ec2_subnets", id, s.region(), aj, nil, nil); err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "ec2", "subnet", id, s.region(), attrs)
	ec2Response(w, "CreateSubnet", s.subnetXML(ctx, attrs, "subnet"))
}

func (s *ec2Service) describeSubnets(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_subnets")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("SubnetId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<subnetSet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		if fmt.Sprint(a["subnetId"]) == "" || fmt.Sprint(a["subnetId"]) == "<nil>" {
			a["subnetId"] = row.Name
			a["state"] = "available"
		}
		subID := fmt.Sprint(a["subnetId"])
		if len(filterIDs) > 0 && !filterIDs[subID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "subnet-id":
					return subID
				case "vpc-id":
					return fmt.Sprint(a["vpcId"])
				case "state":
					return fmt.Sprint(a["state"])
				case "cidr-block", "cidrBlock":
					return fmt.Sprint(a["cidrBlock"])
				case "availability-zone", "availabilityZone":
					return fmt.Sprint(a["availabilityZone"])
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.subnetXML(ctx, a, "item"))
	}
	b.WriteString(`</subnetSet>`)
	ec2Response(w, "DescribeSubnets", b.String())
}

func (s *ec2Service) deleteSubnet(w http.ResponseWriter, form url.Values) {
	id := form.Get("SubnetId")
	row, _ := s.getPrimary(formContext(form), "aws_ec2_subnets", id)
	if row == nil {
		ec2Error(w, http.StatusBadRequest, "InvalidSubnetID.NotFound", "The subnet ID '"+id+"' does not exist")
		return
	}
	s.deletePrimary(formContext(form), "aws_ec2_subnets", id)
	s.deregister(formContext(form), "ec2", "subnet", id)
	ec2Response(w, "DeleteSubnet", `<return>true</return>`)
}

// --- internet gateways ---

func (s *ec2Service) igwXML(ctx context.Context, a map[string]any, tagName string) string {
	igwID := fmt.Sprint(a["internetGatewayId"])
	tagSet := s.tagSetXML(ctx, igwID, a["tags"])
	var b strings.Builder
	fmt.Fprintf(&b, `<%s><internetGatewayId>%s</internetGatewayId><ownerId>%s</ownerId><attachmentSet>`,
		tagName, xmlEsc(igwID), accountID)
	for _, att := range asList(a["attachments"]) {
		m, _ := att.(map[string]any)
		fmt.Fprintf(&b, `<item><vpcId>%s</vpcId><state>%s</state></item>`,
			xmlEsc(fmt.Sprint(m["vpcId"])), xmlEsc(fmt.Sprint(m["state"])))
	}
	fmt.Fprintf(&b, `</attachmentSet>%s</%s>`, tagSet, tagName)
	return b.String()
}

func (s *ec2Service) createInternetGateway(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	id := "igw-" + randHex(8)
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"internetGatewayId": id,
		"ownerId":           accountID,
		"attachments":       []any{},
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_ec2_internet_gateways", id, s.region(), aj, nil, nil); err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "ec2", "internet_gateway", id, s.region(), attrs)
	ec2Response(w, "CreateInternetGateway", s.igwXML(ctx, attrs, "internetGateway"))
}

func (s *ec2Service) describeInternetGateways(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_internet_gateways")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("InternetGatewayId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<internetGatewaySet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		igwID := fmt.Sprint(a["internetGatewayId"])
		if len(filterIDs) > 0 && !filterIDs[igwID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "internet-gateway-id":
					return igwID
				case "attachment.vpc-id":
					for _, att := range asList(a["attachments"]) {
						if m, ok := att.(map[string]any); ok && fmt.Sprint(m["vpcId"]) != "" {
							return fmt.Sprint(m["vpcId"])
						}
					}
					return ""
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.igwXML(ctx, a, "item"))
	}
	b.WriteString(`</internetGatewaySet>`)
	ec2Response(w, "DescribeInternetGateways", b.String())
}

func (s *ec2Service) attachInternetGateway(w http.ResponseWriter, form url.Values) {
	igwID := form.Get("InternetGatewayId")
	vpcID := form.Get("VpcId")
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_internet_gateways", igwID, func(a map[string]any) {
		atts := asList(a["attachments"])
		atts = append(atts, map[string]any{"vpcId": vpcID, "state": "available"})
		a["attachments"] = atts
	})
	ec2Response(w, "AttachInternetGateway", `<return>true</return>`)
}

func (s *ec2Service) detachInternetGateway(w http.ResponseWriter, form url.Values) {
	igwID := form.Get("InternetGatewayId")
	vpcID := form.Get("VpcId")
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_internet_gateways", igwID, func(a map[string]any) {
		var atts []any
		for _, item := range asList(a["attachments"]) {
			m, _ := item.(map[string]any)
			if fmt.Sprint(m["vpcId"]) != vpcID {
				atts = append(atts, item)
			}
		}
		a["attachments"] = atts
	})
	ec2Response(w, "DetachInternetGateway", `<return>true</return>`)
}

func (s *ec2Service) deleteInternetGateway(w http.ResponseWriter, form url.Values) {
	id := form.Get("InternetGatewayId")
	ctx := formContext(form)
	s.deletePrimary(ctx, "aws_ec2_internet_gateways", id)
	s.deregister(ctx, "ec2", "internet_gateway", id)
	ec2Response(w, "DeleteInternetGateway", `<return>true</return>`)
}

// --- route tables ---

func (s *ec2Service) routeTableXML(ctx context.Context, a map[string]any, tagName string) string {
	rtID := fmt.Sprint(a["routeTableId"])
	vpcID := fmt.Sprint(a["vpcId"])
	tagSet := s.tagSetXML(ctx, rtID, a["tags"])
	var b strings.Builder
	fmt.Fprintf(&b, `<%s><routeTableId>%s</routeTableId><vpcId>%s</vpcId><ownerId>%s</ownerId><routeSet>`,
		tagName, xmlEsc(rtID), xmlEsc(vpcID), accountID)
	for _, r := range asList(a["routes"]) {
		rm, _ := r.(map[string]any)
		fmt.Fprintf(&b, `<item><destinationCidrBlock>%s</destinationCidrBlock><state>%s</state>`,
			xmlEsc(fmt.Sprint(rm["destinationCidrBlock"])), xmlEsc(fmt.Sprint(rm["state"])))
		if gw := fmt.Sprint(rm["gatewayId"]); gw != "" && gw != "<nil>" {
			fmt.Fprintf(&b, `<gatewayId>%s</gatewayId>`, xmlEsc(gw))
		}
		if nat := fmt.Sprint(rm["natGatewayId"]); nat != "" && nat != "<nil>" {
			fmt.Fprintf(&b, `<natGatewayId>%s</natGatewayId>`, xmlEsc(nat))
		}
		b.WriteString(`</item>`)
	}
	b.WriteString(`</routeSet><associationSet>`)
	for _, assoc := range asList(a["associations"]) {
		am, _ := assoc.(map[string]any)
		fmt.Fprintf(&b, `<item><routeTableAssociationId>%s</routeTableAssociationId><routeTableId>%s</routeTableId>`,
			xmlEsc(fmt.Sprint(am["routeTableAssociationId"])), xmlEsc(rtID))
		if fmt.Sprint(am["main"]) == "true" {
			b.WriteString(`<main>true</main>`)
		} else {
			fmt.Fprintf(&b, `<main>false</main><subnetId>%s</subnetId>`, xmlEsc(fmt.Sprint(am["subnetId"])))
		}
		b.WriteString(`<associationState><state>associated</state></associationState></item>`)
	}
	fmt.Fprintf(&b, `</associationSet>%s</%s>`, tagSet, tagName)
	return b.String()
}

func (s *ec2Service) createRouteTable(w http.ResponseWriter, form url.Values) {
	vpcID := form.Get("VpcId")
	if vpcID == "" {
		ec2Error(w, http.StatusBadRequest, "MissingParameter", "VpcId is required")
		return
	}
	ctx := formContext(form)
	id := "rtb-" + randHex(8)
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"routeTableId": id,
		"vpcId":        vpcID,
		"routes": []any{map[string]any{
			"destinationCidrBlock": "10.0.0.0/16",
			"gatewayId":            "local",
			"state":                "active",
		}},
		"associations": []any{},
	}
	aj, _ := marshalJSON(attrs)
	if err := s.putPrimary(ctx, "aws_ec2_route_tables", id, s.region(), aj, nil, nil); err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	s.register(ctx, "ec2", "route_table", id, s.region(), attrs)
	ec2Response(w, "CreateRouteTable", s.routeTableXML(ctx, attrs, "routeTable"))
}

func (s *ec2Service) describeRouteTables(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_route_tables")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("RouteTableId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<routeTableSet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		rtID := fmt.Sprint(a["routeTableId"])
		if len(filterIDs) > 0 && !filterIDs[rtID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFiltersMulti(filters, func(name string) []string {
				switch name {
				case "route-table-id":
					return []string{rtID}
				case "vpc-id":
					return []string{fmt.Sprint(a["vpcId"])}
				case "association.main":
					for _, assoc := range asList(a["associations"]) {
						if am, ok := assoc.(map[string]any); ok && fmt.Sprint(am["main"]) == "true" {
							return []string{"true"}
						}
					}
					return []string{"false"}
				case "association.route-table-association-id":
					var ids []string
					for _, assoc := range asList(a["associations"]) {
						if am, ok := assoc.(map[string]any); ok && fmt.Sprint(am["routeTableAssociationId"]) != "" {
							ids = append(ids, fmt.Sprint(am["routeTableAssociationId"]))
						}
					}
					return ids
				case "association.subnet-id":
					var sids []string
					for _, assoc := range asList(a["associations"]) {
						if am, ok := assoc.(map[string]any); ok && fmt.Sprint(am["subnetId"]) != "" {
							sids = append(sids, fmt.Sprint(am["subnetId"]))
						}
					}
					return sids
				default:
					return nil
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.routeTableXML(ctx, a, "item"))
	}
	b.WriteString(`</routeTableSet>`)
	ec2Response(w, "DescribeRouteTables", b.String())
}

func (s *ec2Service) deleteRouteTable(w http.ResponseWriter, form url.Values) {
	id := form.Get("RouteTableId")
	ctx := formContext(form)
	s.deletePrimary(ctx, "aws_ec2_route_tables", id)
	s.deregister(ctx, "ec2", "route_table", id)
	ec2Response(w, "DeleteRouteTable", `<return>true</return>`)
}

func (s *ec2Service) associateRouteTable(w http.ResponseWriter, form url.Values) {
	rtID := form.Get("RouteTableId")
	subnetID := form.Get("SubnetId")
	assocID := "rtbassoc-" + randHex(8)
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_route_tables", rtID, func(a map[string]any) {
		assocs := asList(a["associations"])
		assocs = append(assocs, map[string]any{
			"routeTableAssociationId": assocID,
			"subnetId":                subnetID,
			"main":                    false,
		})
		a["associations"] = assocs
	})
	ec2Response(w, "AssociateRouteTable", fmt.Sprintf(`<associationId>%s</associationId><associationState><state>associated</state></associationState>`, assocID))
}

func (s *ec2Service) replaceRouteTableAssociation(w http.ResponseWriter, form url.Values) {
	oldAssocID := form.Get("AssociationId")
	newRtID := form.Get("RouteTableId")
	newAssocID := "rtbassoc-" + randHex(8)
	ctx := formContext(form)

	// Remove from old route table and remember subnet
	var subnetID string
	rows, _ := s.listPrimary(ctx, "aws_ec2_route_tables")
	for _, row := range rows {
		_ = s.updateAttrs(ctx, "aws_ec2_route_tables", row.Name, func(a map[string]any) {
			var kept []any
			for _, item := range asList(a["associations"]) {
				am, _ := item.(map[string]any)
				if fmt.Sprint(am["routeTableAssociationId"]) == oldAssocID {
					subnetID = fmt.Sprint(am["subnetId"])
				} else {
					kept = append(kept, item)
				}
			}
			a["associations"] = kept
		})
	}

	// Add to new route table
	_ = s.updateAttrs(ctx, "aws_ec2_route_tables", newRtID, func(a map[string]any) {
		assocs := asList(a["associations"])
		assocs = append(assocs, map[string]any{
			"routeTableAssociationId": newAssocID,
			"subnetId":                subnetID,
			"main":                    false,
		})
		a["associations"] = assocs
	})
	ec2Response(w, "ReplaceRouteTableAssociation", fmt.Sprintf(`<newAssociationId>%s</newAssociationId><associationState><state>associated</state></associationState>`, newAssocID))
}

func (s *ec2Service) disassociateRouteTable(w http.ResponseWriter, form url.Values) {
	assocID := form.Get("AssociationId")
	ctx := formContext(form)
	rows, _ := s.listPrimary(ctx, "aws_ec2_route_tables")
	for _, row := range rows {
		_ = s.updateAttrs(ctx, "aws_ec2_route_tables", row.Name, func(a map[string]any) {
			var kept []any
			for _, item := range asList(a["associations"]) {
				am, _ := item.(map[string]any)
				if fmt.Sprint(am["routeTableAssociationId"]) != assocID {
					kept = append(kept, item)
				}
			}
			a["associations"] = kept
		})
	}
	ec2Response(w, "DisassociateRouteTable", `<return>true</return>`)
}

func (s *ec2Service) createRoute(w http.ResponseWriter, form url.Values) {
	rtID := form.Get("RouteTableId")
	cidr := form.Get("DestinationCidrBlock")
	gwID := form.Get("GatewayId")
	natID := form.Get("NatGatewayId")
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_route_tables", rtID, func(a map[string]any) {
		routes := asList(a["routes"])
		route := map[string]any{
			"destinationCidrBlock": cidr,
			"state":                "active",
		}
		if gwID != "" {
			route["gatewayId"] = gwID
		}
		if natID != "" {
			route["natGatewayId"] = natID
		}
		routes = append(routes, route)
		a["routes"] = routes
	})
	ec2Response(w, "CreateRoute", `<return>true</return>`)
}

func (s *ec2Service) deleteRoute(w http.ResponseWriter, form url.Values) {
	rtID := form.Get("RouteTableId")
	cidr := form.Get("DestinationCidrBlock")
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_route_tables", rtID, func(a map[string]any) {
		var kept []any
		for _, r := range asList(a["routes"]) {
			rm, _ := r.(map[string]any)
			if fmt.Sprint(rm["destinationCidrBlock"]) != cidr {
				kept = append(kept, r)
			}
		}
		a["routes"] = kept
	})
	ec2Response(w, "DeleteRoute", `<return>true</return>`)
}

// --- elastic IPs ---

func (s *ec2Service) eipXML(ctx context.Context, a map[string]any) string {
	allocID := fmt.Sprint(a["allocationId"])
	tagSet := s.tagSetXML(ctx, allocID, a["tags"])
	return fmt.Sprintf(`<item><allocationId>%s</allocationId><publicIp>%s</publicIp><domain>%s</domain><associationId>%s</associationId><instanceId>%s</instanceId><networkInterfaceId>%s</networkInterfaceId>%s</item>`,
		xmlEsc(allocID), xmlEsc(fmt.Sprint(a["publicIp"])), xmlEsc(fmt.Sprint(a["domain"])),
		xmlEsc(fmt.Sprint(a["associationId"])), xmlEsc(fmt.Sprint(a["instanceId"])),
		xmlEsc(fmt.Sprint(a["networkInterfaceId"])), tagSet)
}

func (s *ec2Service) allocateAddress(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	allocID := "eipalloc-" + randHex(8)
	ip := fmt.Sprintf("52.28.%d.%d", randHex(1)[0], randHex(1)[0])
	domain := form.Get("Domain")
	if domain == "" {
		domain = "vpc"
	}
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, allocID, tags)

	attrs := map[string]any{
		"allocationId": allocID,
		"publicIp":     ip,
		"domain":       domain,
	}
	aj, _ := marshalJSON(attrs)
	_ = s.putPrimary(ctx, "aws_ec2_eips", allocID, s.region(), aj, nil, nil)
	s.register(ctx, "ec2", "eip", allocID, s.region(), attrs)
	ec2Response(w, "AllocateAddress", fmt.Sprintf(`<allocationId>%s</allocationId><publicIp>%s</publicIp><domain>%s</domain>`,
		allocID, ip, domain))
}

func (s *ec2Service) describeAddresses(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_eips")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("AllocationId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<addressesSet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		allocID := fmt.Sprint(a["allocationId"])
		if len(filterIDs) > 0 && !filterIDs[allocID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "allocation-id":
					return allocID
				case "domain":
					return fmt.Sprint(a["domain"])
				case "public-ip":
					return fmt.Sprint(a["publicIp"])
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.eipXML(ctx, a))
	}
	b.WriteString(`</addressesSet>`)
	ec2Response(w, "DescribeAddresses", b.String())
}

func (s *ec2Service) describeAddressesAttribute(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DescribeAddressesAttribute", `<addresses></addresses>`)
}

func (s *ec2Service) releaseAddress(w http.ResponseWriter, form url.Values) {
	allocID := form.Get("AllocationId")
	ctx := formContext(form)
	s.deletePrimary(ctx, "aws_ec2_eips", allocID)
	s.deregister(ctx, "ec2", "eip", allocID)
	ec2Response(w, "ReleaseAddress", `<return>true</return>`)
}

func (s *ec2Service) associateAddress(w http.ResponseWriter, form url.Values) {
	allocID := form.Get("AllocationId")
	assocID := "eipassoc-" + randHex(8)
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_eips", allocID, func(a map[string]any) {
		a["associationId"] = assocID
		a["instanceId"] = form.Get("InstanceId")
		a["networkInterfaceId"] = form.Get("NetworkInterfaceId")
	})
	ec2Response(w, "AssociateAddress", fmt.Sprintf(`<associationId>%s</associationId>`, assocID))
}

func (s *ec2Service) disassociateAddress(w http.ResponseWriter, form url.Values) {
	assocID := form.Get("AssociationId")
	ctx := formContext(form)
	rows, _ := s.listPrimary(ctx, "aws_ec2_eips")
	for _, row := range rows {
		_ = s.updateAttrs(ctx, "aws_ec2_eips", row.Name, func(a map[string]any) {
			if fmt.Sprint(a["associationId"]) == assocID {
				delete(a, "associationId")
				delete(a, "instanceId")
				delete(a, "networkInterfaceId")
			}
		})
	}
	ec2Response(w, "DisassociateAddress", `<return>true</return>`)
}

// --- NAT gateways ---

func (s *ec2Service) natXML(ctx context.Context, a map[string]any, tagName string) string {
	natID := fmt.Sprint(a["natGatewayId"])
	tagSet := s.tagSetXML(ctx, natID, a["tags"])
	return fmt.Sprintf(`<%s><natGatewayId>%s</natGatewayId><vpcId>%s</vpcId><subnetId>%s</subnetId><state>%s</state>`+
		`<natGatewayAddressSet><item><allocationId>%s</allocationId><networkInterfaceId>eni-%s</networkInterfaceId><privateIp>10.0.1.15</privateIp><publicIp>52.28.1.1</publicIp></item></natGatewayAddressSet>`+
		`%s</%s>`,
		tagName, xmlEsc(natID), xmlEsc(fmt.Sprint(a["vpcId"])), xmlEsc(fmt.Sprint(a["subnetId"])),
		xmlEsc(fmt.Sprint(a["state"])), xmlEsc(fmt.Sprint(a["allocationId"])), randHex(8), tagSet, tagName)
}

func (s *ec2Service) createNatGateway(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	id := "nat-" + randHex(8)
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"natGatewayId": id,
		"subnetId":     form.Get("SubnetId"),
		"allocationId": form.Get("AllocationId"),
		"state":        "available",
		"vpcId":        form.Get("VpcId"),
	}
	aj, _ := marshalJSON(attrs)
	_ = s.putPrimary(ctx, "aws_ec2_nat_gateways", id, s.region(), aj, nil, nil)
	s.register(ctx, "ec2", "nat_gateway", id, s.region(), attrs)
	ec2Response(w, "CreateNatGateway", s.natXML(ctx, attrs, "natGateway"))
}

func (s *ec2Service) describeNatGateways(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_nat_gateways")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("NatGatewayId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<natGatewaySet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		natID := fmt.Sprint(a["natGatewayId"])
		if len(filterIDs) > 0 && !filterIDs[natID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "nat-gateway-id":
					return natID
				case "vpc-id":
					return fmt.Sprint(a["vpcId"])
				case "subnet-id":
					return fmt.Sprint(a["subnetId"])
				case "state":
					return fmt.Sprint(a["state"])
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.natXML(ctx, a, "item"))
	}
	b.WriteString(`</natGatewaySet>`)
	ec2Response(w, "DescribeNatGateways", b.String())
}

func (s *ec2Service) deleteNatGateway(w http.ResponseWriter, form url.Values) {
	id := form.Get("NatGatewayId")
	ctx := formContext(form)
	s.deletePrimary(ctx, "aws_ec2_nat_gateways", id)
	s.deregister(ctx, "ec2", "nat_gateway", id)
	ec2Response(w, "DeleteNatGateway", fmt.Sprintf(`<natGatewayId>%s</natGatewayId>`, id))
}

// --- network ACLs ---

func (s *ec2Service) naclXML(ctx context.Context, a map[string]any, tagName string) string {
	naclID := fmt.Sprint(a["networkAclId"])
	tagSet := s.tagSetXML(ctx, naclID, a["tags"])
	var b strings.Builder
	fmt.Fprintf(&b, `<%s><networkAclId>%s</networkAclId><vpcId>%s</vpcId><default>%v</default><ownerId>%s</ownerId><entrySet>`,
		tagName, xmlEsc(naclID), xmlEsc(fmt.Sprint(a["vpcId"])), a["isDefault"], accountID)
	for _, e := range asList(a["entries"]) {
		em, _ := e.(map[string]any)
		fmt.Fprintf(&b, `<item><ruleNumber>%v</ruleNumber><protocol>%s</protocol><ruleAction>%s</ruleAction><egress>%v</egress><cidrBlock>%s</cidrBlock></item>`,
			em["ruleNumber"], xmlEsc(fmt.Sprint(em["protocol"])), xmlEsc(fmt.Sprint(em["ruleAction"])),
			em["egress"], xmlEsc(fmt.Sprint(em["cidrBlock"])))
	}
	b.WriteString(`</entrySet><associationSet>`)
	for _, assoc := range asList(a["associations"]) {
		am, _ := assoc.(map[string]any)
		fmt.Fprintf(&b, `<item><networkAclAssociationId>%s</networkAclAssociationId><networkAclId>%s</networkAclId><subnetId>%s</subnetId></item>`,
			xmlEsc(fmt.Sprint(am["networkAclAssociationId"])), xmlEsc(naclID), xmlEsc(fmt.Sprint(am["subnetId"])))
	}
	fmt.Fprintf(&b, `</associationSet>%s</%s>`, tagSet, tagName)
	return b.String()
}

func (s *ec2Service) createNetworkAcl(w http.ResponseWriter, form url.Values) {
	vpcID := form.Get("VpcId")
	if vpcID == "" {
		ec2Error(w, http.StatusBadRequest, "MissingParameter", "VpcId is required")
		return
	}
	ctx := formContext(form)
	id := "acl-" + randHex(8)
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"networkAclId": id,
		"vpcId":        vpcID,
		"isDefault":    false,
		"entries":      []any{},
		"associations": []any{},
	}
	aj, _ := marshalJSON(attrs)
	_ = s.putPrimary(ctx, "aws_ec2_network_acls", id, s.region(), aj, nil, nil)
	s.register(ctx, "ec2", "network_acl", id, s.region(), attrs)
	ec2Response(w, "CreateNetworkAcl", s.naclXML(ctx, attrs, "networkAcl"))
}

func (s *ec2Service) describeNetworkAcls(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_network_acls")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("NetworkAclId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<networkAclSet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		naclID := fmt.Sprint(a["networkAclId"])
		if len(filterIDs) > 0 && !filterIDs[naclID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "network-acl-id":
					return naclID
				case "vpc-id":
					return fmt.Sprint(a["vpcId"])
				case "default":
					return fmt.Sprint(a["isDefault"])
				case "association.network-acl-association-id":
					for _, assoc := range asList(a["associations"]) {
						if am, ok := assoc.(map[string]any); ok && fmt.Sprint(am["networkAclAssociationId"]) != "" {
							return fmt.Sprint(am["networkAclAssociationId"])
						}
					}
					return ""
				case "association.subnet-id":
					for _, assoc := range asList(a["associations"]) {
						if am, ok := assoc.(map[string]any); ok && fmt.Sprint(am["subnetId"]) != "" {
							return fmt.Sprint(am["subnetId"])
						}
					}
					return ""
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.naclXML(ctx, a, "item"))
	}
	b.WriteString(`</networkAclSet>`)
	ec2Response(w, "DescribeNetworkAcls", b.String())
}

func (s *ec2Service) deleteNetworkAcl(w http.ResponseWriter, form url.Values) {
	id := form.Get("NetworkAclId")
	ctx := formContext(form)
	s.deletePrimary(ctx, "aws_ec2_network_acls", id)
	s.deregister(ctx, "ec2", "network_acl", id)
	ec2Response(w, "DeleteNetworkAcl", `<return>true</return>`)
}

func (s *ec2Service) createNetworkAclEntry(w http.ResponseWriter, form url.Values) {
	naclID := form.Get("NetworkAclId")
	ruleNum, _ := strconv.Atoi(form.Get("RuleNumber"))
	protocol := form.Get("Protocol")
	action := form.Get("RuleAction")
	egress := (form.Get("Egress") == "true")
	cidr := form.Get("CidrBlock")
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_network_acls", naclID, func(a map[string]any) {
		entries := asList(a["entries"])
		entries = append(entries, map[string]any{
			"ruleNumber": ruleNum,
			"protocol":   protocol,
			"ruleAction": action,
			"egress":     egress,
			"cidrBlock":  cidr,
		})
		a["entries"] = entries
	})
	ec2Response(w, "CreateNetworkAclEntry", `<return>true</return>`)
}

func (s *ec2Service) deleteNetworkAclEntry(w http.ResponseWriter, form url.Values) {
	naclID := form.Get("NetworkAclId")
	ruleNum, _ := strconv.Atoi(form.Get("RuleNumber"))
	egress := (form.Get("Egress") == "true")
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_network_acls", naclID, func(a map[string]any) {
		var kept []any
		for _, e := range asList(a["entries"]) {
			em, _ := e.(map[string]any)
			rn, _ := em["ruleNumber"].(float64)
			eg, _ := em["egress"].(bool)
			if int(rn) == ruleNum && eg == egress {
				continue
			}
			kept = append(kept, e)
		}
		a["entries"] = kept
	})
	ec2Response(w, "DeleteNetworkAclEntry", `<return>true</return>`)
}

func (s *ec2Service) replaceNetworkAclAssociation(w http.ResponseWriter, form url.Values) {
	newAssocID := "aclassoc-" + randHex(8)
	ec2Response(w, "ReplaceNetworkAclAssociation", fmt.Sprintf(`<newAssociationId>%s</newAssociationId>`, newAssocID))
}

func (s *ec2Service) replaceNetworkAclEntry(w http.ResponseWriter, form url.Values) {
	s.createNetworkAclEntry(w, form)
}

// --- VPN gateways ---

func (s *ec2Service) vpnXML(ctx context.Context, a map[string]any, tagName string) string {
	vpnID := fmt.Sprint(a["vpnGatewayId"])
	tagSet := s.tagSetXML(ctx, vpnID, a["tags"])
	var b strings.Builder
	fmt.Fprintf(&b, `<%s><vpnGatewayId>%s</vpnGatewayId><state>%s</state><type>%s</type><attachments>`,
		tagName, xmlEsc(vpnID), xmlEsc(fmt.Sprint(a["state"])), xmlEsc(fmt.Sprint(a["type"])))
	for _, att := range asList(a["attachments"]) {
		m, _ := att.(map[string]any)
		fmt.Fprintf(&b, `<item><vpcId>%s</vpcId><state>%s</state></item>`,
			xmlEsc(fmt.Sprint(m["vpcId"])), xmlEsc(fmt.Sprint(m["state"])))
	}
	fmt.Fprintf(&b, `</attachments>%s</%s>`, tagSet, tagName)
	return b.String()
}

func (s *ec2Service) createVpnGateway(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	id := "vgw-" + randHex(8)
	typ := form.Get("Type")
	if typ == "" {
		typ = "ipsec.1"
	}
	tags := parseTagSpecifications(form)
	s.saveTags(ctx, id, tags)

	attrs := map[string]any{
		"vpnGatewayId": id,
		"state":        "available",
		"type":         typ,
		"attachments":  []any{},
	}
	aj, _ := marshalJSON(attrs)
	_ = s.putPrimary(ctx, "aws_ec2_vpn_gateways", id, s.region(), aj, nil, nil)
	s.register(ctx, "ec2", "vpn_gateway", id, s.region(), attrs)
	ec2Response(w, "CreateVpnGateway", s.vpnXML(ctx, attrs, "vpnGateway"))
}

func (s *ec2Service) describeVpnGateways(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_ec2_vpn_gateways")
	if err != nil {
		ec2Error(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	filterIDs := map[string]bool{}
	for i := 1; ; i++ {
		v := form.Get(fmt.Sprintf("VpnGatewayId.%d", i))
		if v == "" {
			break
		}
		filterIDs[v] = true
	}
	filters := parseEC2Filters(form)

	var b strings.Builder
	b.WriteString(`<vpnGatewaySet>`)
	for _, row := range rows {
		rowCopy := row
		a := ec2Attrs(&rowCopy)
		vpnID := fmt.Sprint(a["vpnGatewayId"])
		if len(filterIDs) > 0 && !filterIDs[vpnID] {
			continue
		}
		if len(filters) > 0 {
			matches := matchesAllFilters(filters, func(name string) string {
				switch name {
				case "vpn-gateway-id":
					return vpnID
				case "state":
					return fmt.Sprint(a["state"])
				case "type":
					return fmt.Sprint(a["type"])
				case "attachment.vpc-id":
					for _, att := range asList(a["attachments"]) {
						if m, ok := att.(map[string]any); ok && fmt.Sprint(m["vpcId"]) != "" {
							return fmt.Sprint(m["vpcId"])
						}
					}
					return ""
				default:
					return ""
				}
			})
			if !matches {
				continue
			}
		}
		b.WriteString(s.vpnXML(ctx, a, "item"))
	}
	b.WriteString(`</vpnGatewaySet>`)
	ec2Response(w, "DescribeVpnGateways", b.String())
}

func (s *ec2Service) attachVpnGateway(w http.ResponseWriter, form url.Values) {
	vgwID := form.Get("VpnGatewayId")
	vpcID := form.Get("VpcId")
	ctx := formContext(form)
	_ = s.updateAttrs(ctx, "aws_ec2_vpn_gateways", vgwID, func(a map[string]any) {
		atts := asList(a["attachments"])
		atts = append(atts, map[string]any{"vpcId": vpcID, "state": "attached"})
		a["attachments"] = atts
	})
	ec2Response(w, "AttachVpnGateway", fmt.Sprintf(`<attachment><vpcId>%s</vpcId><state>attached</state></attachment>`, vpcID))
}

func (s *ec2Service) detachVpnGateway(w http.ResponseWriter, form url.Values) {
	ec2Response(w, "DetachVpnGateway", `<return>true</return>`)
}

func (s *ec2Service) deleteVpnGateway(w http.ResponseWriter, form url.Values) {
	id := form.Get("VpnGatewayId")
	ctx := formContext(form)
	s.deletePrimary(ctx, "aws_ec2_vpn_gateways", id)
	s.deregister(ctx, "ec2", "vpn_gateway", id)
	ec2Response(w, "DeleteVpnGateway", `<return>true</return>`)
}
