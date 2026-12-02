package aws

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

func (s *extendedAWSService) serveExtendedQuery(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		queryError(w, http.StatusBadRequest, "InvalidParameterValue", err.Error())
		return
	}
	switch s.name {
	case "elbv2":
		s.serveELBv2Query(w, form)
	case "autoscaling":
		s.serveAutoScalingQuery(w, form)
	case "cloudformation":
		s.serveCloudFormationQuery(w, form)
	case "ses":
		s.serveSESQuery(w, form)
	case "emr":
		s.serveEMRQuery(w, form)
	case "elasticache":
		s.serveElastiCacheQuery(w, form)
	}
}

func formMembers(form url.Values, prefix string) []string {
	values := []string{}
	for i := 1; ; i++ {
		value := form.Get(fmt.Sprintf("%s.member.%d", prefix, i))
		if value == "" {
			break
		}
		values = append(values, value)
	}
	return values
}

// Elastic Load Balancing v2 -------------------------------------------------

const elbv2XMLNS = "http://elasticloadbalancing.amazonaws.com/doc/2015-12-01/"

func (s *extendedAWSService) serveELBv2Query(w http.ResponseWriter, form url.Values) {
	ctx, action := formContext(form), form.Get("Action")
	switch action {
	case "CreateLoadBalancer":
		name := form.Get("Name")
		if name == "" {
			queryError(w, http.StatusBadRequest, "ValidationError", "Name is required")
			return
		}
		if row, _, _ := s.regionalResource(ctx, "load-balancer", name); row != nil {
			queryError(w, http.StatusBadRequest, "DuplicateLoadBalancerName", "load balancer already exists")
			return
		}
		lb := map[string]any{
			"LoadBalancerName":      name,
			"LoadBalancerArn":       s.requestARN(ctx, "elasticloadbalancing", "loadbalancer/app/"+name+"/"+randHex(8)),
			"DNSName":               name + "-" + randHex(4) + ".elb." + s.requestRegion(ctx) + ".nimbus.local",
			"CanonicalHostedZoneId": "Z" + strings.ToUpper(randHex(6)),
			"CreatedTime":           s.nowTS(ctx), "Scheme": stringOr(form.Get("Scheme"), "internet-facing"),
			"VpcId": stringOr(form.Get("VpcId"), "vpc-nimbus"), "Type": stringOr(form.Get("Type"), "application"),
			"IpAddressType": stringOr(form.Get("IpAddressType"), "ipv4"), "State": "active",
		}
		if err := s.putRegionalResource(ctx, "load-balancer", name, lb); err != nil {
			queryError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		queryResponse(w, action, elbv2XMLNS, "<CreateLoadBalancerResult><LoadBalancers><member>"+elbXML(lb)+"</member></LoadBalancers></CreateLoadBalancerResult>")
	case "DescribeLoadBalancers":
		filters := append(formMembers(form, "Names"), formMembers(form, "LoadBalancerArns")...)
		members := ""
		for _, row := range mustRegionalRows(s, ctx, "load-balancer") {
			lb := extendedAttributes(row)
			if len(filters) > 0 && !containsString(filters, row.Name) && !containsString(filters, str(lb["LoadBalancerArn"])) {
				continue
			}
			members += "<member>" + elbXML(lb) + "</member>"
		}
		queryResponse(w, action, elbv2XMLNS, "<DescribeLoadBalancersResult><LoadBalancers>"+members+"</LoadBalancers></DescribeLoadBalancersResult>")
	case "DeleteLoadBalancer":
		arnValue := form.Get("LoadBalancerArn")
		row, _, _ := s.findRegionalResource(ctx, "load-balancer", func(attrs map[string]any) bool { return str(attrs["LoadBalancerArn"]) == arnValue })
		if row != nil {
			_ = s.deleteRegionalResource(ctx, row)
		}
		queryResponse(w, action, elbv2XMLNS, "<DeleteLoadBalancerResult/>")
	case "CreateTargetGroup":
		name := form.Get("Name")
		if name == "" {
			queryError(w, http.StatusBadRequest, "ValidationError", "Name is required")
			return
		}
		target := map[string]any{"TargetGroupName": name, "TargetGroupArn": s.requestARN(ctx, "elasticloadbalancing", "targetgroup/"+name+"/"+randHex(8)), "Protocol": stringOr(form.Get("Protocol"), "HTTP"), "Port": intStringOr(form.Get("Port"), 80), "VpcId": stringOr(form.Get("VpcId"), "vpc-nimbus"), "TargetType": stringOr(form.Get("TargetType"), "instance"), "HealthCheckEnabled": true}
		_ = s.putRegionalResource(ctx, "target-group", name, target)
		queryResponse(w, action, elbv2XMLNS, "<CreateTargetGroupResult><TargetGroups><member>"+targetGroupXML(target)+"</member></TargetGroups></CreateTargetGroupResult>")
	case "DescribeTargetGroups":
		members := ""
		for _, row := range mustRegionalRows(s, ctx, "target-group") {
			members += "<member>" + targetGroupXML(extendedAttributes(row)) + "</member>"
		}
		queryResponse(w, action, elbv2XMLNS, "<DescribeTargetGroupsResult><TargetGroups>"+members+"</TargetGroups></DescribeTargetGroupsResult>")
	case "DeleteTargetGroup":
		arnValue := form.Get("TargetGroupArn")
		row, _, _ := s.findRegionalResource(ctx, "target-group", func(attrs map[string]any) bool { return str(attrs["TargetGroupArn"]) == arnValue })
		if row != nil {
			_ = s.deleteRegionalResource(ctx, row)
		}
		queryResponse(w, action, elbv2XMLNS, "<DeleteTargetGroupResult/>")
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unsupported ELBv2 operation: "+action)
	}
}

func elbXML(lb map[string]any) string {
	return "<LoadBalancerArn>" + xmlEsc(str(lb["LoadBalancerArn"])) + "</LoadBalancerArn>" +
		"<DNSName>" + xmlEsc(str(lb["DNSName"])) + "</DNSName><CanonicalHostedZoneId>" + xmlEsc(str(lb["CanonicalHostedZoneId"])) + "</CanonicalHostedZoneId>" +
		"<CreatedTime>" + xmlEsc(str(lb["CreatedTime"])) + "</CreatedTime><LoadBalancerName>" + xmlEsc(str(lb["LoadBalancerName"])) + "</LoadBalancerName>" +
		"<Scheme>" + xmlEsc(str(lb["Scheme"])) + "</Scheme><VpcId>" + xmlEsc(str(lb["VpcId"])) + "</VpcId><State><Code>" + xmlEsc(str(lb["State"])) + "</Code></State>" +
		"<Type>" + xmlEsc(str(lb["Type"])) + "</Type><IpAddressType>" + xmlEsc(str(lb["IpAddressType"])) + "</IpAddressType><AvailabilityZones/>"
}

func targetGroupXML(target map[string]any) string {
	return "<TargetGroupArn>" + xmlEsc(str(target["TargetGroupArn"])) + "</TargetGroupArn><TargetGroupName>" + xmlEsc(str(target["TargetGroupName"])) + "</TargetGroupName>" +
		"<Protocol>" + xmlEsc(str(target["Protocol"])) + "</Protocol><Port>" + fmt.Sprint(target["Port"]) + "</Port><VpcId>" + xmlEsc(str(target["VpcId"])) + "</VpcId><TargetType>" + xmlEsc(str(target["TargetType"])) + "</TargetType>"
}

// Auto Scaling --------------------------------------------------------------

const autoScalingXMLNS = "http://autoscaling.amazonaws.com/doc/2011-01-01/"

func (s *extendedAWSService) serveAutoScalingQuery(w http.ResponseWriter, form url.Values) {
	ctx, action := formContext(form), form.Get("Action")
	name := form.Get("AutoScalingGroupName")
	switch action {
	case "CreateAutoScalingGroup", "UpdateAutoScalingGroup":
		if name == "" {
			queryError(w, http.StatusBadRequest, "ValidationError", "AutoScalingGroupName is required")
			return
		}
		_, current, _ := s.regionalResource(ctx, "", name)
		group := map[string]any{"AutoScalingGroupName": name, "AutoScalingGroupARN": s.requestARN(ctx, "autoscaling", "autoScalingGroup:"+uuid4()+":autoScalingGroupName/"+name), "MinSize": intStringOr(form.Get("MinSize"), 0), "MaxSize": intStringOr(form.Get("MaxSize"), 1), "DesiredCapacity": intStringOr(form.Get("DesiredCapacity"), 0), "DefaultCooldown": intStringOr(form.Get("DefaultCooldown"), 300), "HealthCheckType": stringOr(form.Get("HealthCheckType"), "EC2"), "CreatedTime": extendedCreatedAt(s, ctx, current), "Status": "Active", "Instances": []any{}}
		if err := s.putRegionalResource(ctx, "", name, group); err != nil {
			queryError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		queryResponse(w, action, autoScalingXMLNS, "<"+action+"Result/>")
	case "DescribeAutoScalingGroups":
		filters := formMembers(form, "AutoScalingGroupNames")
		members := ""
		for _, row := range mustRegionalRows(s, ctx, "") {
			if len(filters) > 0 && !containsString(filters, row.Name) {
				continue
			}
			members += "<member>" + autoScalingGroupXML(extendedAttributes(row)) + "</member>"
		}
		queryResponse(w, action, autoScalingXMLNS, "<DescribeAutoScalingGroupsResult><AutoScalingGroups>"+members+"</AutoScalingGroups></DescribeAutoScalingGroupsResult>")
	case "DeleteAutoScalingGroup":
		row, _, _ := s.regionalResource(ctx, "", name)
		if row != nil {
			_ = s.deleteRegionalResource(ctx, row)
		}
		queryResponse(w, action, autoScalingXMLNS, "<DeleteAutoScalingGroupResult/>")
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unsupported Auto Scaling operation: "+action)
	}
}

func autoScalingGroupXML(group map[string]any) string {
	return "<AutoScalingGroupName>" + xmlEsc(str(group["AutoScalingGroupName"])) + "</AutoScalingGroupName><AutoScalingGroupARN>" + xmlEsc(str(group["AutoScalingGroupARN"])) + "</AutoScalingGroupARN>" +
		"<MinSize>" + fmt.Sprint(group["MinSize"]) + "</MinSize><MaxSize>" + fmt.Sprint(group["MaxSize"]) + "</MaxSize><DesiredCapacity>" + fmt.Sprint(group["DesiredCapacity"]) + "</DesiredCapacity>" +
		"<DefaultCooldown>" + fmt.Sprint(group["DefaultCooldown"]) + "</DefaultCooldown><HealthCheckType>" + xmlEsc(str(group["HealthCheckType"])) + "</HealthCheckType><CreatedTime>" + xmlEsc(str(group["CreatedTime"])) + "</CreatedTime><Instances/><EnabledMetrics/><SuspendedProcesses/><AvailabilityZones/><LoadBalancerNames/><TargetGroupARNs/>"
}

// CloudFormation ------------------------------------------------------------

const cloudFormationXMLNS = "http://cloudformation.amazonaws.com/doc/2010-05-15/"

func (s *extendedAWSService) serveCloudFormationQuery(w http.ResponseWriter, form url.Values) {
	ctx, action := formContext(form), form.Get("Action")
	name := form.Get("StackName")
	switch action {
	case "CreateStack", "UpdateStack":
		if name == "" {
			queryError(w, http.StatusBadRequest, "ValidationError", "StackName is required")
			return
		}
		_, current, _ := s.regionalResource(ctx, "", name)
		stackID := str(current["StackId"])
		if stackID == "" {
			stackID = s.requestARN(ctx, "cloudformation", "stack/"+name+"/"+uuid4())
		}
		status := "CREATE_COMPLETE"
		if action == "UpdateStack" {
			status = "UPDATE_COMPLETE"
		}
		stack := map[string]any{"StackId": stackID, "StackName": name, "Description": form.Get("Description"), "StackStatus": status, "CreationTime": extendedCreatedAt(s, ctx, current), "LastUpdatedTime": s.nowTS(ctx), "DisableRollback": strings.EqualFold(form.Get("DisableRollback"), "true"), "EnableTerminationProtection": strings.EqualFold(form.Get("EnableTerminationProtection"), "true"), "TemplateBody": form.Get("TemplateBody"), "Outputs": []any{}, "Parameters": []any{}, "Tags": []any{}}
		if err := s.putRegionalResource(ctx, "", name, stack); err != nil {
			queryError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
			return
		}
		queryResponse(w, action, cloudFormationXMLNS, "<"+action+"Result><StackId>"+xmlEsc(stackID)+"</StackId></"+action+"Result>")
	case "DescribeStacks":
		members := ""
		for _, row := range mustRegionalRows(s, ctx, "") {
			stack := extendedAttributes(row)
			if name != "" && name != row.Name && name != str(stack["StackId"]) {
				continue
			}
			members += "<member>" + cloudFormationStackXML(stack) + "</member>"
		}
		queryResponse(w, action, cloudFormationXMLNS, "<DescribeStacksResult><Stacks>"+members+"</Stacks></DescribeStacksResult>")
	case "ListStacks":
		members := ""
		for _, row := range mustRegionalRows(s, ctx, "") {
			stack := extendedAttributes(row)
			members += "<member><StackId>" + xmlEsc(str(stack["StackId"])) + "</StackId><StackName>" + xmlEsc(row.Name) + "</StackName><CreationTime>" + xmlEsc(str(stack["CreationTime"])) + "</CreationTime><StackStatus>" + xmlEsc(str(stack["StackStatus"])) + "</StackStatus></member>"
		}
		queryResponse(w, action, cloudFormationXMLNS, "<ListStacksResult><StackSummaries>"+members+"</StackSummaries></ListStacksResult>")
	case "DeleteStack":
		row, _, _ := s.regionalResource(ctx, "", name)
		if row == nil {
			row, _, _ = s.findRegionalResource(ctx, "", func(attrs map[string]any) bool { return str(attrs["StackId"]) == name })
		}
		if row != nil {
			_ = s.deleteRegionalResource(ctx, row)
		}
		queryResponse(w, action, cloudFormationXMLNS, "<DeleteStackResult/>")
	case "GetTemplate":
		_, stack, _ := s.regionalResource(ctx, "", name)
		if stack == nil {
			queryError(w, http.StatusBadRequest, "ValidationError", "stack does not exist")
			return
		}
		queryResponse(w, action, cloudFormationXMLNS, "<GetTemplateResult><TemplateBody>"+xmlEsc(str(stack["TemplateBody"]))+"</TemplateBody></GetTemplateResult>")
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unsupported CloudFormation operation: "+action)
	}
}

func cloudFormationStackXML(stack map[string]any) string {
	return "<StackId>" + xmlEsc(str(stack["StackId"])) + "</StackId><StackName>" + xmlEsc(str(stack["StackName"])) + "</StackName><CreationTime>" + xmlEsc(str(stack["CreationTime"])) + "</CreationTime><LastUpdatedTime>" + xmlEsc(str(stack["LastUpdatedTime"])) + "</LastUpdatedTime><StackStatus>" + xmlEsc(str(stack["StackStatus"])) + "</StackStatus><DisableRollback>false</DisableRollback><EnableTerminationProtection>false</EnableTerminationProtection><Outputs/><Parameters/><Tags/><NotificationARNs/>"
}

// Simple Email Service v1 ---------------------------------------------------

const sesXMLNS = "http://ses.amazonaws.com/doc/2010-12-01/"

func (s *extendedAWSService) serveSESQuery(w http.ResponseWriter, form url.Values) {
	ctx, action := formContext(form), form.Get("Action")
	identity := form.Get("Identity")
	if identity == "" {
		identity = form.Get("EmailAddress")
	}
	switch action {
	case "VerifyEmailIdentity", "VerifyDomainIdentity":
		if identity == "" {
			queryError(w, http.StatusBadRequest, "InvalidParameterValue", "identity is required")
			return
		}
		attrs := map[string]any{"Identity": identity, "IdentityType": ternaryString(strings.Contains(identity, "@"), "EmailAddress", "Domain"), "VerificationStatus": "Success", "CreatedAt": s.nowTS(ctx)}
		_ = s.putRegionalResource(ctx, "", identity, attrs)
		inner := "<" + action + "Result>"
		if action == "VerifyDomainIdentity" {
			inner += "<VerificationToken>nimbus-" + randHex(12) + "</VerificationToken>"
		}
		queryResponse(w, action, sesXMLNS, inner+"</"+action+"Result>")
	case "ListIdentities":
		rows := mustRegionalRows(s, ctx, "")
		sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
		members := ""
		for _, row := range rows {
			members += "<member>" + xmlEsc(row.Name) + "</member>"
		}
		queryResponse(w, action, sesXMLNS, "<ListIdentitiesResult><Identities>"+members+"</Identities></ListIdentitiesResult>")
	case "DeleteIdentity":
		row, _, _ := s.regionalResource(ctx, "", identity)
		if row != nil {
			_ = s.deleteRegionalResource(ctx, row)
		}
		queryResponse(w, action, sesXMLNS, "<DeleteIdentityResult/>")
	case "GetIdentityVerificationAttributes":
		members := ""
		for _, requested := range formMembers(form, "Identities") {
			if row, _, _ := s.regionalResource(ctx, "", requested); row != nil {
				members += "<entry><key>" + xmlEsc(requested) + "</key><value><VerificationStatus>Success</VerificationStatus></value></entry>"
			}
		}
		queryResponse(w, action, sesXMLNS, "<GetIdentityVerificationAttributesResult><VerificationAttributes>"+members+"</VerificationAttributes></GetIdentityVerificationAttributesResult>")
	case "SendEmail", "SendRawEmail":
		queryResponse(w, action, sesXMLNS, "<"+action+"Result><MessageId>"+uuid4()+"</MessageId></"+action+"Result>")
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unsupported SES operation: "+action)
	}
}

// Elastic MapReduce ---------------------------------------------------------

const emrXMLNS = "http://elasticmapreduce.amazonaws.com/doc/2009-03-31/"

func (s *extendedAWSService) serveEMRQuery(w http.ResponseWriter, form url.Values) {
	ctx, action := formContext(form), form.Get("Action")
	switch action {
	case "RunJobFlow":
		name := form.Get("Name")
		if name == "" {
			queryError(w, http.StatusBadRequest, "ValidationException", "Name is required")
			return
		}
		id := "j-" + strings.ToUpper(randHex(6))
		cluster := map[string]any{"Id": id, "Name": name, "Status": "WAITING", "StateChangeReason": "", "CreationDateTime": s.nowTS(ctx), "ReleaseLabel": stringOr(form.Get("ReleaseLabel"), "emr-7.0.0"), "LogUri": form.Get("LogUri"), "AutoTerminate": false, "NormalizedInstanceHours": 0, "MasterPublicDnsName": id + ".emr.nimbus.local"}
		_ = s.putRegionalResource(ctx, "", id, cluster)
		queryResponse(w, action, emrXMLNS, "<RunJobFlowResult><JobFlowId>"+id+"</JobFlowId></RunJobFlowResult>")
	case "ListClusters":
		members := ""
		for _, row := range mustRegionalRows(s, ctx, "") {
			cluster := extendedAttributes(row)
			members += "<member><Id>" + xmlEsc(row.Name) + "</Id><Name>" + xmlEsc(str(cluster["Name"])) + "</Name><Status><State>" + xmlEsc(str(cluster["Status"])) + "</State><Timeline><CreationDateTime>" + xmlEsc(str(cluster["CreationDateTime"])) + "</CreationDateTime></Timeline></Status><NormalizedInstanceHours>0</NormalizedInstanceHours></member>"
		}
		queryResponse(w, action, emrXMLNS, "<ListClustersResult><Clusters>"+members+"</Clusters></ListClustersResult>")
	case "DescribeCluster":
		id := form.Get("ClusterId")
		_, cluster, _ := s.regionalResource(ctx, "", id)
		if cluster == nil {
			queryError(w, http.StatusBadRequest, "InvalidRequestException", "cluster not found")
			return
		}
		queryResponse(w, action, emrXMLNS, "<DescribeClusterResult><Cluster>"+emrClusterXML(cluster)+"</Cluster></DescribeClusterResult>")
	case "TerminateJobFlows":
		for _, id := range formMembers(form, "JobFlowIds") {
			row, _, _ := s.regionalResource(ctx, "", id)
			if row != nil {
				_ = s.deleteRegionalResource(ctx, row)
			}
		}
		queryResponse(w, action, emrXMLNS, "<TerminateJobFlowsResult/>")
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unsupported EMR operation: "+action)
	}
}

func emrClusterXML(cluster map[string]any) string {
	return "<Id>" + xmlEsc(str(cluster["Id"])) + "</Id><Name>" + xmlEsc(str(cluster["Name"])) + "</Name><Status><State>" + xmlEsc(str(cluster["Status"])) + "</State><Timeline><CreationDateTime>" + xmlEsc(str(cluster["CreationDateTime"])) + "</CreationDateTime></Timeline></Status><ReleaseLabel>" + xmlEsc(str(cluster["ReleaseLabel"])) + "</ReleaseLabel><MasterPublicDnsName>" + xmlEsc(str(cluster["MasterPublicDnsName"])) + "</MasterPublicDnsName><NormalizedInstanceHours>0</NormalizedInstanceHours><Tags/><Applications/><Configurations/>"
}

// ElastiCache ----------------------------------------------------------------

const elastiCacheXMLNS = "http://elasticache.amazonaws.com/doc/2015-02-02/"

func (s *extendedAWSService) serveElastiCacheQuery(w http.ResponseWriter, form url.Values) {
	ctx, action := formContext(form), form.Get("Action")
	name := form.Get("CacheClusterId")
	switch action {
	case "CreateCacheCluster":
		if name == "" {
			queryError(w, http.StatusBadRequest, "InvalidParameterValue", "CacheClusterId is required")
			return
		}
		if row, _, _ := s.regionalResource(ctx, "", name); row != nil {
			queryError(w, http.StatusBadRequest, "CacheClusterAlreadyExists", "cache cluster already exists")
			return
		}
		engine := stringOr(form.Get("Engine"), "redis")
		cluster := map[string]any{"CacheClusterId": name, "ARN": s.requestARN(ctx, "elasticache", "cluster:"+name), "CacheClusterStatus": "available", "Engine": engine, "EngineVersion": stringOr(form.Get("EngineVersion"), "7.1"), "CacheNodeType": stringOr(form.Get("CacheNodeType"), "cache.t3.micro"), "NumCacheNodes": intStringOr(form.Get("NumCacheNodes"), 1), "PreferredAvailabilityZone": s.requestRegion(ctx) + "a", "CacheClusterCreateTime": s.nowTS(ctx), "EndpointAddress": name + ".cache.nimbus.local", "EndpointPort": ternaryInt(engine == "memcached", 11211, 6379)}
		_ = s.putRegionalResource(ctx, "", name, cluster)
		queryResponse(w, action, elastiCacheXMLNS, "<CreateCacheClusterResult><CacheCluster>"+elastiCacheClusterXML(cluster)+"</CacheCluster></CreateCacheClusterResult>")
	case "DescribeCacheClusters":
		members := ""
		for _, row := range mustRegionalRows(s, ctx, "") {
			if name != "" && row.Name != name {
				continue
			}
			members += "<CacheCluster>" + elastiCacheClusterXML(extendedAttributes(row)) + "</CacheCluster>"
		}
		queryResponse(w, action, elastiCacheXMLNS, "<DescribeCacheClustersResult><CacheClusters>"+members+"</CacheClusters></DescribeCacheClustersResult>")
	case "DeleteCacheCluster":
		row, cluster, _ := s.regionalResource(ctx, "", name)
		if row == nil {
			queryError(w, http.StatusBadRequest, "CacheClusterNotFound", "cache cluster not found")
			return
		}
		_ = s.deleteRegionalResource(ctx, row)
		cluster["CacheClusterStatus"] = "deleting"
		queryResponse(w, action, elastiCacheXMLNS, "<DeleteCacheClusterResult><CacheCluster>"+elastiCacheClusterXML(cluster)+"</CacheCluster></DeleteCacheClusterResult>")
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unsupported ElastiCache operation: "+action)
	}
}

func elastiCacheClusterXML(cluster map[string]any) string {
	return "<CacheClusterId>" + xmlEsc(str(cluster["CacheClusterId"])) + "</CacheClusterId><ARN>" + xmlEsc(str(cluster["ARN"])) + "</ARN><CacheClusterStatus>" + xmlEsc(str(cluster["CacheClusterStatus"])) + "</CacheClusterStatus><Engine>" + xmlEsc(str(cluster["Engine"])) + "</Engine><EngineVersion>" + xmlEsc(str(cluster["EngineVersion"])) + "</EngineVersion><CacheNodeType>" + xmlEsc(str(cluster["CacheNodeType"])) + "</CacheNodeType><NumCacheNodes>" + fmt.Sprint(cluster["NumCacheNodes"]) + "</NumCacheNodes><PreferredAvailabilityZone>" + xmlEsc(str(cluster["PreferredAvailabilityZone"])) + "</PreferredAvailabilityZone><CacheClusterCreateTime>" + xmlEsc(str(cluster["CacheClusterCreateTime"])) + "</CacheClusterCreateTime><ConfigurationEndpoint><Address>" + xmlEsc(str(cluster["EndpointAddress"])) + "</Address><Port>" + fmt.Sprint(cluster["EndpointPort"]) + "</Port></ConfigurationEndpoint><CacheNodes/><SecurityGroups/><CacheSecurityGroups/><PendingModifiedValues/>"
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func intStringOr(value string, fallback int) int {
	if value == "" {
		return fallback
	}
	var parsed int
	if _, err := fmt.Sscan(value, &parsed); err != nil {
		return fallback
	}
	return parsed
}

func ternaryString(condition bool, yes, no string) string {
	if condition {
		return yes
	}
	return no
}

func ternaryInt(condition bool, yes, no int) int {
	if condition {
		return yes
	}
	return no
}
