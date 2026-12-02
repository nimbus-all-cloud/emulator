package workspaces

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

func workspaceTestStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "workspaces.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyMigrations(Migrations()); err != nil {
		store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestCreateWithLimitExcludesDefaultAndRejectsAtCap(t *testing.T) {
	manager := New(workspaceTestStore(t))
	if _, err := manager.CreateWithLimit("one", "One", "", "", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.CreateWithLimit("two", "Two", "", "", 1); !errors.Is(err, ErrWorkspaceLimit) {
		t.Fatalf("second create error = %v", err)
	}
	if exists, err := manager.Exists("two"); err != nil || exists {
		t.Fatalf("limited workspace persisted: exists=%v err=%v", exists, err)
	}
}

func TestCreateWithLimitSerializesConcurrentCreates(t *testing.T) {
	manager := New(workspaceTestStore(t))
	start := make(chan struct{})
	errorsCh := make(chan error, 2)
	var wait sync.WaitGroup
	for _, name := range []string{"one", "two"} {
		wait.Add(1)
		go func(name string) {
			defer wait.Done()
			<-start
			_, err := manager.CreateWithLimit(name, name, "", "", 1)
			errorsCh <- err
		}(name)
	}
	close(start)
	wait.Wait()
	close(errorsCh)
	succeeded, limited := 0, 0
	for err := range errorsCh {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, ErrWorkspaceLimit):
			limited++
		default:
			t.Fatalf("unexpected concurrent error: %v", err)
		}
	}
	if succeeded != 1 || limited != 1 {
		t.Fatalf("results succeeded=%d limited=%d", succeeded, limited)
	}
}
