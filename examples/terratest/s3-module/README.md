# Terratest S3 module example

This module proves the server-only container workflow: Terratest calls the
Terraform-compatible executable installed on the test runner, applies an S3
bucket to a Nimbus emulator container, validates the output and API, then
destroys the resource.

From the emulator repository root on macOS or Linux, with Go and Terraform or
OpenTofu installed:

```bash
docker build -t nimbus/emulator:local .
scripts/verify-terratest-example.sh nimbus/emulator:local
```

The verification script starts Nimbus with authentication disabled on a random
local port, exports `AWS_ENDPOINT_URL` and dummy provider credentials, runs
`go test -count=1 -v ./...`, and removes the container afterward. The first run
needs internet access to download this example's Go modules and provider.

The test copies the HCL and lock file to `t.TempDir()` before apply, so provider
working data and Terraform state never modify the source module.
