package chaos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/cluster"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	st, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.ApplyMigrations(Migrations(st)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	e, err := New(st)
	if err != nil {
		t.Fatalf("chaos.New: %v", err)
	}
	return e
}

func TestCreateRuleReturnsGeneratedIDPostgres(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("NIMBUS_TEST_POSTGRES_CHAOS_URL"))
	if dsn == "" {
		t.Skip("NIMBUS_TEST_POSTGRES_CHAOS_URL is not set")
	}
	st, err := db.Open(db.Config{DatabaseURL: dsn})
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.ApplyMigrations(Migrations(st)); err != nil {
		t.Fatalf("apply chaos migrations: %v", err)
	}
	e, err := New(st)
	if err != nil {
		t.Fatalf("chaos.New: %v", err)
	}
	t.Cleanup(e.Close)

	workspace := "chaos-postgres-id-" + time.Now().UTC().Format("20060102150405.000000000")
	ctx := workspacectx.With(context.Background(), workspace)
	created, err := e.CreateRuleContext(ctx, Rule{Provider: "aws", Service: "s3", Enabled: true})
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
	t.Cleanup(func() { _ = e.DeleteRuleContext(ctx, created.ID) })
	if created.ID <= 0 {
		t.Fatalf("created rule ID = %d, want a generated positive ID", created.ID)
	}
	stored, err := e.GetRuleContext(ctx, created.ID)
	if err != nil {
		t.Fatalf("get created rule %d: %v", created.ID, err)
	}
	if stored.ID != created.ID || stored.Workspace != workspace {
		t.Fatalf("stored rule = %#v, want ID %d in workspace %q", stored, created.ID, workspace)
	}
}

func TestClusterBusInvalidatesRulesAndRefreshesClockAcrossEngines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared-chaos.db")
	first, err := db.Open(db.Config{SQLitePath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	migrations := append(cluster.Migrations(first), Migrations(first)...)
	if err := first.ApplyMigrations(migrations); err != nil {
		t.Fatal(err)
	}
	second, err := db.Open(db.Config{SQLitePath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	busA, err := cluster.New(first, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer busA.Close()
	busB, err := cluster.New(second, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer busB.Close()
	engineA, err := New(first, WithBus(busA))
	if err != nil {
		t.Fatal(err)
	}
	defer engineA.Close()
	engineB, err := New(second, WithBus(busB))
	if err != nil {
		t.Fatal(err)
	}
	defer engineB.Close()

	if got := engineB.match(matchRequest{Workspace: "team-a", Provider: "aws", Service: "s3", Path: "/x"}); got != nil {
		t.Fatalf("unexpected initial rule: %#v", got)
	}
	ctx := workspacectx.With(context.Background(), "team-a")
	if _, err := engineA.CreateRuleContext(ctx, Rule{Provider: "aws", Service: "s3", ErrorRate: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	frozen := time.Date(2032, 4, 5, 6, 7, 8, 0, time.UTC)
	if err := engineA.SetClockContext(ctx, true, frozen, 1); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		rule := engineB.match(matchRequest{Workspace: "team-a", Provider: "aws", Service: "s3", Path: "/x"})
		clock := second.Now(ctx)
		if rule != nil && clock.Equal(frozen) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("replica did not converge: rule=%#v clock=%s", rule, clock)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func mustCreate(t *testing.T, e *Engine, r Rule) Rule {
	t.Helper()
	r.Enabled = true
	created, err := e.CreateRule(r)
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
	return created
}

func TestPathMatches(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"/bucket", "/bucket", true},
		{"/bucket", "/bucket/key", false},
		{"/bucket/*", "/bucket/key", true},
		{"/bucket/*", "/bucket/", true},
		{"/bucket/*", "/other", false},
		{"*", "/anything", true},
	}
	for _, c := range cases {
		if got := pathMatches(c.pattern, c.path); got != c.want {
			t.Errorf("pathMatches(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestMatchMostSpecificWins(t *testing.T) {
	e := newTestEngine(t)

	global := mustCreate(t, e, Rule{ErrorRate: 1})
	providerWide := mustCreate(t, e, Rule{Provider: "aws", ErrorRate: 1})
	serviceScoped := mustCreate(t, e, Rule{Provider: "aws", Service: "s3", ErrorRate: 1})
	pathScoped := mustCreate(t, e, Rule{Provider: "aws", Service: "s3", PathPattern: "/b/*", ErrorRate: 1})

	req := matchRequest{Provider: "aws", Service: "s3", Path: "/b/k"}
	if got := e.match(req); got == nil || got.ID != pathScoped.ID {
		t.Fatalf("path+service rule should win, got %+v", got)
	}
	if got := e.match(matchRequest{Provider: "aws", Service: "s3", Path: "/other"}); got == nil || got.ID != serviceScoped.ID {
		t.Fatalf("service rule should beat provider/global, got %+v", got)
	}
	if got := e.match(matchRequest{Provider: "aws", Service: "sqs", Path: "/"}); got == nil || got.ID != providerWide.ID {
		t.Fatalf("provider rule should beat global, got %+v", got)
	}
	if got := e.match(matchRequest{Provider: "gcp", Service: "gcs", Path: "/x"}); got == nil || got.ID != global.ID {
		t.Fatalf("global rule should apply to other providers, got %+v", got)
	}
}

func TestMatchNamespaceScoping(t *testing.T) {
	e := newTestEngine(t)

	global := mustCreate(t, e, Rule{ErrorRate: 1})
	namespaced := mustCreate(t, e, Rule{Namespace: "team-a", ErrorRate: 1})

	// Unscoped request: only the global rule applies.
	if got := e.match(matchRequest{Provider: "aws", Service: "s3", Path: "/b"}); got == nil || got.ID != global.ID {
		t.Fatalf("unscoped request must not match namespaced rule, got %+v", got)
	}
	// Namespaced request: exact namespace beats global.
	req := matchRequest{Namespace: "team-a", Provider: "aws", Service: "s3", Path: "/b"}
	if got := e.match(req); got == nil || got.ID != namespaced.ID {
		t.Fatalf("namespaced rule should win for its namespace, got %+v", got)
	}
	// Other namespace: global applies.
	req.Namespace = "team-b"
	if got := e.match(req); got == nil || got.ID != global.ID {
		t.Fatalf("other namespace should fall back to global, got %+v", got)
	}
}

func TestMatchDisabledAndCache(t *testing.T) {
	e := newTestEngine(t)
	r := mustCreate(t, e, Rule{ErrorRate: 1})

	req := matchRequest{Provider: "aws", Service: "s3", Path: "/b"}
	if got := e.match(req); got == nil || got.ID != r.ID {
		t.Fatalf("expected rule match, got %+v", got)
	}

	// Disable via update; cache invalidation must make it effective now.
	r.Enabled = false
	if err := e.UpdateRule(r.ID, r); err != nil {
		t.Fatalf("update rule: %v", err)
	}
	if got := e.match(req); got != nil {
		t.Fatalf("disabled rule must not match, got %+v", got)
	}

	// Delete removes entirely.
	if err := e.DeleteRule(r.ID); err != nil {
		t.Fatalf("delete rule: %v", err)
	}
	if _, err := e.GetRule(r.ID); err == nil {
		t.Fatal("deleted rule should not be fetchable")
	}
	if _, err := e.ListRules(); err != nil {
		t.Fatalf("list rules: %v", err)
	}
}
