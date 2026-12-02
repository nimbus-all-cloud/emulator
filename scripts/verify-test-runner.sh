#!/bin/sh
# Smoke the release image's explicit, self-contained `nimbus test` mode.
set -eu

image=${1:-nimbus/emulator:1.0.1}
smoke_dir=$(mktemp -d "${TMPDIR:-/tmp}/nimbus-test-runner-smoke.XXXXXX")
cleanup() {
	case "$smoke_dir" in
		"${TMPDIR:-/tmp}"/nimbus-test-runner-smoke.*) rm -rf "$smoke_dir" ;;
	esac
}
trap cleanup EXIT HUP INT TERM

docker run --rm \
  --user "$(id -u):$(id -g)" \
  -v "$smoke_dir:/workspace" \
  "$image" test --module /workspace --timeout 2m \
  --junit /workspace/junit.xml \
  --evidence /workspace/nimbus-evidence.tar.gz \
  -- sh -ec '
  test "$(go env GOVERSION)" = "go1.27.2"
  tofu version | grep -q "OpenTofu v1.12.6"
  terraform version | grep -q "OpenTofu v1.12.6"
  /opt/nimbus-tools/terraform version | grep -q "Terraform v1.16.3"
  terragrunt --version | grep -q "v1.1.4"
  test -n "$NIMBUS_ENDPOINT"
  test -n "$AWS_ENDPOINT_URL"
  test "$AWS_EC2_METADATA_DISABLED" = "true"
  test "$TF_IN_AUTOMATION" = "1"
  test "$NIMBUS_AUTH" = "0"
'

test -s "$smoke_dir/junit.xml"
grep -q '<testsuite name="nimbus-run"' "$smoke_dir/junit.xml"
test -s "$smoke_dir/nimbus-evidence.tar.gz"
tar -tzf "$smoke_dir/nimbus-evidence.tar.gz" | grep -q '^manifest.json$'
