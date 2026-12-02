// Package cluster coordinates Nimbus replicas through the shared state
// database. The event log is dialect-neutral and deliberately tiny: it is an
// invalidation/notification channel, never the source of truth.
package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const (
	TopicChaosRules     = "chaos.rules"
	TopicChaosClock     = "chaos.clock"
	TopicChaosScenarios = "chaos.scenarios"
	TopicConfig         = "config"
)

// Event is one ordered cluster notification.
type Event struct {
	ID        int64           `json:"id"`
	Topic     string          `json:"topic"`
	Workspace string          `json:"workspace"`
	Source    string          `json:"source"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	CreatedAt string          `json:"created_at"`
}

// Migrations returns the cross-dialect durable notification log.
func Migrations(store *db.Store) []db.Migration {
	return []db.Migration{{Name: "cluster/001_events", SQL: `
CREATE TABLE IF NOT EXISTS cluster_events (
  id ` + store.AutoID() + `,
  topic TEXT NOT NULL,
  workspace TEXT NOT NULL DEFAULT 'default',
  source TEXT NOT NULL DEFAULT '',
  payload TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cluster_events_topic_id ON cluster_events(topic,id);
CREATE INDEX IF NOT EXISTS idx_cluster_events_created ON cluster_events(created_at);
`}}
}

type subscription struct {
	topic string
	ch    chan Event
}

// Bus tails cluster_events and fans notifications out inside this process.
// PostgreSQL deployments therefore get cross-pod delivery; SQLite gets the
// same semantics for multiple App objects sharing a file.
type Bus struct {
	store  *db.Store
	logger *slog.Logger
	source string
	done   chan struct{}
	once   sync.Once

	mu      sync.RWMutex
	nextSub uint64
	subs    map[uint64]subscription
	lastID  int64
}

func New(store *db.Store, logger *slog.Logger) (*Bus, error) {
	if store == nil {
		return nil, fmt.Errorf("cluster: store is required")
	}
	var lastID int64
	if err := store.DB().QueryRow(`SELECT COALESCE(MAX(id),0) FROM cluster_events`).Scan(&lastID); err != nil {
		return nil, fmt.Errorf("cluster: initialize cursor: %w", err)
	}
	b := &Bus{
		store: store, logger: logger, source: nodeID(), done: make(chan struct{}),
		subs: map[uint64]subscription{}, lastID: lastID,
	}
	go b.poll()
	return b, nil
}

func nodeID() string {
	if configured := strings.TrimSpace(os.Getenv("NIMBUS_NODE_ID")); configured != "" {
		return configured
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "node-" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("node-%d", time.Now().UnixNano())
}

// Publish appends an event after the owning state mutation commits.
func (b *Bus) Publish(ctx context.Context, topic string, payload any) error {
	if b == nil {
		return nil
	}
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return fmt.Errorf("cluster: topic is required")
	}
	raw := []byte(`{}`)
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("cluster: encode event: %w", err)
		}
		raw = encoded
	}
	_, err := b.store.DB().ExecContext(ctx, b.store.Rebind(`INSERT INTO cluster_events
		(topic,workspace,source,payload,created_at) VALUES (?,?,?,?,?)`),
		topic, workspacectx.From(ctx), b.source, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("cluster: publish %s: %w", topic, err)
	}
	return nil
}

// Subscribe returns a bounded channel and an idempotent cancellation
// function. Slow subscribers lose redundant invalidations rather than
// blocking the entire replica; durable state is always re-read on delivery.
func (b *Bus) Subscribe(topic string) (<-chan Event, func()) {
	ch := make(chan Event, 16)
	if b == nil {
		close(ch)
		return ch, func() {}
	}
	b.mu.Lock()
	b.nextSub++
	id := b.nextSub
	b.subs[id] = subscription{topic: strings.TrimSpace(topic), ch: ch}
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, id)
			b.mu.Unlock()
		})
	}
}

func (b *Bus) poll() {
	ticker := time.NewTicker(100 * time.Millisecond)
	cleanup := time.NewTicker(time.Hour)
	defer ticker.Stop()
	defer cleanup.Stop()
	for {
		select {
		case <-b.done:
			return
		case <-ticker.C:
			b.readBatch()
		case <-cleanup.C:
			b.cleanup()
		}
	}
}

func (b *Bus) readBatch() {
	b.mu.RLock()
	after := b.lastID
	b.mu.RUnlock()
	rows, err := b.store.DB().Query(b.store.Rebind(`SELECT id,topic,workspace,source,payload,created_at
		FROM cluster_events WHERE id > ? ORDER BY id LIMIT 1000`), after)
	if err != nil {
		b.log("tail event log", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var event Event
		var payload string
		if err := rows.Scan(&event.ID, &event.Topic, &event.Workspace, &event.Source, &payload, &event.CreatedAt); err != nil {
			b.log("scan event", err)
			return
		}
		event.Payload = json.RawMessage(payload)
		b.mu.Lock()
		if event.ID > b.lastID {
			b.lastID = event.ID
		}
		for _, sub := range b.subs {
			if sub.topic != "" && sub.topic != event.Topic {
				continue
			}
			select {
			case sub.ch <- event:
			default:
			}
		}
		b.mu.Unlock()
	}
	if err := rows.Err(); err != nil {
		b.log("tail event rows", err)
	}
}

func (b *Bus) cleanup() {
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	if _, err := b.store.DB().Exec(b.store.Rebind(`DELETE FROM cluster_events WHERE created_at < ?`), cutoff); err != nil {
		b.log("clean event log", err)
	}
}

func (b *Bus) log(operation string, err error) {
	if b.logger != nil {
		b.logger.Warn("cluster: "+operation, "err", err)
	}
}

func (b *Bus) Close() {
	if b == nil {
		return
	}
	b.once.Do(func() { close(b.done) })
}
