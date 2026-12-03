#!/bin/sh
# Start the authenticated Nimbus gateway, embedded dashboard, and SDK-facing
# credential proxy. Test orchestration and other CLI commands live outside this
# server-only image.
set -eu

if [ "$#" -gt 0 ]; then
	echo "nimbus entrypoint: command arguments are not supported by the server-only image" >&2
	exit 2
fi

# Older releases persisted Marketplace provider downloads on the data volume.
legacy_plugin_cache=/app/data/terraform-plugin-cache
if [ "${TF_PLUGIN_CACHE_DIR:-}" != "$legacy_plugin_cache" ] && [ -d "$legacy_plugin_cache" ] && [ ! -L "$legacy_plugin_cache" ]; then
	rm -rf "$legacy_plugin_cache"
fi

if [ -z "${NIMBUS_AUTH:-}" ]; then
	export NIMBUS_AUTH=1
fi

proxy_enabled=${NIMBUS_PROXY_ENABLED:-}
if [ -z "$proxy_enabled" ]; then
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
	if [ -n "$proxy_pid" ]; then kill -TERM "$proxy_pid" 2>/dev/null || true; fi
	if [ -n "$server_pid" ]; then kill -TERM "$server_pid" 2>/dev/null || true; fi
	if [ -n "$proxy_pid" ]; then wait "$proxy_pid" 2>/dev/null || true; fi
	if [ -n "$server_pid" ]; then wait "$server_pid" 2>/dev/null || true; fi
}

trap 'stop_children; exit 143' TERM
trap 'stop_children; exit 130' INT

/app/nimbus-server &
server_pid=$!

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
	/app/nimbus-proxy \
		--endpoint "$proxy_upstream" \
		--workspace "$proxy_workspace" \
		--listen "$proxy_listen" &
proxy_pid=$!

set +e
wait -n "$server_pid" "$proxy_pid"
status=$?
set -e
stop_children
exit "$status"
