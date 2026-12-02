# Built-in `nimbus test` Terratest example

This small module proves the complete container workflow: Terratest calls the
Terraform-compatible executable bundled in the Nimbus image, applies an S3
bucket to a disposable in-process emulator, validates the output and API, then
destroys the resource. No host Go, Terraform/OpenTofu, cloud credentials, or
separately running Nimbus container is required.

From the repository root on macOS or Linux:

```bash
docker build -t nimbus/emulator:local apps/emulator

docker run --rm --user "$(id -u):$(id -g)" \
  -v "$PWD/examples/terratest/s3-module:/workspace" \
  nimbus/emulator:local test --module /workspace \
  --junit /workspace/junit.xml \
  --evidence /workspace/nimbus-evidence.tar.gz \
  -- go test ./... -v
```

The first run needs internet access to populate this example's Go-module and
provider caches. Reuse host-user-owned caches for faster repeat runs:

```bash
mkdir -p examples/terratest/s3-module/.nimbus-test-cache/go-mod \
  examples/terratest/s3-module/.nimbus-test-cache/tofu-plugins

docker run --rm --user "$(id -u):$(id -g)" \
  -v "$PWD/examples/terratest/s3-module:/workspace" \
  -v "$PWD/examples/terratest/s3-module/.nimbus-test-cache/go-mod:/tmp/nimbus-go-mod" \
  -v "$PWD/examples/terratest/s3-module/.nimbus-test-cache/tofu-plugins:/tmp/nimbus-terraform-plugin-cache" \
  nimbus/emulator:local test --module /workspace -- go test ./... -v
```

The test copies the HCL and lock file to `t.TempDir()` before apply, so provider
working data and Terraform state never modify the mounted module. JUnit,
evidence, and optional dependency-cache paths are ignored by the repository.
The emulator state lives in a different isolated temporary directory and is
removed on exit.
