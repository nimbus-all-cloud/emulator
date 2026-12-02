package nimbustest

import (
	"bytes"
	"io"
	"testing"
)

// Env returns the environment a CLI tool / SDK needs to target this instance.
// AWS_ENDPOINT_URL points at AWSEndpoint() so endpoint-override-aware SDKs
// (aws-cli v2, aws-sdk-go-v2, terraform aws provider with endpoints override)
// talk to Nimbus; credentials are accepted unconditionally by the gateway
// (SPEC §3.4 credential passthrough).
func (i *Instance) Env() map[string]string {
	return map[string]string{
		"NIMBUS_ENDPOINT":       i.Endpoint(),
		"AWS_ENDPOINT_URL":      i.AWSEndpoint(),
		"AWS_REGION":            i.Region(),
		"AWS_ACCESS_KEY_ID":     "nimbus",
		"AWS_SECRET_ACCESS_KEY": "nimbus",
		"AZURE_ENDPOINT":        i.AzureEndpoint(),
		"GCP_ENDPOINT":          i.GCPEndpoint(),
	}
}

// SetEnv calls t.Setenv for every Env() entry. Note: testing forbids Setenv
// in tests that call t.Parallel(); set the vars before Parallel or use Env()
// to build a subprocess environment instead.
func (i *Instance) SetEnv(t testing.TB) {
	t.Helper()
	for k, v := range i.Env() {
		t.Setenv(k, v)
	}
}

// importFixture POSTs a tfstate JSON payload to the terraform import API and
// fails the test on transport errors or non-2xx responses.
func (i *Instance) importFixture(t testing.TB, body []byte) {
	t.Helper()
	resp, err := i.client.Post(
		i.Endpoint()+"/api/v1/terraform/import",
		"application/json",
		bytes.NewReader(body),
	)
	if err != nil {
		t.Fatalf("nimbustest: fixture import: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		t.Fatalf("nimbustest: fixture import failed: status %s: %s",
			resp.Status, out)
	}
	t.Logf("nimbustest: fixture import ok: %s", out)
}
