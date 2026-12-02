#!/bin/sh

# Exercise the release image through its public HTTP surface. The target must
# be a disposable Nimbus instance because this script creates and deletes the
# workspace named by NIMBUS_SMOKE_WORKSPACE.

set -eu

endpoint=${NIMBUS_SMOKE_ENDPOINT:-http://127.0.0.1:1704}
admin_password=${NIMBUS_SMOKE_ADMIN_PASSWORD:-}
workspace=${NIMBUS_SMOKE_WORKSPACE:-release-smoke}
dashboard_expected=$(printf '%s' "${NIMBUS_SMOKE_DASHBOARD_ENABLED:-1}" | tr '[:upper:]' '[:lower:]')
script_dir=$(CDPATH= cd "$(dirname "$0")" && pwd)
expected_version=${NIMBUS_SMOKE_EXPECT_VERSION:-$(tr -d '[:space:]' <"$script_dir/../VERSION")}

if [ -z "$admin_password" ]; then
	printf '%s\n' "NIMBUS_SMOKE_ADMIN_PASSWORD is required" >&2
	exit 2
fi

smoke_dir=$(mktemp -d "${TMPDIR:-/tmp}/nimbus-runtime-smoke.XXXXXX")
cleanup() {
	case "$smoke_dir" in
		"${TMPDIR:-/tmp}"/nimbus-runtime-smoke.*) rm -rf "$smoke_dir" ;;
	esac
}
trap cleanup EXIT HUP INT TERM

cookie_jar="$smoke_dir/cookies"
auth_json="$smoke_dir/auth.json"
token_json="$smoke_dir/token.json"
services_json="$smoke_dir/services.json"
engines_json="$smoke_dir/engines.json"
session_json="$smoke_dir/session.json"
session_finish_json="$smoke_dir/session-finish.json"
ecr_json="$smoke_dir/ecr.json"
apigateway_json="$smoke_dir/apigateway.json"
analytics_json="$smoke_dir/analytics.json"
evidence_archive="$smoke_dir/evidence.tar.gz"
resources_json="$smoke_dir/resources.json"
delete_json="$smoke_dir/delete.json"
delete_result_json="$smoke_dir/delete-result.json"
quota_headers="$smoke_dir/quota-headers"
quota_body="$smoke_dir/quota-body.json"
lock_json="$smoke_dir/lock.json"
usage_json="$smoke_dir/usage.json"
retention_json="$smoke_dir/retention.json"
siem_json="$smoke_dir/siem.json"
siem_deliveries_json="$smoke_dir/siem-deliveries.json"
support_headers="$smoke_dir/support-headers"
support_archive="$smoke_dir/support.tar.gz"
support_sinks="$smoke_dir/support-sinks.json"
fidelity_capture_json="$smoke_dir/fidelity-capture.json"
fidelity_replay_json="$smoke_dir/fidelity-replay.json"
fidelity_diffs_json="$smoke_dir/fidelity-diffs.json"
replication_source_json="$smoke_dir/replication-source.json"
replication_run_json="$smoke_dir/replication-run.json"
metrics_text="$smoke_dir/metrics.txt"
dashboard_html="$smoke_dir/dashboard.html"
openapi_yaml="$smoke_dir/openapi.yaml"

health_json=$(curl -fsS "$endpoint/api/v1/health")
test "$(printf '%s' "$health_json" | jq -r '.version')" = "$expected_version"
test "$(printf '%s' "$health_json" | jq -r '.status')" = "ok"
printf '%s' "$health_json" | jq -e \
	'.providers.aws.services == 63 and .providers.azure.services == 7 and .providers.gcp.services == 7' >/dev/null
curl -fsS "$endpoint/api/v1/ready" | jq -e '.status == "ready"' >/dev/null
curl -fsS -o "$metrics_text" "$endpoint/metrics"
grep -q 'nimbus_db_up 1' "$metrics_text"
grep -q "nimbus_build_info{version=\"$expected_version\"} 1" "$metrics_text"

case "$dashboard_expected" in
	1|true|yes|on)
		for dashboard_path in workspaces observability governance fidelity; do
			curl -fsS -o "$dashboard_html" "$endpoint/dashboard/$dashboard_path"
			grep -q '<div id="root"></div>' "$dashboard_html"
		done
		;;
	0|false|no|off)
		curl -fsS "$endpoint/" | jq -e \
			'.status == "ok" and .mode == "headless" and .dashboard_enabled == false' >/dev/null
		dashboard_status=$(curl -sS -o "$dashboard_html" -w '%{http_code}' "$endpoint/dashboard/resources")
		test "$dashboard_status" = "404"
		jq -e '.error == "dashboard disabled"' "$dashboard_html" >/dev/null
		;;
	*)
		printf '%s\n' "NIMBUS_SMOKE_DASHBOARD_ENABLED must be a boolean" >&2
		exit 2
		;;
esac
curl -fsS -o "$openapi_yaml" "$endpoint/openapi.yaml"
grep -q '/api/v1/analytics/requests:' "$openapi_yaml"
grep -q '/api/v1/governance/status:' "$openapi_yaml"
grep -q '/api/v1/fidelity/captures:' "$openapi_yaml"
grep -q '/api/v1/fidelity/replication/sources:' "$openapi_yaml"
grep -q '/api/v1/fidelity/fixtures:' "$openapi_yaml"
grep -q '/api/v1/plugins:' "$openapi_yaml"
grep -q '/api/v1/events:' "$openapi_yaml"
grep -q '/api/v1/mocks:' "$openapi_yaml"
grep -q '/api/v1/terraform/validate:' "$openapi_yaml"
grep -q '/api/v1/marketplace/modules:' "$openapi_yaml"
grep -q '/api/v1/marketplace/engines:' "$openapi_yaml"
grep -q '/api/v1/marketplace/custom-modules/resolve:' "$openapi_yaml"
grep -q '/api/v1/marketplace/validations:' "$openapi_yaml"
grep -q '/api/v1/marketplace/validations/{id}:' "$openapi_yaml"
grep -q '/api/v1/chaos/scenarios:' "$openapi_yaml"
grep -q '/api/v1/telemetry:' "$openapi_yaml"

curl -fsS -c "$cookie_jar" \
	-H 'Content-Type: application/json' \
	--data "{\"username\":\"admin\",\"password\":$(printf '%s' "$admin_password" | jq -Rs .)}" \
	"$endpoint/api/v1/auth/login" >"$auth_json"
jq -e '.user.username == "admin" and (.session | length > 20)' "$auth_json" >/dev/null

curl -fsS -b "$cookie_jar" -H 'X-Nimbus-Workspace: default' \
	"$endpoint/api/v1/telemetry" | jq -e '
  .enabled == false and
  (.data_policy | map(select(test("never request paths"))) | length == 1) and
  .current_preview.schema_version == 1 and
  .current_preview.provider_requests == {}
' >/dev/null

curl -fsS -b "$cookie_jar" -H 'X-Nimbus-Workspace: default' \
	"$endpoint/api/v1/marketplace/engines" >"$engines_json"
jq -e '
  .default == "terraform" and
  ([.engines[] | select(.id == "opentofu" and .name == "OpenTofu" and .available == true and .bundled == true and (.version | length > 0))] | length == 1) and
  ([.engines[] | select(.id == "terraform" and .name == "HashiCorp Terraform" and .available == true and .bundled == true and .bring_your_own == true and (.version | length > 0))] | length == 1)
' "$engines_json" >/dev/null

curl -fsS -b "$cookie_jar" -H 'X-Nimbus-Workspace: default' \
	"$endpoint/api/v1/services" >"$services_json"
jq -e '
  (.services | length == 77) and
  ([.services[] | select(.enabled != true)] | length == 0) and
  ([.services[] | select(
    .provider == "aws" and
    (.name == "apigateway" or .name == "apigatewayv2" or .name == "elbv2" or
     .name == "route53" or .name == "cloudfront" or .name == "acm" or
     .name == "autoscaling" or .name == "cloudformation" or
     .name == "dynamodbstreams" or .name == "firehose" or .name == "ses" or
     .name == "sesv2" or .name == "kafka" or .name == "glue" or
     .name == "athena" or .name == "ebs" or .name == "efs" or
     .name == "emr" or .name == "elasticache" or .name == "opensearch")
  )] | length == 20)
  and ([.services[] | select(
    .provider == "aws" and
    (.name == "cognito" or .name == "appsync" or .name == "cloudmap" or
     .name == "appconfig" or .name == "backup" or .name == "cloudtrail" or
     .name == "config" or .name == "resourcegroups" or
     .name == "cloudcontrol" or .name == "inspector2" or
     .name == "organizations" or .name == "account" or
     .name == "bedrock" or .name == "iot" or .name == "scheduler" or
     .name == "transfer" or .name == "batch" or .name == "dsql" or
     .name == "rdsdata" or .name == "s3tables" or .name == "s3files" or
     .name == "waf")
  )] | length == 22)
' "$services_json" >/dev/null

curl -fsS -b "$cookie_jar" -H 'X-Nimbus-Workspace: default' \
	"$endpoint/api/v1/regions" | jq -e '
  (.partitions.aws | index("aws-us-gov")) != null and
  (.partitions.aws | index("aws-cn")) != null and
  .selection_headers.region == "X-Nimbus-Region" and
  .selection_headers.partition == "X-Nimbus-Partition"
' >/dev/null

curl -fsS -b "$cookie_jar" \
	-H 'Content-Type: application/json' \
	--data "{\"name\":$(printf '%s' "$workspace" | jq -Rs .),\"display_name\":\"Release smoke\"}" \
	"$endpoint/api/v1/workspaces" | jq -e --arg workspace "$workspace" '.workspace.name == $workspace' >/dev/null

curl -fsS -b "$cookie_jar" \
	-H 'Content-Type: application/json' \
	--data "{\"name\":\"release-smoke\",\"role\":\"developer\",\"workspace\":$(printf '%s' "$workspace" | jq -Rs .),\"service_scopes\":[\"aws/s3\",\"aws/ecr\",\"aws/apigatewayv2\"],\"expires_in_s\":3600}" \
	"$endpoint/api/v1/tokens" >"$token_json"
token=$(jq -r '.plaintext' "$token_json")
case "$token" in
	nim_*) ;;
	*) printf '%s\n' "token mint did not return a Nimbus token" >&2; exit 1 ;;
esac

terraform_state_json='{"version":4,"resources":[{"mode":"managed","type":"aws_s3_bucket","name":"tf-assets","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"bucket":"tf-assets"}}]},{"mode":"managed","type":"github_repository","name":"nimbus","provider":"provider[\"registry.terraform.io/integrations/github\"]","instances":[{"attributes":{"name":"nimbus"}}]}]}'
curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data "$terraform_state_json" \
	"$endpoint/api/v1/terraform/validate" | jq -e '
	.valid == true and .can_import == true and .total == 2 and
	.supported == 1 and .unsupported == 1 and .ignored == 0 and
	.importable_instances == 1 and
	([.resources[] | select(.type == "github_repository" and .provider == "github" and .status == "unsupported")] | length == 1)
' >/dev/null

curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data "$terraform_state_json" \
	"$endpoint/api/v1/terraform/import" | jq -e '
	.imported == 1 and .ignored == 0 and (.skipped | length) == 1 and
	.skipped[0].type == "github_repository" and
	.validation.supported == 1 and .validation.unsupported == 1 and
	([.logs[] | select(.action == "imported" and .address == "aws_s3_bucket.tf-assets")] | length) == 1 and
	([.logs[] | select(.action == "unsupported" and .address == "github_repository.nimbus")] | length) == 1
' >/dev/null

session_id=release-smoke-session
curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data "{\"id\":\"$session_id\",\"name\":\"Packaged runtime smoke\",\"source\":\"release-gate\"}" \
	"$endpoint/api/v1/sessions" >"$session_json"
jq -e --arg id "$session_id" '.session.id == $id and .session.status == "running"' \
	"$session_json" >/dev/null

sigv4='AWS4-HMAC-SHA256 Credential=nimbus/20260827/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00'
curl -fsS -o /dev/null -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "X-Nimbus-Session: $session_id" \
	-H "Authorization: $sigv4" "$endpoint/aws/release-smoke-bucket"
curl -fsS -o /dev/null -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "X-Nimbus-Session: $session_id" \
	-H "Authorization: $sigv4" -H 'Content-Type: text/plain' \
	--data 'packaged runtime smoke' "$endpoint/aws/release-smoke-bucket/probe.txt"

ecr_sigv4='AWS4-HMAC-SHA256 Credential=nimbus/20260827/us-east-1/ecr/aws4_request, SignedHeaders=host, Signature=00'
curl -fsS -X POST \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "X-Nimbus-Session: $session_id" -H "Authorization: $ecr_sigv4" \
	-H 'Content-Type: application/x-amz-json-1.1' \
	-H 'X-Amz-Target: AmazonEC2ContainerRegistry_V20150921.CreateRepository' \
	--data '{"repositoryName":"release-smoke-repo"}' "$endpoint/aws/" >"$ecr_json"
jq -e '.repository.repositoryName == "release-smoke-repo"' "$ecr_json" >/dev/null

api_sigv4='AWS4-HMAC-SHA256 Credential=nimbus/20260827/us-gov-west-1/execute-api/aws4_request, SignedHeaders=host, Signature=00'
curl -fsS -X POST \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "X-Nimbus-Session: $session_id" -H "Authorization: $api_sigv4" \
	-H 'X-Nimbus-Region: us-gov-west-1' -H 'X-Nimbus-Partition: aws-us-gov' \
	-H 'Content-Type: application/json' --data '{"Name":"release-smoke-api","ProtocolType":"HTTP"}' \
	"$endpoint/aws/v2/apis" >"$apigateway_json"
jq -e '.Name == "release-smoke-api" and .ProtocolType == "HTTP"' "$apigateway_json" >/dev/null

curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/analytics/requests?window=1h&bucket=5m&provider=aws" >"$analytics_json"
jq -e '.totals.requests >= 4 and .totals.errors == 0 and (.services | length >= 2)' \
	"$analytics_json" >/dev/null

curl -fsS -X PATCH -H "Authorization: Bearer $token" \
	-H "X-Nimbus-Workspace: $workspace" -H "X-Nimbus-Session: $session_id" \
	-H 'Content-Type: application/json' \
	--data '{"status":"passed","exit_code":0,"summary":"Packaged runtime smoke passed"}' \
	"$endpoint/api/v1/sessions/$session_id" >"$session_finish_json"
jq -e '
  .session.status == "passed" and
  .session.exit_code == 0 and
  .session.request_count >= 3 and
  .session.final_resource_count >= 2
' "$session_finish_json" >/dev/null

curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/sessions/$session_id/evidence" >"$evidence_archive"
tar -tzf "$evidence_archive" | grep -qx 'manifest.json'
tar -tzf "$evidence_archive" | grep -qx 'requests.json'
tar -tzf "$evidence_archive" | grep -qx 'audit.json'
tar -tzf "$evidence_archive" | grep -qx 'topology.json'
tar -tzf "$evidence_archive" | grep -qx 'findings.sarif'
tar -tzf "$evidence_archive" | grep -qx 'junit.xml'
tar -xOzf "$evidence_archive" manifest.json | jq -e \
	--arg id "$session_id" '.format_version == 1 and .session.id == $id and .counts.requests >= 3' >/dev/null

curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/resources" >"$resources_json"
jq -e '.resources | length > 0' "$resources_json" >/dev/null
jq -e '
  [.resources[] | select(
    .service == "apigatewayv2" and
    .region == "us-gov-west-1" and
    ((.attributes | fromjson).Name == "release-smoke-api") and
    ((.attributes | fromjson).Partition == "aws-us-gov")
  )] | length == 1
' "$resources_json" >/dev/null
jq '{ids: [.resources[].id]}' "$resources_json" >"$delete_json"

curl -fsS -X DELETE -H 'Content-Type: application/json' \
	-H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	--data-binary "@$delete_json" "$endpoint/api/v1/resources" >"$delete_result_json"
jq -e '.requested > 0 and (.deleted | length > 0) and (.failed | length == 0)' \
	"$delete_result_json" >/dev/null

curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/resources" | jq -e '.resources | length == 0' >/dev/null

# Fidelity: record a native emulator request, replay it only inside a disposable
# Nimbus workspace, inspect its score/diff, then hydrate and source-prune a
# sanitized push inventory.
curl -fsS -X POST -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data '{"name":"runtime-s3-fidelity","source":"emulator","provider":"aws","service":"s3","method":"PUT","path_pattern":"/fidelity-smoke-bucket"}' \
	"$endpoint/api/v1/fidelity/captures" >"$fidelity_capture_json"
capture_id=$(jq -r '.id' "$fidelity_capture_json")
case "$capture_id" in
	cap_*) ;;
	*) printf '%s\n' "fidelity capture creation failed" >&2; exit 1 ;;
esac

curl -fsS -o /dev/null -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/fidelity-smoke-bucket"
curl -fsS -X POST -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/fidelity/captures/$capture_id/stop" | jq -e \
	'.status == "stopped" and .interaction_count == 1' >/dev/null
curl -fsS -X POST -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' --data '{}' \
	"$endpoint/api/v1/fidelity/captures/$capture_id/replay" >"$fidelity_replay_json"
jq -e '.status == "completed" and .isolated == true and .total == 1 and .matched == 1 and .mismatched == 0 and .errors == 0' \
	"$fidelity_replay_json" >/dev/null
replay_id=$(jq -r '.id' "$fidelity_replay_json")
replay_workspace=$(jq -r '.target_workspace' "$fidelity_replay_json")
curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/fidelity/replays/$replay_id/diffs" >"$fidelity_diffs_json"
jq -e '(.diffs | length) == 1 and .diffs[0].outcome == "matched"' "$fidelity_diffs_json" >/dev/null
curl -fsS -b "$cookie_jar" "$endpoint/api/v1/workspaces" | jq -e --arg workspace "$replay_workspace" \
	'[.workspaces[] | select(.name == $workspace)] | length == 0' >/dev/null
curl -fsS -o /dev/null -X DELETE \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/fidelity-smoke-bucket"
curl -fsS -o /dev/null -X DELETE -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/fidelity/captures/$capture_id"

curl -fsS -X POST -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data '{"name":"runtime-push","provider":"aws","mode":"push","prune":true,"conflict_policy":"skip","enabled":true}' \
	"$endpoint/api/v1/fidelity/replication/sources" >"$replication_source_json"
source_id=$(jq -r '.id' "$replication_source_json")
jq -e '.mode == "push" and .prune == true and (has("authorization_env") | not)' \
	"$replication_source_json" >/dev/null
curl -fsS -X POST -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data '{"format":"nimbus-inventory-v1","resources":[{"external_id":"runtime/remote/one","provider":"aws","service":"custom","type":"thing","name":"fidelity-mirror","region":"us-east-1","attributes":{"password":"must-not-persist","tag":"runtime"}}]}' \
	"$endpoint/api/v1/fidelity/replication/sources/$source_id/inventory" >"$replication_run_json"
jq -e '.status == "completed" and .imported == 1 and .registry_only == 1 and .errors == 0' \
	"$replication_run_json" >/dev/null
curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/resources" | jq -e \
	'[.resources[] | select(.id == "aws/custom/thing/fidelity-mirror") | (.attributes | fromjson) | select(.password == "[REDACTED]" and .tag == "runtime")] | length == 1' >/dev/null
curl -fsS -X POST -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' --data '{"format":"nimbus-inventory-v1","resources":[]}' \
	"$endpoint/api/v1/fidelity/replication/sources/$source_id/inventory" | jq -e \
	'.status == "completed" and .pruned == 1 and .errors == 0' >/dev/null
curl -fsS -H "Authorization: Bearer $token" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/resources" | jq -e \
	'[.resources[] | select(.id == "aws/custom/thing/fidelity-mirror")] | length == 0' >/dev/null
curl -fsS -o /dev/null -X DELETE -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/fidelity/replication/sources/$source_id"

# Enterprise governance: save policy, prove admission compensation, exercise
# owner locks, wait for durable metering, run retention, deliver signed SIEM
# data, and inspect the packaged redacted support archive.
curl -fsS -X PUT -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data '{"max_resources":1,"max_requests_per_minute":0,"max_monthly_cost":0,"max_storage_bytes":0,"audit_retention_days":1,"request_retention_days":1}' \
	"$endpoint/api/v1/governance/quota" | jq -e --arg workspace "$workspace" \
	'.workspace == $workspace and .max_resources == 1 and .audit_retention_days == 1' >/dev/null

curl -fsS -o /dev/null -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/governance-smoke-one"
quota_status=$(curl -sS -D "$quota_headers" -o "$quota_body" -w '%{http_code}' -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/governance-smoke-two")
test "$quota_status" = "429"
grep -qi '^X-Nimbus-Quota-Rejected: true' "$quota_headers"
jq -e '.code == "governance_quota_exceeded"' "$quota_body" >/dev/null
curl -fsS -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/governance/status" | jq -e \
	'.quota.max_resources == 1 and .current.resources == 1' >/dev/null

curl -fsS -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data '{"provider":"aws","service":"s3","path_pattern":"/governance-locked","owner":"release-smoke-owner","reason":"packaged governance gate","ttl_seconds":300}' \
	"$endpoint/api/v1/governance/locks" >"$lock_json"
lock_id=$(jq -r '.id' "$lock_json")
case "$lock_id" in
	lock_*) ;;
	*) printf '%s\n' "governance lock creation failed" >&2; exit 1 ;;
esac
locked_status=$(curl -sS -o /dev/null -w '%{http_code}' -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/governance-locked")
test "$locked_status" = "423"

curl -fsS -o /dev/null -X DELETE \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/governance-smoke-one"
curl -fsS -o /dev/null -X DELETE -b "$cookie_jar" \
	-H "X-Nimbus-Workspace: $workspace" -H 'X-Nimbus-Lock-Owner: release-smoke-owner' \
	"$endpoint/api/v1/governance/locks/$lock_id"
curl -fsS -o /dev/null -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/governance-locked"
curl -fsS -o /dev/null -X DELETE \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/governance-locked"

usage_attempt=0
while [ "$usage_attempt" -lt 20 ]; do
	curl -fsS -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
		"$endpoint/api/v1/governance/usage" >"$usage_json"
	if jq -e '([.chargeback[].requests] | add // 0) >= 6' "$usage_json" >/dev/null; then
		break
	fi
	usage_attempt=$((usage_attempt + 1))
	sleep 1
done
jq -e '([.chargeback[].requests] | add // 0) >= 6 and (.rows | length > 0)' "$usage_json" >/dev/null

curl -fsS -X POST -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/governance/retention/runs" >"$retention_json"
jq -e --arg workspace "$workspace" \
	'.id > 0 and .workspace == $workspace and .run_by == "admin" and (.completed_at | length > 0)' \
	"$retention_json" >/dev/null

siem_secret='nimbus-runtime-smoke-siem-secret'
curl -fsS -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	-H 'Content-Type: application/json' \
	--data "{\"name\":\"runtime-smoke\",\"url\":\"http://127.0.0.1:1704/api/v1/auth/logout\",\"format\":\"json\",\"secret\":\"$siem_secret\",\"batch_size\":100}" \
	"$endpoint/api/v1/governance/siem/sinks" >"$siem_json"
siem_id=$(jq -r '.id' "$siem_json")
jq -e '.secret_configured == true and (has("secret") | not)' "$siem_json" >/dev/null
curl -fsS -X POST -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/governance/siem/sinks/$siem_id/test" | jq -e \
	'.status == "delivered" and .http_status == 200' >/dev/null

delivery_attempt=0
while [ "$delivery_attempt" -lt 20 ]; do
	curl -fsS -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
		"$endpoint/api/v1/governance/siem/sinks/$siem_id/deliveries" >"$siem_deliveries_json"
	if jq -e '[.deliveries[] | select(.status == "delivered")] | length > 0' "$siem_deliveries_json" >/dev/null; then
		break
	fi
	delivery_attempt=$((delivery_attempt + 1))
	sleep 1
done
jq -e '[.deliveries[] | select(.status == "delivered" and .event_count > 0)] | length > 0' \
	"$siem_deliveries_json" >/dev/null

curl -fsS -D "$support_headers" -o "$support_archive" -b "$cookie_jar" \
	-H "X-Nimbus-Workspace: $workspace" "$endpoint/api/v1/governance/support-bundle"
grep -qi '^X-Nimbus-Redacted: true' "$support_headers"
tar -tzf "$support_archive" | grep -qx 'manifest.json'
tar -tzf "$support_archive" | grep -qx 'governance/siem-sinks-redacted.json'
tar -xOzf "$support_archive" manifest.json | jq -e \
	'.format == "nimbus-support-v1" and .redacted == true' >/dev/null
tar -xOzf "$support_archive" governance/siem-sinks-redacted.json >"$support_sinks"
jq -e '.[] | select(.name == "runtime-smoke" and .secret_configured == true)' "$support_sinks" >/dev/null
if grep -Fq "$siem_secret" "$support_sinks"; then
	printf '%s\n' "redacted support archive leaked SIEM secret" >&2
	exit 1
fi
curl -fsS -o /dev/null -X DELETE -b "$cookie_jar" -H "X-Nimbus-Workspace: $workspace" \
	"$endpoint/api/v1/governance/siem/sinks/$siem_id"

curl -fsS -o /dev/null -b "$cookie_jar" -X DELETE "$endpoint/api/v1/workspaces/$workspace"
revoked_status=$(curl -sS -o /dev/null -w '%{http_code}' -X PUT \
	-H "X-Nimbus-Token: $token" -H "X-Nimbus-Workspace: $workspace" \
	-H "Authorization: $sigv4" "$endpoint/aws/revoked-token-must-fail")
test "$revoked_status" = "401"
curl -fsS "$endpoint/api/v1/ready" | jq -e '.status == "ready"' >/dev/null

printf '%s\n' "Nimbus $expected_version packaged-runtime smoke passed at $endpoint"
