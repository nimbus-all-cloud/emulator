package test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gruntwork-io/terratest/modules/terraform"
)

func TestS3ModuleAgainstNimbus(t *testing.T) {
	endpoint := strings.TrimRight(os.Getenv("AWS_ENDPOINT_URL"), "/")
	if endpoint == "" {
		t.Fatal("AWS_ENDPOINT_URL is empty; run this suite through `nimbus test`")
	}

	bucket := fmt.Sprintf("nimbus-terratest-%d", time.Now().UnixNano())
	moduleDir := copyModuleToTemp(t)
	options := &terraform.Options{
		TerraformDir: moduleDir,
		Vars: map[string]any{
			"bucket_name":         bucket,
			"nimbus_aws_endpoint": endpoint,
		},
	}

	defer terraform.Destroy(t, options)
	terraform.InitAndApply(t, options)

	if got := terraform.Output(t, options, "bucket_name"); got != bucket {
		t.Fatalf("bucket_name = %q, want %q", got, bucket)
	}

	response, err := http.Get(endpoint + "/" + bucket)
	if err != nil {
		t.Fatalf("read bucket from Nimbus: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("read bucket status = %d, want 200", response.StatusCode)
	}
}

func copyModuleToTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"main.tf", "variables.tf", ".terraform.lock.hcl"} {
		content, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatalf("read module file %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatalf("copy module file %s: %v", name, err)
		}
	}
	return dir
}
