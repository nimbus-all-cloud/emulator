package nimbustest_test

import (
	"testing"

	nimbustest "github.com/nimbus-all-cloud/emulator/terratest"
)

// Example demonstrates the Terratest integration pattern: an existing Go
// test that provisions cloud infrastructure is redirected at an ephemeral
// Nimbus instance by changing two lines — boot the instance and export its
// environment. The body is wrapped in a closure taking *testing.T because
// examples do not receive one; it is compile-checked but not executed here
// (see instance_test.go for the runnable equivalents).
func Example() {
	// This is the shape of a Terratest test before/after Nimbus:
	//
	//	// Before (real AWS):
	//	//   terraformOptions := terraform.WithDefaultRetryableErrors(t, &terraform.Options{
	//	//       TerraformDir: "../examples/s3",
	//	//   })
	//	//   defer terraform.Destroy(t, terraformOptions)
	//	//   terraform.InitAndApply(t, terraformOptions)
	//	//
	//	// After (Nimbus): add the two marked lines, everything else unchanged.
	_ = func(t *testing.T) {
		inst := nimbustest.New(t, // (1) boot ephemeral Nimbus
			nimbustest.WithRegion("us-east-1"),
			nimbustest.WithFixtureFile("testdata/preexisting.tfstate"),
			nimbustest.WithJUnit("junit.xml"),
		)
		inst.SetEnv(t) // (2) AWS_ENDPOINT_URL, AWS_REGION, dummy creds, ...

		// Point the terraform aws provider at the instance via its endpoints
		// override (also documented in docs/testing.md):
		//
		//	provider "aws" {
		//	  region                      = "us-east-1"
		//	  access_key                  = "nimbus"
		//	  secret_key                  = "nimbus"
		//	  skip_credentials_validation = true
		//	  skip_requesting_account_id  = true
		//	  skip_metadata_api_check     = true
		//	  endpoints { s3 = "http://127.0.0.1:PORT/aws/" sqs = "http://127.0.0.1:PORT/aws/" }
		//	}
		//
		//	terraformOptions := terraform.WithDefaultRetryableErrors(t, &terraform.Options{
		//	    TerraformDir: "../examples/s3",
		//	    EnvVars:      inst.Env(),
		//	})
		//	defer terraform.Destroy(t, terraformOptions)
		//	terraform.InitAndApply(t, terraformOptions)

		_ = inst.Endpoint() // base URL for raw HTTP assertions
	}
}
