package governance

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/admissionctx"
	"github.com/nimbus-all-cloud/emulator/pkg/cluster"
	"github.com/nimbus-all-cloud/emulator/pkg/cost"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const TopicConfig = "governance.config"

type Option func(*Engine)

func WithBus(bus *cluster.Bus) Option { return func(engine *Engine) { engine.bus = bus } }
func WithHTTPClient(client *http.Client) Option {
	return func(engine *Engine) {
		if client != nil {
			engine.httpClient = client
		}
	}
}

type usageSample struct {
	workspace, provider, service string
	requestBytes, responseBytes  int64
	latency                      time.Duration
	mutation, failed             bool
}

// Engine is the governance policy and background-delivery coordinator. The
// database remains authoritative; the quota cache is invalidated through the
// existing cross-replica cluster bus.
type Engine struct {
	store      *db.Store
	logger     *slog.Logger
	bus        *cluster.Bus
	httpClient *http.Client
	nodeID     string

	quotaMu sync.RWMutex
	quotas  map[string]Quota

	usageCh chan usageSample
	done    chan struct{}
	close   sync.Once
	wg      sync.WaitGroup
}

func New(store *db.Store, logger *slog.Logger, options ...Option) (*Engine, error) {
	if store == nil {
		return nil, fmt.Errorf("governance: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	engine := &Engine{
		store: store, logger: logger, httpClient: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		nodeID: governanceNodeID(), quotas: map[string]Quota{}, usageCh: make(chan usageSample, 8192),
		done: make(chan struct{}),
	}
	for _, option := range options {
		option(engine)
	}
	if err := engine.reloadQuotas(); err != nil {
		return nil, err
	}
	store.SetResourceHooks(engine.admitResource, engine.observeResource)
	engine.wg.Add(1)
	go engine.usageLoop()
	engine.wg.Add(1)
	go engine.controlLoop()
	return engine, nil
}

func governanceNodeID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "governance-" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("governance-%d", time.Now().UnixNano())
}

func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.close.Do(func() {
		e.store.SetResourceHooks(nil, nil)
		close(e.done)
		e.wg.Wait()
	})
}

func (e *Engine) controlLoop() {
	defer e.wg.Done()
	var events <-chan cluster.Event
	cancel := func() {}
	if e.bus != nil {
		events, cancel = e.bus.Subscribe(TopicConfig)
	}
	defer cancel()
	reload := time.NewTicker(30 * time.Second)
	retention := time.NewTicker(time.Hour)
	siem := time.NewTicker(500 * time.Millisecond)
	cleanup := time.NewTicker(5 * time.Minute)
	defer reload.Stop()
	defer retention.Stop()
	defer siem.Stop()
	defer cleanup.Stop()
	for {
		select {
		case <-e.done:
			return
		case <-events:
			if err := e.reloadQuotas(); err != nil {
				e.logger.Warn("governance: reload quotas", "err", err)
			}
		case <-reload.C:
			if err := e.reloadQuotas(); err != nil {
				e.logger.Warn("governance: periodic quota reload", "err", err)
			}
		case <-retention.C:
			if err := e.runAllRetention("scheduler"); err != nil {
				e.logger.Warn("governance: scheduled retention", "err", err)
			}
		case <-siem.C:
			e.deliverSIEMOnce()
		case <-cleanup.C:
			e.cleanupOperationalRows()
		}
	}
}

type quotaStatusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newBufferedResponse() *bufferedResponse    { return &bufferedResponse{header: make(http.Header)} }
func (w *bufferedResponse) Header() http.Header { return w.header }
func (w *bufferedResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *bufferedResponse) Write(value []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(value)
}
func (w *bufferedResponse) Flush() {}
func (w *bufferedResponse) commit(target http.ResponseWriter) {
	for key, values := range w.header {
		target.Header()[key] = append([]string(nil), values...)
	}
	status := w.status
	if status == 0 {
		status = http.StatusOK
	}
	target.WriteHeader(status)
	_, _ = target.Write(w.body.Bytes())
}

func (w *quotaStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *quotaStatusWriter) Write(value []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(value)
	w.bytes += int64(n)
	return n, err
}

func (w *quotaStatusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Interceptor meters every resolved provider call and enforces configured
// rate limits and advisory mutation locks. Resource/cost/storage admission is
// enforced atomically by the registry hook installed in New.
func (e *Engine) Interceptor() func(string, string, http.Handler) http.Handler {
	return func(provider, service string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			started := time.Now()
			workspace := workspacectx.From(request.Context())
			requestBytes := request.ContentLength
			if requestBytes < 0 {
				requestBytes = 0
			}
			if err := e.consumeRate(workspace); err != nil {
				status := http.StatusTooManyRequests
				if _, ok := err.(*QuotaError); !ok {
					status = http.StatusServiceUnavailable
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "quota": "max_requests_per_minute"})
				e.enqueueUsage(usageSample{workspace: workspace, provider: provider, service: service,
					requestBytes: requestBytes, latency: time.Since(started), mutation: isMutation(request.Method), failed: true})
				return
			}
			if isMutation(request.Method) {
				if lock := e.blockingLock(request, provider, service); lock != nil {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusLocked)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error": "resource is locked", "lock_id": lock.ID, "owner": lock.Owner,
						"reason": lock.Reason, "expires_at": lock.ExpiresAt,
					})
					e.enqueueUsage(usageSample{workspace: workspace, provider: provider, service: service,
						requestBytes: requestBytes, latency: time.Since(started), mutation: true, failed: true})
					return
				}
			}
			responseTarget := w
			var admissionState *admissionctx.State
			var buffered *bufferedResponse
			if isMutation(request.Method) {
				ctx, state := admissionctx.With(request.Context())
				request = request.WithContext(ctx)
				admissionState = state
				defer admissionState.Close()
				buffered = newBufferedResponse()
				responseTarget = buffered
			}
			recorder := &quotaStatusWriter{ResponseWriter: responseTarget}
			next.ServeHTTP(recorder, request)
			if admissionState != nil && admissionState.Err() != nil {
				err := admissionState.Err()
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "60")
				w.Header().Set("X-Nimbus-Quota-Rejected", "true")
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "code": "governance_quota_exceeded"})
				e.enqueueUsage(usageSample{
					workspace: workspace, provider: provider, service: service,
					requestBytes: requestBytes, latency: time.Since(started), mutation: true, failed: true,
				})
				return
			}
			if buffered != nil {
				buffered.commit(w)
			}
			e.enqueueUsage(usageSample{
				workspace: workspace, provider: provider, service: service,
				requestBytes: requestBytes, responseBytes: recorder.bytes, latency: time.Since(started),
				mutation: isMutation(request.Method), failed: recorder.status >= 400,
			})
		})
	}
}

func isMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func (e *Engine) enqueueUsage(sample usageSample) {
	select {
	case e.usageCh <- sample:
	case <-e.done:
	}
}

func (e *Engine) usageLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	pending := map[string]usageAggregate{}
	flush := func() {
		if len(pending) == 0 {
			return
		}
		if err := e.persistUsage(pending); err != nil {
			e.logger.Warn("governance: persist usage", "err", err)
			return
		}
		pending = map[string]usageAggregate{}
	}
	for {
		select {
		case sample := <-e.usageCh:
			aggregateUsage(pending, sample)
			if len(pending) >= 256 {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-e.done:
			for {
				select {
				case sample := <-e.usageCh:
					aggregateUsage(pending, sample)
				default:
					flush()
					return
				}
			}
		}
	}
}

func (e *Engine) observeResource(ctx context.Context, event db.ResourceEvent) {
	resource := event.Resource
	estimate, err := cost.EstimateResource(resource)
	if err == nil {
		resource.CostMonthly = estimate.Monthly
		_ = e.store.UpdateResourceCostContext(ctx, resource.ID, estimate.Monthly)
	}
	storage := int64(len(resource.ID) + len(resource.Name) + len(resource.Attributes))
	_, err = e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO governance_resource_events
		(workspace,resource_id,action,provider,service,monthly_cost,storage_bytes,at)
		VALUES (?,?,?,?,?,?,?,?)`), workspacectx.From(ctx), resource.ID, event.Action,
		resource.Provider, resource.Service, resource.CostMonthly, storage, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		e.logger.Warn("governance: record resource event", "err", err, "resource", resource.ID)
	}
}

func (e *Engine) admitResource(ctx context.Context, resource *db.Resource, state db.ResourceAdmissionState) error {
	quota := e.cachedQuota(workspacectx.From(ctx))
	projectedCount := state.CurrentCount
	if !state.Exists {
		projectedCount++
	}
	if quota.MaxResources > 0 && !state.Exists && projectedCount > quota.MaxResources {
		return &QuotaError{Name: "max_resources", Limit: fmt.Sprint(quota.MaxResources), Current: fmt.Sprint(state.CurrentCount)}
	}
	// Existing resources may always be updated. This prevents a policy lowered
	// below current use from freezing repair/delete workflows; ceilings apply
	// to new admission and current usage remains visible in /status.
	if state.Exists {
		return nil
	}
	newStorage := int64(len(resource.ID) + len(resource.Name) + len(resource.Attributes))
	projectedStorage := state.CurrentStorageBytes - state.ExistingStorageBytes + newStorage
	if quota.MaxStorageBytes > 0 && projectedStorage > quota.MaxStorageBytes {
		return &QuotaError{Name: "max_storage_bytes", Limit: fmt.Sprint(quota.MaxStorageBytes), Current: fmt.Sprint(state.CurrentStorageBytes)}
	}
	if quota.MaxMonthlyCost > 0 {
		estimate, err := cost.EstimateResource(*resource)
		if err != nil {
			return fmt.Errorf("governance: estimate resource cost: %w", err)
		}
		// Persist the value used for admission in this same transaction. This
		// keeps the next replica's projected total authoritative after the
		// per-workspace PostgreSQL advisory lock is released.
		resource.CostMonthly = estimate.Monthly
		projectedCost := state.CurrentMonthlyCost - state.ExistingMonthlyCost + estimate.Monthly
		if projectedCost > quota.MaxMonthlyCost+0.0000001 {
			return &QuotaError{Name: "max_monthly_cost", Limit: fmt.Sprintf("%.4f", quota.MaxMonthlyCost), Current: fmt.Sprintf("%.4f", state.CurrentMonthlyCost)}
		}
	}
	return nil
}

func (e *Engine) cleanupOperationalRows() {
	cutoff := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339Nano)
	_, _ = e.store.DB().Exec(e.store.Rebind(`DELETE FROM governance_rate_windows WHERE updated_at < ?`), cutoff)
	_, _ = e.store.DB().Exec(e.store.Rebind(`DELETE FROM governance_locks WHERE expires_at != '' AND expires_at < ?`), time.Now().UTC().Format(time.RFC3339Nano))
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func trimmed(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) > max {
		return value[:max]
	}
	return value
}
