package fidelity

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

type Option func(*Engine)

func WithReplayHandler(handler http.Handler) Option {
	return func(engine *Engine) { engine.replayHandler = handler }
}

func WithHTTPClient(client *http.Client) Option {
	return func(engine *Engine) {
		if client != nil {
			engine.httpClient = client
		}
	}
}

type captureCache struct {
	loadedAt time.Time
	items    []Capture
}

type Engine struct {
	store         *db.Store
	logger        *slog.Logger
	replayHandler http.Handler
	httpClient    *http.Client
	nodeID        string
	leaseDuration time.Duration
	leaseRenewal  time.Duration

	cacheMu       sync.RWMutex
	cache         map[string]captureCache
	replicationMu sync.Mutex
	done          chan struct{}
	once          sync.Once
	wg            sync.WaitGroup
}

func New(store *db.Store, logger *slog.Logger, options ...Option) (*Engine, error) {
	if store == nil {
		return nil, fmt.Errorf("fidelity: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	engine := &Engine{
		store: store, logger: logger, nodeID: fidelityID("fidelity-node-"),
		cache: map[string]captureCache{}, done: make(chan struct{}),
		leaseDuration: 30 * time.Second, leaseRenewal: 10 * time.Second,
		httpClient: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
	for _, option := range options {
		option(engine)
	}
	engine.wg.Add(1)
	go engine.replicationLoop()
	return engine, nil
}

func fidelityID(prefix string) string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return prefix + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
}

func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.once.Do(func() {
		close(e.done)
		e.wg.Wait()
	})
}

func (e *Engine) invalidate(workspace string) {
	e.cacheMu.Lock()
	delete(e.cache, workspace)
	e.cacheMu.Unlock()
}
