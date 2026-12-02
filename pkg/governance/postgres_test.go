package governance

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/cost"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func TestPostgresConcurrentQuotaAdmission(t *testing.T) {
	databaseURL := strings.TrimSpace(os.Getenv("NIMBUS_TEST_POSTGRES_GOVERNANCE_URL"))
	if databaseURL == "" {
		t.Skip("NIMBUS_TEST_POSTGRES_GOVERNANCE_URL is not set")
	}
	open := func() *db.Store {
		store, err := db.Open(db.Config{DatabaseURL: databaseURL})
		if err != nil {
			t.Fatalf("open PostgreSQL: %v", err)
		}
		migrations := append([]db.Migration{}, workspaces.Migrations()...)
		migrations = append(migrations, Migrations(store)...)
		if err := store.ApplyMigrations(migrations); err != nil {
			store.Close()
			t.Fatalf("apply PostgreSQL migrations: %v", err)
		}
		return store
	}
	first, second := open(), open()
	t.Cleanup(func() { _ = first.Close(); _ = second.Close() })
	workspace := fmt.Sprintf("governance-%d", time.Now().UnixNano())
	if _, err := workspaces.New(first).Create(workspace, workspace, "governance PostgreSQL test", ""); err != nil {
		t.Fatalf("create test workspace: %v", err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"governance_resource_events", "governance_rate_windows", "governance_usage_daily", "governance_locks", "governance_quotas", "resources", "workspace_members", "workspaces"} {
			column := "workspace"
			if table == "workspaces" {
				column = "name"
			}
			_, _ = first.DB().Exec(first.Rebind(`DELETE FROM `+table+` WHERE `+column+`=?`), workspace)
		}
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engineA, err := New(first, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer engineA.Close()
	engineB, err := New(second, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer engineB.Close()
	ctx := workspacectx.With(context.Background(), workspace)
	if _, err := engineA.PutQuota(ctx, Quota{MaxResources: 1}, "postgres-test"); err != nil {
		t.Fatal(err)
	}
	if err := engineB.reloadQuotas(); err != nil {
		t.Fatal(err)
	}

	errors := make(chan error, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	start := make(chan struct{})
	register := func(store *db.Store, name string) {
		ready.Done()
		<-start
		errors <- store.RegisterResourceContext(ctx, db.Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: name})
	}
	go register(first, "one")
	go register(second, "two")
	ready.Wait()
	close(start)
	firstErr, secondErr := <-errors, <-errors
	successes, quotaFailures := 0, 0
	for _, err := range []error{firstErr, secondErr} {
		if err == nil {
			successes++
		} else if _, ok := err.(*QuotaError); ok {
			quotaFailures++
		} else {
			t.Fatalf("unexpected admission error: %v", err)
		}
	}
	if successes != 1 || quotaFailures != 1 {
		t.Fatalf("concurrent outcomes: successes=%d quota_failures=%d", successes, quotaFailures)
	}

	if _, err := first.DB().Exec(first.Rebind(`DELETE FROM resources WHERE workspace=?`), workspace); err != nil {
		t.Fatalf("clear resource-count scenario: %v", err)
	}
	resource := db.Resource{Provider: "aws", Service: "ec2", Type: "instance", Name: "cost-probe", Attributes: `{}`}
	estimate, err := cost.EstimateResource(resource)
	if err != nil || estimate.Monthly <= 0 {
		t.Fatalf("estimate EC2 test resource: estimate=%+v err=%v", estimate, err)
	}
	if _, err := engineA.PutQuota(ctx, Quota{MaxMonthlyCost: estimate.Monthly * 1.5}, "postgres-test"); err != nil {
		t.Fatal(err)
	}
	if err := engineB.reloadQuotas(); err != nil {
		t.Fatal(err)
	}

	errors = make(chan error, 2)
	ready = sync.WaitGroup{}
	ready.Add(2)
	start = make(chan struct{})
	registerCost := func(store *db.Store, name string) {
		ready.Done()
		<-start
		resource := resource
		resource.Name = name
		errors <- store.RegisterResourceContext(ctx, resource)
	}
	go registerCost(first, "cost-one")
	go registerCost(second, "cost-two")
	ready.Wait()
	close(start)
	firstErr, secondErr = <-errors, <-errors
	successes, quotaFailures = 0, 0
	for _, err := range []error{firstErr, secondErr} {
		if err == nil {
			successes++
		} else if quotaErr, ok := err.(*QuotaError); ok && quotaErr.Name == "max_monthly_cost" {
			quotaFailures++
		} else {
			t.Fatalf("unexpected cost-admission error: %v", err)
		}
	}
	if successes != 1 || quotaFailures != 1 {
		t.Fatalf("concurrent cost outcomes: successes=%d quota_failures=%d", successes, quotaFailures)
	}
}
