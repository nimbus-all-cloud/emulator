package serverkit_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/serverkit"
)

func TestServerkitStartAndShutdown(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "serverkit-test-*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")
	srv, err := serverkit.Start(serverkit.Options{
		Region:     "us-east-1",
		SQLitePath: dbPath,
	})
	if err != nil {
		t.Fatalf("serverkit.Start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(srv.Endpoint() + "/api/v1/health")
	if err != nil {
		t.Fatalf("health check failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
}
