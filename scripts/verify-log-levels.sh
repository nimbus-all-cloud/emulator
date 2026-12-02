#!/bin/sh

# Exercise the final image at representative verbosity levels. Each container
# uses ephemeral state and a random host port; no caller-owned container or
# volume is replaced.

set -eu

image=${1:-nimbus/emulator:local}
current_container=

cleanup() {
	if [ -n "$current_container" ]; then
		docker container rm -f "$current_container" >/dev/null 2>&1 || true
	fi
}
trap cleanup EXIT HUP INT TERM

start_level() {
	level=$1
	current_container="nimbus-log-${level}-$$"
	docker run --name "$current_container" --rm -d \
		-p 127.0.0.1::1704 \
		-e NIMBUS_ADMIN_PASSWORD=logging-smoke-only \
		-e "NIMBUS_LOG_LEVEL=$level" \
		"$image" >/dev/null
	mapping=$(docker port "$current_container" 1704/tcp)
	endpoint="http://$mapping"
	ready=0
	attempt=1
	while [ "$attempt" -le 60 ]; do
		if curl -fsS "$endpoint/api/v1/health" >/dev/null 2>&1; then
			ready=1
			break
		fi
		sleep 0.5
		attempt=$((attempt + 1))
	done
	if [ "$ready" -ne 1 ]; then
		docker logs "$current_container" >&2
		printf '%s\n' "logging smoke: $level container did not become healthy" >&2
		exit 1
	fi
	curl -fsS "$endpoint/api/v1/health" >/dev/null
	sleep 0.2
}

stop_level() {
	docker container rm -f "$current_container" >/dev/null
	current_container=
}

start_level INFO
info_logs=$(docker logs "$current_container" 2>&1)
printf '%s' "$info_logs" | grep -Fq 'level=INFO msg="nimbus: logging configured" minimum_level=INFO'
if printf '%s' "$info_logs" | grep -Fq 'level=DEBUG'; then
	printf '%s\n' "logging smoke: INFO emitted DEBUG records" >&2
	exit 1
fi
stop_level

start_level DEBUG
debug_logs=$(docker logs "$current_container" 2>&1)
printf '%s' "$debug_logs" | grep -Fq 'level=INFO msg="nimbus: logging configured" minimum_level=DEBUG'
printf '%s' "$debug_logs" | grep -Fq 'level=DEBUG msg="http request completed"'
printf '%s' "$debug_logs" | grep -Fq 'path=/api/v1/health'
stop_level

start_level WARN
denied_status=$(curl -sS -o /dev/null -w '%{http_code}' -X PUT "$endpoint/aws/logging-denied")
test "$denied_status" = "401"
sleep 0.2
warn_logs=$(docker logs "$current_container" 2>&1)
for required in 'level=WARN msg="auth: provider request denied"' 'provider=aws' 'service=s3' 'status=401' 'reason="authentication required"' 'credential_source=none' 'request_id=req_' 'level=WARN msg="http request rejected"'; do
	if ! printf '%s' "$warn_logs" | grep -Fq "$required"; then
		printf '%s\n' "logging smoke: WARN output missing: $required" >&2
		exit 1
	fi
done
for forbidden in 'level=DEBUG' 'level=INFO'; do
	if printf '%s' "$warn_logs" | grep -Fq "$forbidden"; then
		printf '%s\n' "logging smoke: WARN emitted lower-level output: $forbidden" >&2
		exit 1
	fi
done
stop_level

start_level ERROR
error_logs=$(docker logs "$current_container" 2>&1)
for forbidden in 'level=DEBUG' 'level=INFO' 'level=WARN' 'Unified Cloud Provider Emulator' 'nimbus container:' 'nimbus proxy:'; do
	if printf '%s' "$error_logs" | grep -Fq "$forbidden"; then
		printf '%s\n' "logging smoke: ERROR emitted lower-level output: $forbidden" >&2
		exit 1
	fi
done
stop_level

current_container="nimbus-log-invalid-$$"
set +e
invalid_output=$(docker run --name "$current_container" --rm \
	-e NIMBUS_LOG_LEVEL=TRACE \
	"$image" 2>&1)
invalid_status=$?
set -e
current_container=
if [ "$invalid_status" -eq 0 ]; then
	printf '%s\n' "logging smoke: invalid level unexpectedly started" >&2
	exit 1
fi
printf '%s' "$invalid_output" | grep -Fq 'NIMBUS_LOG_LEVEL must be DEBUG, INFO, WARN, or ERROR'

printf '%s\n' "logging level smoke passed for $image"
