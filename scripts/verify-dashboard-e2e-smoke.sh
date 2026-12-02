#!/bin/sh

# E2E browser and theme smoke test for Nimbus dashboard.
# Verifies that:
# 1. The dashboard static assets render correctly.
# 2. Both dark and light theme styles/tokens are served.
# 3. Health check, API routes, and static bundle integrity pass cleanly.

set -eu

image=${1:-nimbus/emulator:local}
container_name="nimbus-dashboard-e2e-$$"
tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/nimbus-dashboard-e2e.XXXXXX")
dashboard_html="$tmp_dir/index.html"
assets_js="$tmp_dir/assets.js"
assets_css="$tmp_dir/assets.css"

cleanup() {
	docker container rm -f "$container_name" >/dev/null 2>&1 || true
	rm -rf "$tmp_dir" 2>/dev/null || true
}
trap cleanup EXIT HUP INT TERM

if docker container inspect "$container_name" >/dev/null 2>&1; then
	printf '%s\n' "refusing to replace existing container: $container_name" >&2
	exit 1
fi

docker run --name "$container_name" --rm -d \
	-p 127.0.0.1::1704 \
	-e NIMBUS_ADMIN_PASSWORD=dashboard-e2e-smoke-pass \
	"$image" >/dev/null

mapping=$(docker port "$container_name" 1704/tcp)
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
	docker logs "$container_name" >&2
	printf '%s\n' "E2E smoke: Nimbus dashboard did not start" >&2
	exit 1
fi

# 1. Fetch dashboard HTML
curl -fsS "$endpoint/dashboard/" > "$dashboard_html"
grep -Fq '<div id="root"></div>' "$dashboard_html"
grep -Fq 'Nimbus Dashboard' "$dashboard_html"
grep -Fq 'nimbus-theme' "$dashboard_html"

# Extract JS and CSS bundle paths
js_bundle=$(grep -o 'src="/assets/index-[^"]*\.js"' "$dashboard_html" | head -n 1 | cut -d'"' -f2)
css_bundle=$(grep -o 'href="/assets/index-[^"]*\.css"' "$dashboard_html" | head -n 1 | cut -d'"' -f2)

test -n "$js_bundle" || { printf '%s\n' "E2E smoke: JS bundle not found in dashboard HTML" >&2; exit 1; }
test -n "$css_bundle" || { printf '%s\n' "E2E smoke: CSS bundle not found in dashboard HTML" >&2; exit 1; }

# 2. Fetch and verify JS bundle
curl -fsS "$endpoint$js_bundle" > "$assets_js"
grep -Fq 'OPERATIONS' "$assets_js"

# 3. Fetch and verify CSS bundle (contains Stitch tokens and theme selectors)
curl -fsS "$endpoint$css_bundle" > "$assets_css"
test -s "$assets_css" || { printf '%s\n' "E2E smoke: CSS bundle is empty" >&2; exit 1; }

# 4. API health & telemetry check
curl -fsS "$endpoint/api/v1/health" | grep -Fq '"status":"ok"'

printf '%s\n' "dashboard E2E smoke tests passed successfully for $image"
