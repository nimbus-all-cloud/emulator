package cluster

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func TestBusDeliversOrderedWorkspaceEventsAcrossStores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cluster.db")
	first, err := db.Open(db.Config{SQLitePath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := first.ApplyMigrations(Migrations(first)); err != nil {
		t.Fatal(err)
	}
	second, err := db.Open(db.Config{SQLitePath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	a, err := New(first, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New(second, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	events, cancel := b.Subscribe(TopicChaosClock)
	defer cancel()

	ctx := workspacectx.With(context.Background(), "team-a")
	if err := a.Publish(ctx, TopicChaosClock, map[string]any{"revision": 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event.Workspace != "team-a" || event.Topic != TopicChaosClock || event.ID == 0 {
			t.Fatalf("event = %#v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cross-store event was not delivered")
	}
}
