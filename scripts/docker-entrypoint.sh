#!/bin/sh
# With no arguments, start the authenticated Nimbus gateway, embedded dashboard,
# and SDK-facing credential proxy as one container lifecycle.
# NIMBUS_DASHBOARD_ENABLED remains an emergency recovery switch. Arguments
# select the bundled operational CLI instead, which makes `docker run IMAGE test ...` the
# self-contained Terraform/Terratest runner without exposing remote command
# execution through the long-running server.
set -eu

case "$(printf '%s' "${NIMBUS_LOG_LEVEL:-INFO}" | tr '[:upper:]' '[:lower:]')" in
	warn|warning|error) nimbus_info_logs=0 ;;
	*) nimbus_info_logs=1 ;;
esac

log_info() {
	if [ "$nimbus_info_logs" -eq 1 ]; then
		printf '%s\n' "$*"
	fi
}

configure_test_runner() {
	runner_home=${NIMBUS_TEST_HOME:-/tmp/nimbus-test-home}
	if [ -z "${HOME:-}" ] || [ ! -w "$HOME" ]; then
		export HOME="$runner_home"
	fi
	export GOPATH=${GOPATH:-/tmp/nimbus-go}
	export GOMODCACHE=${GOMODCACHE:-/tmp/nimbus-go-mod}
	export GOCACHE=${GOCACHE:-/tmp/nimbus-go-build}
	export XDG_CACHE_HOME=${XDG_CACHE_HOME:-/tmp/nimbus-cache}
	export TF_PLUGIN_CACHE_DIR=${TF_PLUGIN_CACHE_DIR:-/tmp/nimbus-terraform-plugin-cache}
	mkdir -p "$HOME" "$GOPATH" "$GOMODCACHE" "$GOCACHE" "$XDG_CACHE_HOME" "$TF_PLUGIN_CACHE_DIR"
}

if [ "$#" -gt 0 ]; then
	if [ "$1" = "nimbus" ]; then
		shift
	fi
	if [ "${1:-}" = "test" ] || [ "${1:-}" = "terragrunt" ]; then
		configure_test_runner
		export NIMBUS_CONTAINER_TEST=1
	fi
	exec /usr/local/bin/nimbus "$@"
fi

# Older releases persisted Marketplace provider downloads on the data volume.
# The validator now keeps them in each disposable workspace; reclaim the old
# path unless the operator still explicitly selects it.
legacy_plugin_cache=/app/data/terraform-plugin-cache
if [ "${TF_PLUGIN_CACHE_DIR:-}" != "$legacy_plugin_cache" ] && [ -d "$legacy_plugin_cache" ] && [ ! -L "$legacy_plugin_cache" ]; then
	if rm -rf "$legacy_plugin_cache"; then
		log_info "Removed legacy Marketplace provider cache from $legacy_plugin_cache"
	fi
fi

# Authentication is an image/runtime default rather than a baked credential.
# Explicit false values are preserved for isolated recovery; unset/empty image
# values become authenticated even when a Compose environment entry is blank.
if [ -z "${NIMBUS_AUTH:-}" ]; then
	export NIMBUS_AUTH=1
fi

proxy_enabled=${NIMBUS_PROXY_ENABLED:-}
if [ -z "$proxy_enabled" ]; then
	# A published Docker image should be one-command friendly. Kubernetes pods
	# get the safer default because their container ports are directly routable
	# within the cluster; operators can explicitly opt in through chart env.
	if [ -n "${KUBERNETES_SERVICE_HOST:-}" ]; then
		proxy_enabled=0
	else
		proxy_enabled=1
	fi
fi

case "$(printf '%s' "$proxy_enabled" | tr '[:upper:]' '[:lower:]')" in
	0|false|no|off)
		unset NIMBUS_PROXY_PUBLIC_URL
		exec /app/nimbus-server
		;;
esac

proxy_listen=${NIMBUS_PROXY_LISTEN:-0.0.0.0:1705}
proxy_workspace=${NIMBUS_PROXY_WORKSPACE:-default}
proxy_upstream=${NIMBUS_PROXY_UPSTREAM:-http://127.0.0.1:${PORT:-1704}}
if [ -z "${NIMBUS_PROXY_PUBLIC_URL:-}" ]; then
	export NIMBUS_PROXY_PUBLIC_URL=http://localhost:1705
fi

# Never persist or print this value. A fresh credential is shared by the two
# child processes on every container start and disappears with the container.
proxy_random=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
export NIMBUS_INTERNAL_PROXY_TOKEN="nim_internal_${proxy_random}"

server_pid=
proxy_pid=

stop_children() {
	trap - TERM INT
	if [ -n "$proxy_pid" ]; then
		kill -TERM "$proxy_pid" 2>/dev/null || true
	fi
	if [ -n "$server_pid" ]; then
		kill -TERM "$server_pid" 2>/dev/null || true
	fi
	if [ -n "$proxy_pid" ]; then
		wait "$proxy_pid" 2>/dev/null || true
	fi
	if [ -n "$server_pid" ]; then
		wait "$server_pid" 2>/dev/null || true
	fi
}

trap 'stop_children; exit 143' TERM
trap 'stop_children; exit 130' INT

/app/nimbus-server &
server_pid=$!

# Do not publish a proxy that points at a half-started gateway. Also surface a
# migration/startup failure as the container's exit status.
attempt=0
until wget -q -O /dev/null "${proxy_upstream}/api/v1/ready" 2>/dev/null; do
	if ! kill -0 "$server_pid" 2>/dev/null; then
		set +e
		wait "$server_pid"
		status=$?
		set -e
		exit "$status"
	fi
	attempt=$((attempt + 1))
	if [ "$attempt" -ge 120 ]; then
		echo "nimbus entrypoint: gateway did not become ready within 30 seconds" >&2
		stop_children
		exit 1
	fi
	sleep 0.25
done

NIMBUS_TOKEN="$NIMBUS_INTERNAL_PROXY_TOKEN" \
NIMBUS_WORKSPACE="$proxy_workspace" \
	/usr/local/bin/nimbus proxy \
		--endpoint "$proxy_upstream" \
		--workspace "$proxy_workspace" \
		--listen "$proxy_listen" &
proxy_pid=$!

case "$(printf '%s' "${NIMBUS_DASHBOARD_ENABLED:-1}" | tr '[:upper:]' '[:lower:]')" in
	1|true|yes|on)
		log_info "nimbus container: authenticated dashboard on ${NIMBUS_PUBLIC_URL:-http://localhost:${PORT:-1704}}/dashboard"
		;;
	*)
		log_info "nimbus container: recovery headless mode (dashboard disabled)"
		;;
esac
log_info "nimbus container: automatic SDK proxy on ${NIMBUS_PROXY_PUBLIC_URL} (workspace ${proxy_workspace})"

# BusyBox ash in the pinned Alpine runtime supports wait -n. Whichever child
# exits first determines the container status; the other is stopped cleanly.
set +e
wait -n "$server_pid" "$proxy_pid"
status=$?
set -e
stop_children
exit "$status"
