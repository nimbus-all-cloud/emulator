#!/bin/sh

# Verify packaged multi-replica behavior against two Nimbus endpoints sharing
# one PostgreSQL database. The target database/workspace must be disposable.

set -eu

replica_a=${1:-}
replica_b=${2:-}
if [ -z "$replica_a" ] || [ -z "$replica_b" ]; then
	printf '%s\n' "usage: $0 REPLICA_A_ENDPOINT REPLICA_B_ENDPOINT" >&2
	exit 2
fi
replica_a=${replica_a%/}
replica_b=${replica_b%/}
run_id="ha-$(date +%s)"
api_name="$run_id-api"
bucket_name="$run_id-clock-bucket"
frozen_at=2035-06-07T08:09:10Z
rule_id=

ha_dir=$(mktemp -d "${TMPDIR:-/tmp}/nimbus-ha-smoke.XXXXXX")
cleanup() {
	# Restore shared controls even when an assertion or signal interrupts the
	# run. The endpoints are explicitly required to use a disposable database.
	if [ -n "$rule_id" ]; then
		curl --max-time 2 -sS -o /dev/null -X DELETE \
			"$replica_a/api/v1/chaos/rules/$rule_id" || true
	fi
	curl --max-time 2 -sS -o /dev/null -X DELETE \
		"$replica_a/api/v1/chaos/clock" || true
	case "$ha_dir" in
		"${TMPDIR:-/tmp}"/nimbus-ha-smoke.*) rm -rf "$ha_dir" ;;
	esac
}
trap cleanup EXIT HUP INT TERM

curl -fsS "$replica_a/api/v1/ready" | jq -e '.status == "ready"' >/dev/null
curl -fsS "$replica_b/api/v1/ready" | jq -e '.status == "ready"' >/dev/null

# An interrupted earlier verification may have left shared fault-injection
# state behind. Clear it before warming either replica's cache so this check is
# repeatable. Resource counts below remain dynamic because interrupted runs can
# also leave harmless registry rows until the final bulk cleanup.
curl -fsS "$replica_a/api/v1/chaos/rules" >"$ha_dir/rules.json"
jq -r '.rules[].id' "$ha_dir/rules.json" |
	while IFS= read -r stale_rule_id; do
		curl -fsS -o /dev/null -X DELETE \
			"$replica_a/api/v1/chaos/rules/$stale_rule_id"
	done
curl -fsS -o /dev/null -X DELETE "$replica_a/api/v1/chaos/clock"

# Start a feed on B before mutating through A. The provider request must arrive
# through the shared api_requests table, not process-local memory.
curl -sS -N --max-time 4 "$replica_b/api/v1/requests/stream" \
	>"$ha_dir/stream.txt" 2>/dev/null &
stream_pid=$!
sleep 0.3

curl -fsS -X POST \
	-H 'Content-Type: application/json' \
	-H 'X-Nimbus-Region: us-gov-west-1' \
	-H 'X-Nimbus-Partition: aws-us-gov' \
	--data "{\"Name\":\"$api_name\",\"ProtocolType\":\"HTTP\"}" \
	"$replica_a/aws/v2/apis" | jq -e --arg name "$api_name" '.Name == $name' >/dev/null

wait "$stream_pid" || true
grep -q '"service":"apigatewayv2"' "$ha_dir/stream.txt"

curl -fsS "$replica_b/api/v1/resources" | jq -e --arg name "$api_name" '
  [.resources[] | select(
    .service == "apigatewayv2" and .region == "us-gov-west-1" and
    ((.attributes | fromjson).Name == $name) and
    ((.attributes | fromjson).Partition == "aws-us-gov")
  )] | length == 1
' >/dev/null

api_count=$(curl -fsS "$replica_b/api/v1/resources" |
	jq '[.resources[] | select(.service == "apigatewayv2")] | length')
test "$api_count" -gt 0
for endpoint in "$replica_a" "$replica_b"; do
	curl -fsS "$endpoint/metrics" |
		grep -q "nimbus_resources{provider=\"aws\",service=\"apigatewayv2\"} $api_count"
done

# Warm B's empty chaos cache, then create through A. A 503 before the one-
# second TTL expires demonstrates notification-driven invalidation.
dynamodb_status=$(curl -sS -o /dev/null -w '%{http_code}' -X POST \
	-H 'Content-Type: application/x-amz-json-1.0' \
	-H 'X-Amz-Target: DynamoDB_20120810.ListTables' --data '{}' "$replica_b/aws/")
test "$dynamodb_status" = 200

rule_id=$(curl -fsS -X POST -H 'Content-Type: application/json' \
	--data '{"provider":"aws","service":"dynamodb","error_rate":1,"error_status":503,"error_body":"{\"error\":\"ha invalidation\"}"}' \
	"$replica_a/api/v1/chaos/rules" | jq -r '.id')
test "$rule_id" -gt 0
sleep 0.4
dynamodb_status=$(curl -sS -o /dev/null -w '%{http_code}' -X POST \
	-H 'Content-Type: application/x-amz-json-1.0' \
	-H 'X-Amz-Target: DynamoDB_20120810.ListTables' --data '{}' "$replica_b/aws/")
test "$dynamodb_status" = 503
curl -fsS -o /dev/null -X DELETE "$replica_a/api/v1/chaos/rules/$rule_id"
rule_id=

# Clock updates are applied to each process, not merely read during requests.
curl -fsS -X POST -H 'Content-Type: application/json' \
	--data "{\"frozen\":true,\"time\":\"$frozen_at\",\"rate\":1}" \
	"$replica_a/api/v1/chaos/clock" | jq -e '.frozen == true' >/dev/null

clock_seen=false
attempt=0
while [ "$attempt" -lt 20 ]; do
	if curl -fsS "$replica_b/api/v1/chaos/clock" |
		jq -e --arg at "$frozen_at" '.frozen == true and .time == $at' >/dev/null; then
		clock_seen=true
		break
	fi
	attempt=$((attempt + 1))
	sleep 0.1
done
test "$clock_seen" = true

sigv4='AWS4-HMAC-SHA256 Credential=nimbus/20350607/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00'
curl -fsS -o /dev/null -X PUT -H "Authorization: $sigv4" \
	"$replica_b/aws/$bucket_name"
curl -fsS "$replica_a/api/v1/resources" | jq -e --arg name "$bucket_name" '
  [.resources[] | select(
    .service == "s3" and .name == $name and
    (.created_at | startswith("2035-06-07T08:09:10"))
  )] | length == 1
' >/dev/null

curl -fsS -X DELETE "$replica_a/api/v1/chaos/clock" | jq -e '.frozen == false' >/dev/null

# Explicitly delete every resource created in this disposable shared DB.
curl -fsS "$replica_a/api/v1/resources" >"$ha_dir/resources.json"
jq '{ids: [.resources[].id]}' "$ha_dir/resources.json" >"$ha_dir/delete.json"
requested=$(jq '.ids | length' "$ha_dir/delete.json")
if [ "$requested" -gt 0 ]; then
	curl -fsS -X DELETE -H 'Content-Type: application/json' \
		--data-binary "@$ha_dir/delete.json" "$replica_b/api/v1/resources" |
		jq -e --argjson requested "$requested" \
		'.requested == $requested and (.failed | length == 0)' >/dev/null
fi

printf '%s\n' "Nimbus HA smoke passed across $replica_a and $replica_b"
