package fidelity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func TestPostgresFidelityMigrationsSharedInventoryAndReplicaLease(t *testing.T) {
	databaseURL := strings.TrimSpace(os.Getenv("NIMBUS_TEST_POSTGRES_FIDELITY_URL"))
	if databaseURL == "" {
		t.Skip("NIMBUS_TEST_POSTGRES_FIDELITY_URL is not set")
	}
	open := func() *db.Store {
		store, err := db.Open(db.Config{DatabaseURL: databaseURL})
		if err != nil {
			t.Fatalf("open PostgreSQL: %v", err)
		}
		migrations := append([]db.Migration{}, workspaces.Migrations()...)
		migrations = append(migrations, Migrations(store)...)
		if err := store.ApplyMigrations(migrations); err != nil {
			_ = store.Close()
			t.Fatalf("apply PostgreSQL migrations: %v", err)
		}
		return store
	}
	first, second := open(), open()
	defer first.Close()
	defer second.Close()

	var tableCount int
	if err := first.DB().QueryRow(`SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema=current_schema() AND table_name LIKE 'fidelity_%'`).Scan(&tableCount); err != nil || tableCount != 7 {
		t.Fatalf("fidelity table count=%d err=%v", tableCount, err)
	}

	workspace := fmt.Sprintf("fidelity-%d", time.Now().UnixNano())
	if _, err := workspaces.New(first).Create(workspace, workspace, "fidelity PostgreSQL test", ""); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	cleanup := func() {
		for _, table := range []string{
			"fidelity_diffs", "fidelity_interactions", "fidelity_replay_runs",
			"fidelity_replica_resources", "fidelity_replication_runs", "fidelity_replication_sources",
			"fidelity_captures", "resources", "workspace_service_permissions", "workspace_members",
		} {
			_, _ = first.DB().Exec(first.Rebind(`DELETE FROM `+table+` WHERE workspace=?`), workspace)
		}
		_, _ = first.DB().Exec(first.Rebind(`DELETE FROM workspaces WHERE name=?`), workspace)
	}
	defer cleanup()

	requested := make(chan struct{}, 1)
	release := make(chan struct{})
	collector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requested <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(inventory(InventoryResource{
			ExternalID: "postgres/shared/one", Provider: "aws", Service: "custom", Type: "thing", Name: "shared-one",
			Attributes: map[string]any{"password": "must-not-persist", "environment": "test"},
		}))
	}))
	defer collector.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engineA, err := New(first, logger, WithHTTPClient(collector.Client()))
	if err != nil {
		t.Fatal(err)
	}
	defer engineA.Close()
	engineB, err := New(second, logger, WithHTTPClient(collector.Client()))
	if err != nil {
		t.Fatal(err)
	}
	defer engineB.Close()

	ctx := workspacectx.With(context.Background(), workspace)
	ctx = workspacectx.WithIdentity(ctx, workspacectx.Identity{Principal: "postgres-test", Role: "admin"})
	source, err := engineA.CreateSource(ctx, ReplicationSourceInput{
		Name: "shared-pull", Mode: "pull", URL: collector.URL, IntervalSeconds: 3600,
	})
	if err != nil {
		t.Fatal(err)
	}
	type pullResult struct {
		run ReplicationRun
		err error
	}
	result := make(chan pullResult, 1)
	go func() {
		run, err := engineA.PullSource(ctx, source.ID)
		result <- pullResult{run: run, err: err}
	}()
	select {
	case <-requested:
	case <-time.After(5 * time.Second):
		t.Fatal("first replica did not acquire and fetch the source")
	}
	if _, err := engineB.PullSource(ctx, source.ID); !errors.Is(err, ErrSourceBusy) {
		t.Fatalf("second replica lease result=%v, want ErrSourceBusy", err)
	}
	close(release)
	completed := <-result
	if completed.err != nil || completed.run.Status != "completed" || completed.run.Imported != 1 || completed.run.RegistryOnly != 1 {
		t.Fatalf("shared pull run=%+v err=%v", completed.run, completed.err)
	}
	resource, err := second.GetResourceContext(ctx, "aws/custom/thing/shared-one")
	if err != nil || resource == nil || strings.Contains(resource.Attributes, "must-not-persist") || !strings.Contains(resource.Attributes, "[REDACTED]") {
		t.Fatalf("shared sanitized resource=%+v err=%v", resource, err)
	}
	publicSource, err := engineB.GetSource(ctx, source.ID)
	if err != nil || publicSource.LastStatus != "completed" || publicSource.AuthorizationEnv != "" {
		t.Fatalf("shared redacted source=%+v err=%v", publicSource, err)
	}
}
