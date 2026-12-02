package gateway

import (
	"encoding/json"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"github.com/nimbus-all-cloud/emulator/pkg/cloudctx"
)

// Router resolves provider emulation requests to the owning service using the
// priority order of SPEC §3.3:
//
//  1. Path prefix: /aws/..., /azure/..., /gcp/... → strip prefix, dispatch.
//  2. Host header: {provider}.localhost and *. subdomains → full path.
//  3. AWS implicit: X-Amz-Target / Action= / SigV4 credential scope,
//     with path-style S3 as fallback.
//  4. (gRPC :path requests are intercepted by the h2c server before this.)
//  5. Unmatched → 404 JSON {"error":"unknown service", "hint":...}.
//
// Each registered service gets its own *http.ServeMux; within a provider the
// router picks the service via the AWS implicit signals, then by probing each
// service mux in registration order (Go 1.22 pattern matching), then the S3
// path fallback. Register broad catch-all patterns (S3) last.
type Router struct {
	deps Deps

	mu          sync.RWMutex
	services    map[string][]namedMux           // provider -> ordered services
	byName      map[string]map[string]*namedMux // provider -> name -> service
	providers   []string                        // provider registration order
	enabledFunc func(provider, service string, req *http.Request) bool

	// interceptors wrap every resolved provider call, outermost first
	// (SPEC-PHASE2: chaos/fault injection and other cross-cutting engines
	// plug in here without touching routing code).
	interceptors []Interceptor
}

// SetEnabledFunc installs a hook consulted before dispatching a provider
// call; when it returns false the router answers 403 {"error":"service
// disabled"}. Nil (default) means everything is enabled.
func (r *Router) SetEnabledFunc(fn func(provider, service string, req *http.Request) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.enabledFunc = fn
}

// Interceptor wraps a resolved provider call. It receives the provider and
// service names plus the next handler in the chain.
type Interceptor func(provider, service string, next http.Handler) http.Handler

// AddInterceptor appends an interceptor applied to every provider call after
// service resolution and the enabled check, before dispatch. Interceptors run
// in registration order (first registered = outermost).
func (r *Router) AddInterceptor(i Interceptor) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.interceptors = append(r.interceptors, i)
}

type namedMux struct {
	name string
	mux  *http.ServeMux
}

// NewRouter builds an empty router.
func NewRouter(deps Deps) *Router {
	return &Router{
		deps:     deps,
		services: map[string][]namedMux{},
		byName:   map[string]map[string]*namedMux{},
	}
}

// RegisterHTTP mounts a service: the service registers its patterns on a
// fresh provider-scoped mux which the router dispatches to.
func (r *Router) RegisterHTTP(svc Service) {
	mux := http.NewServeMux()
	svc.RegisterHTTP(mux)
	r.mu.Lock()
	defer r.mu.Unlock()
	p := svc.Provider()
	if _, exists := r.byName[p]; !exists {
		r.providers = append(r.providers, p)
	}
	entry := namedMux{name: svc.Name(), mux: mux}
	r.services[p] = append(r.services[p], entry)
	if r.byName[p] == nil {
		r.byName[p] = map[string]*namedMux{}
	}
	r.byName[p][svc.Name()] = &r.services[p][len(r.services[p])-1]
}

// ServiceCount reports how many services are registered for a provider.
func (r *Router) ServiceCount(provider string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.services[provider])
}

// ServiceNames lists registered service names for a provider, in order.
func (r *Router) ServiceNames(provider string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []string
	for _, s := range r.services[provider] {
		out = append(out, s.name)
	}
	return out
}

// IsProviderRequest reports whether a request carries an explicit provider
// routing signal (provider path/host or an AWS SDK/CLI signal). It lets the
// application distinguish an AWS S3 request for GET / from a browser request
// for the dashboard root before the provider router takes over.
func (r *Router) IsProviderRequest(req *http.Request) bool {
	provider, _ := r.resolveProvider(req)
	return provider != ""
}

// ServeHTTP resolves and dispatches one provider request (SPEC §3.3).
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	provider, path := r.resolveProvider(req)
	if provider == "" {
		// AWS implicit step-3 fallback: path-style S3 (/{bucket}/{key}) on the
		// bare host, only when an s3 service is actually registered.
		r.mu.RLock()
		_, hasS3 := r.byName["aws"]["s3"]
		r.mu.RUnlock()
		if hasS3 && len(path) > 1 {
			provider = "aws"
		} else {
			writeUnknownService(w)
			return
		}
	}
	region, partition, locationErr := requestLocation(provider, req, r.deps.Config)
	if locationErr != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": locationErr})
		return
	}
	req = req.WithContext(cloudctx.With(req.Context(), region, partition))
	w.Header().Set(cloudctx.RegionHeader, region)
	w.Header().Set(cloudctx.PartitionHeader, partition)
	if path != req.URL.Path {
		req = req.Clone(req.Context())
		u := *req.URL
		u.Path = path
		u.RawPath = ""
		req.URL = &u
	}

	r.mu.RLock()
	svcName, mux := r.resolveServiceLocked(provider, req)
	r.mu.RUnlock()
	if mux == nil {
		writeUnknownService(w)
		return
	}
	r.mu.RLock()
	interceptors := append([]Interceptor(nil), r.interceptors...)
	r.mu.RUnlock()
	// The enabled check runs inside auth/workspace interceptors so it observes
	// the resolved request workspace rather than always reading "default".
	dispatch := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.enabledFunc != nil && !r.enabledFunc(provider, svcName, req) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"error":"service disabled","provider":"` + provider + `","service":"` + svcName + `"}`))
			return
		}
		mux.ServeHTTP(w, req)
	})
	h := r.wrapProviderCall(provider, svcName, dispatch)
	for i := len(interceptors) - 1; i >= 0; i-- {
		h = interceptors[i](provider, svcName, h)
	}
	h.ServeHTTP(w, req)
}

func requestLocation(provider string, req *http.Request, cfg Config) (string, string, string) {
	region := strings.ToLower(strings.TrimSpace(req.Header.Get(cloudctx.RegionHeader)))
	if region == "" && provider == "aws" {
		region, _ = sigV4Scope(req)
	}
	if region == "" {
		switch provider {
		case "azure":
			region = "eastus"
		case "gcp":
			region = "us-central1"
		default:
			region = cfg.DefaultRegion
			if region == "" {
				region = "us-east-1"
			}
		}
	}
	if !cloudctx.ValidRegion(region) {
		return "", "", "invalid " + cloudctx.RegionHeader
	}
	partition := strings.ToLower(strings.TrimSpace(req.Header.Get(cloudctx.PartitionHeader)))
	if partition == "" {
		partition = provider
		if provider == "aws" {
			switch {
			case strings.HasPrefix(region, "us-gov-"):
				partition = "aws-us-gov"
			case strings.HasPrefix(region, "cn-"):
				partition = "aws-cn"
			}
		}
	}
	if !validPartitionForProvider(provider, partition) || !partitionMatchesProvider(provider, partition) {
		return "", "", "invalid " + cloudctx.PartitionHeader + " for provider " + provider
	}
	return region, partition, ""
}

func validPartitionForProvider(provider, partition string) bool {
	switch provider {
	case "aws", "azure", "gcp":
		return cloudctx.ValidPartition(partition)
	default:
		return cloudctx.ValidRegion(partition)
	}
}

func partitionMatchesProvider(provider, partition string) bool {
	switch provider {
	case "aws":
		return strings.HasPrefix(partition, "aws")
	case "azure":
		return strings.HasPrefix(partition, "azure")
	case "gcp":
		return partition == "gcp"
	default:
		// Custom plugin providers use their validated provider DNS label as
		// the partition without broadening any built-in cloud rule.
		return partition == provider && cloudctx.ValidRegion(partition)
	}
}

// resolveProvider implements steps 1-3 of SPEC §3.3 and returns the provider
// plus the (possibly prefix-stripped) path the service should see.
func (r *Router) resolveProvider(req *http.Request) (provider, path string) {
	p := req.URL.Path
	r.mu.RLock()
	providers := append([]string(nil), r.providers...)
	r.mu.RUnlock()
	// 1. Path prefix.
	for _, prov := range providers {
		if p == "/"+prov {
			return prov, "/"
		}
		if strings.HasPrefix(p, "/"+prov+"/") {
			return prov, strings.TrimPrefix(p, "/"+prov)
		}
	}
	// 2. Host header: {provider}.localhost and *. subdomains.
	host := req.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(host)
	for _, prov := range providers {
		if host == prov+".localhost" || strings.HasSuffix(host, "."+prov+".localhost") {
			return prov, p
		}
	}
	// 3. AWS implicit (endpoint-override SDK/CLI calls on the bare host).
	if awsImplicitProvider(req) {
		return "aws", p
	}
	return "", p
}

// awsImplicitProvider reports whether the request carries any AWS signal
// (target header, Action=, or SigV4 authorization).
func awsImplicitProvider(req *http.Request) bool {
	if req.Header.Get("X-Amz-Target") != "" {
		return true
	}
	if awsAction(req) != "" {
		return true
	}
	return sigV4Service(req) != ""
}

// resolveServiceLocked picks the service within a provider. Callers hold r.mu.
func (r *Router) resolveServiceLocked(provider string, req *http.Request) (string, *http.ServeMux) {
	// AWS implicit service signals (SPEC §3.3 step 3) take priority.
	if provider == "aws" {
		if name := awsImplicitService(req); name != "" {
			if nm, ok := r.byName[provider][name]; ok {
				return nm.name, nm.mux
			}
		}
	}
	// Probe service muxes and keep the most specific matching pattern.
	// Root catch-alls ("POST /" query-protocol endpoints) are excluded: they
	// are reached via the implicit signals above, not by path.
	best, bestName := "", ""
	var bestMux *http.ServeMux
	for _, nm := range r.services[provider] {
		h, pattern := nm.mux.Handler(req)
		if pattern == "" || patternPath(pattern) == "/" || isMuxRedirect(h) {
			continue
		}
		if len(pattern) > len(best) {
			best, bestName, bestMux = pattern, nm.name, nm.mux
		}
	}
	if bestMux != nil {
		return bestName, bestMux
	}
	// Path-style S3 fallback for bucket-style paths (/{bucket}/{key}).
	if provider == "aws" && len(req.URL.Path) > 1 {
		if nm, ok := r.byName[provider]["s3"]; ok {
			return nm.name, nm.mux
		}
	}
	return "", nil
}

// isMuxRedirect reports whether ServeMux.Handler returned its internal
// canonicalization redirect (e.g. for "/" against /{bucket}/{key...}), which
// must not count as a service match during probing.
func isMuxRedirect(h http.Handler) bool {
	return reflect.TypeOf(h).String() == "*http.redirectHandler"
}

// patternPath strips the optional method qualifier from a ServeMux pattern.
func patternPath(pattern string) string {
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		return pattern[i+1:]
	}
	return pattern
}

// awsImplicitService derives the AWS service name from the implicit signals,
// in order: X-Amz-Target, Action=, SigV4 credential scope.
func awsImplicitService(req *http.Request) string {
	// Several AWS control planes share a SigV4 signing name. Their stable REST
	// prefixes disambiguate them before target/action/scope resolution.
	switch {
	case strings.HasPrefix(req.URL.Path, "/v2/apis"):
		return "apigatewayv2"
	case strings.HasPrefix(req.URL.Path, "/v2/email"):
		return "sesv2"
	}
	if target := req.Header.Get("X-Amz-Target"); target != "" {
		prefix := target
		if i := strings.IndexByte(prefix, '.'); i >= 0 {
			prefix = prefix[:i]
		}
		return awsTargetService(prefix)
	}
	if action := awsAction(req); action != "" {
		if name := awsActionService(action); name != "" {
			return name
		}
	}
	return sigV4Service(req)
}

// awsTargetService normalizes an X-Amz-Target prefix ("DynamoDB_20120810",
// "logs_20140328", "secretsmanager") to a service name.
func awsTargetService(prefix string) string {
	p := strings.ToLower(prefix)
	if strings.HasPrefix(p, "awswaf_20150824") {
		return "waf"
	}
	if strings.HasPrefix(p, "awswaf_20190729") {
		return "wafv2"
	}
	if i := strings.IndexByte(p, '_'); i >= 0 {
		p = p[:i]
	}
	switch p {
	case "dynamodb":
		return "dynamodb"
	case "secretsmanager":
		return "secretsmanager"
	case "logs", "cloudwatchlogs":
		return "logs"
	case "amazonec2containerservicev20141113", "ecs":
		return "ecs"
	case "awswaf", "wafv2":
		return "wafv2"
	case "amazonec2containerregistry", "ecr":
		return "ecr"
	case "trentservice", "kms":
		return "kms"
	case "amazonssm", "ssm":
		return "ssm"
	case "awsevents", "events", "eventbridge":
		return "events"
	case "kinesis":
		return "kinesis"
	case "graniteserviceversion20100801", "monitoring", "cloudwatch":
		return "cloudwatch"
	case "awsstepfunctions", "states", "stepfunctions":
		return "stepfunctions"
	case "certificatemanager", "acm":
		return "acm"
	case "dynamodbstreams":
		return "dynamodbstreams"
	case "firehose":
		return "firehose"
	case "awsglue", "glue":
		return "glue"
	case "amazonathena", "athena":
		return "athena"
	case "ebs":
		return "ebs"
	case "awscognitoidentityproviderservice", "cognitoidentityprovider", "cognito-idp", "cognito":
		return "cognito"
	case "appsync":
		return "appsync"
	case "route53autonaming", "servicediscovery", "cloudmap":
		return "cloudmap"
	case "appconfig":
		return "appconfig"
	case "backup", "cryocontrollerfrontendservice":
		return "backup"
	case "cloudtrail":
		return "cloudtrail"
	case "starlingdoveservice", "config":
		return "config"
	case "resourcegroups", "resource-groups":
		return "resourcegroups"
	case "cloudcontrol", "cloudcontrolapi":
		return "cloudcontrol"
	case "inspector2":
		return "inspector2"
	case "awsorganizationsv20161128", "organizations":
		return "organizations"
	case "account":
		return "account"
	case "bedrock":
		return "bedrock"
	case "awsiotservice", "iot":
		return "iot"
	case "scheduler":
		return "scheduler"
	case "transferservice", "transfer":
		return "transfer"
	case "batch":
		return "batch"
	case "dsql":
		return "dsql"
	case "awsrdsdataservice", "rdsdata", "rds-data":
		return "rdsdata"
	case "s3tables":
		return "s3tables"
	case "s3files":
		return "s3files"
	case "awswafclassic", "waf":
		return "waf"
	default:
		return p
	}
}

// awsAction extracts the Action= parameter from the query string or a form
// POST body (restoring the body afterwards).
func awsAction(req *http.Request) string {
	if a := req.URL.Query().Get("Action"); a != "" {
		return a
	}
	ct := req.Header.Get("Content-Type")
	if req.Method != http.MethodPost ||
		(!strings.HasPrefix(ct, "application/x-www-form-urlencoded") &&
			!strings.HasPrefix(ct, "application/x-amz-json")) {
		return ""
	}
	body, ok := readAndRestore(req)
	if !ok {
		return ""
	}
	if strings.HasPrefix(ct, "application/x-amz-json") {
		// JSON protocol posts carry Action only as a query param; handled above.
		return ""
	}
	vals, err := parseFormValues(body)
	if err != nil {
		return ""
	}
	return vals.Get("Action")
}

// awsActionService maps query-protocol Action names to services. Exact table
// first (SPEC §5 operation lists), then prefix heuristics.
func awsActionService(action string) string {
	if name, ok := awsActionTable[action]; ok {
		return name
	}
	switch {
	case strings.Contains(action, "DBInstance"):
		return "rds"
	case strings.Contains(action, "Queue"),
		strings.Contains(action, "Message"):
		return "sqs"
	case strings.Contains(action, "Topic"),
		strings.Contains(action, "Subscription"),
		action == "Publish":
		return "sns"
	case strings.HasPrefix(action, "AssumeRole"),
		strings.Contains(action, "SessionToken"),
		strings.Contains(action, "CallerIdentity"):
		return "sts"
	case strings.Contains(action, "User"),
		strings.Contains(action, "Role"),
		strings.Contains(action, "Policy"):
		return "iam"
	case strings.Contains(action, "Instance"),
		strings.Contains(action, "SecurityGroup"),
		strings.Contains(action, "Vpc"),
		strings.Contains(action, "Subnet"):
		return "ec2"
	}
	return ""
}

// awsActionTable is the exact Action → service table for SPEC §5 query-protocol
// operations.
var awsActionTable = map[string]string{
	// SQS
	"CreateQueue": "sqs", "GetQueueUrl": "sqs", "ListQueues": "sqs",
	"DeleteQueue": "sqs", "SendMessage": "sqs", "SendMessageBatch": "sqs",
	"ReceiveMessage": "sqs", "DeleteMessage": "sqs", "DeleteMessageBatch": "sqs",
	"PurgeQueue": "sqs", "GetQueueAttributes": "sqs", "SetQueueAttributes": "sqs",
	// SNS
	"CreateTopic": "sns", "ListTopics": "sns", "DeleteTopic": "sns",
	"Subscribe": "sns", "Publish": "sns", "ListSubscriptions": "sns",
	"ListSubscriptionsByTopic": "sns", "Unsubscribe": "sns",
	// IAM
	"CreateUser": "iam", "GetUser": "iam", "ListUsers": "iam", "DeleteUser": "iam",
	"CreateRole": "iam", "GetRole": "iam", "ListRoles": "iam", "DeleteRole": "iam",
	"PutRolePolicy": "iam", "AttachRolePolicy": "iam",
	// STS
	"AssumeRole": "sts", "GetCallerIdentity": "sts", "GetSessionToken": "sts",
	// EC2
	"RunInstances": "ec2", "DescribeInstances": "ec2", "TerminateInstances": "ec2",
	"CreateSecurityGroup": "ec2", "DescribeSecurityGroups": "ec2", "DeleteSecurityGroup": "ec2",
	"AuthorizeSecurityGroupIngress": "ec2",
	"CreateVpc":                     "ec2", "DescribeVpcs": "ec2", "DeleteVpc": "ec2",
	"CreateSubnet": "ec2", "DescribeSubnets": "ec2", "DeleteSubnet": "ec2",
	// RDS
	"CreateDBInstance": "rds", "DescribeDBInstances": "rds", "DeleteDBInstance": "rds",
	// CloudWatch Metrics
	"PutMetricData": "cloudwatch", "ListMetrics": "cloudwatch",
	"GetMetricStatistics": "cloudwatch", "GetMetricData": "cloudwatch",
	// Elastic Load Balancing v2
	"CreateLoadBalancer": "elbv2", "DescribeLoadBalancers": "elbv2", "DeleteLoadBalancer": "elbv2",
	"CreateTargetGroup": "elbv2", "DescribeTargetGroups": "elbv2", "DeleteTargetGroup": "elbv2",
	// Auto Scaling
	"CreateAutoScalingGroup": "autoscaling", "UpdateAutoScalingGroup": "autoscaling",
	"DescribeAutoScalingGroups": "autoscaling", "DeleteAutoScalingGroup": "autoscaling",
	// CloudFormation
	"CreateStack": "cloudformation", "UpdateStack": "cloudformation", "DescribeStacks": "cloudformation",
	"ListStacks": "cloudformation", "DeleteStack": "cloudformation", "GetTemplate": "cloudformation",
	// SES v1
	"VerifyEmailIdentity": "ses", "VerifyDomainIdentity": "ses", "ListIdentities": "ses",
	"DeleteIdentity": "ses", "GetIdentityVerificationAttributes": "ses", "SendEmail": "ses", "SendRawEmail": "ses",
	// EMR
	"RunJobFlow": "emr", "ListClusters": "emr", "DescribeCluster": "emr", "TerminateJobFlows": "emr",
	// ElastiCache
	"CreateCacheCluster": "elasticache", "DescribeCacheClusters": "elasticache", "DeleteCacheCluster": "elasticache",
}

// sigV4Service extracts the service from a SigV4 Authorization credential
// scope: AWS4-HMAC-SHA256 Credential=<akid>/<date>/<region>/<service>/aws4_request.
func sigV4Service(req *http.Request) string {
	_, service := sigV4Scope(req)
	return service
}

func sigV4Scope(req *http.Request) (region, service string) {
	auth := req.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256") {
		return "", ""
	}
	rest := strings.TrimPrefix(auth, "AWS4-HMAC-SHA256")
	for _, part := range strings.Split(rest, ",") {
		part = strings.TrimSpace(part)
		if !strings.HasPrefix(part, "Credential=") {
			continue
		}
		fields := strings.Split(strings.TrimPrefix(part, "Credential="), "/")
		if len(fields) >= 5 {
			region = fields[2]
			switch fields[3] {
			case "monitoring":
				return region, "cloudwatch"
			case "states":
				return region, "stepfunctions"
			case "elasticloadbalancing":
				return region, "elbv2"
			case "email":
				return region, "ses"
			case "elasticmapreduce":
				return region, "emr"
			case "elasticfilesystem":
				return region, "efs"
			case "es":
				return region, "opensearch"
			case "cognito-idp":
				return region, "cognito"
			case "servicediscovery":
				return region, "cloudmap"
			case "resource-groups":
				return region, "resourcegroups"
			case "cloudcontrolapi":
				return region, "cloudcontrol"
			case "rds-data":
				return region, "rdsdata"
			case "waf-regional":
				return region, "waf"
			default:
				return region, fields[3]
			}
		}
	}
	return "", ""
}

// writeUnknownService is the SPEC §3.3 step-5 response.
func writeUnknownService(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	json.NewEncoder(w).Encode(map[string]string{
		"error": "unknown service",
		"hint":  "use /aws/, /azure/, /gcp/ prefixes",
	})
}
