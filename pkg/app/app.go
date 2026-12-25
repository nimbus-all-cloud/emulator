// Package app is the programmatic Nimbus server: it composes the store,
// provider services, gateway router, admin API, terraform/cost engines, and
// web UI into a single http.Handler plus lifecycle helpers. cmd/server is a
// thin wrapper around it; the Terratest helper also uses it to run ephemeral
// in-process instances.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/adminapi"
	"github.com/nimbus-all-cloud/emulator/pkg/chaos"
	"github.com/nimbus-all-cloud/emulator/pkg/cluster"
	"github.com/nimbus-all-cloud/emulator/pkg/conformance"
	"github.com/nimbus-all-cloud/emulator/pkg/cost"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/events"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/fidelity"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/governance"
	"github.com/nimbus-all-cloud/emulator/pkg/licensing"
	"github.com/nimbus-all-cloud/emulator/pkg/logging"
	"github.com/nimbus-all-cloud/emulator/pkg/marketplace"
	"github.com/nimbus-all-cloud/emulator/pkg/mockapi"
	"github.com/nimbus-all-cloud/emulator/pkg/observability"
	"github.com/nimbus-all-cloud/emulator/pkg/observability/otlpreceiver"
	"github.com/nimbus-all-cloud/emulator/pkg/plugins"
	"github.com/nimbus-all-cloud/emulator/pkg/pods"
	"github.com/nimbus-all-cloud/emulator/pkg/producttelemetry"
	"github.com/nimbus-all-cloud/emulator/pkg/sessions"
	"github.com/nimbus-all-cloud/emulator/pkg/terraform"
	buildversion "github.com/nimbus-all-cloud/emulator/pkg/version"
	"github.com/nimbus-all-cloud/emulator/pkg/webui"
)

// Options configures an App. Zero values fall back to env-derived defaults
// (PORT, NIMBUS_DEFAULT_REGION, NIMBUS_PUBLIC_URL, DATABASE_URL, SQLITE_PATH,
// and the NIMBUS_*_ENABLED feature-delivery variables).
type Options struct {
	Gateway  gateway.Config   // zero → gateway.ConfigFromEnv()
	DB       db.Config        // zero → db.ConfigFromEnv()
	Logger   *slog.Logger     // nil → slog.Default()
	Features featuregate.Gate // nil → environment snapshot, optionally refreshed by owned Flagsmith polling
}

// App is a fully composed Nimbus server, not yet listening.
type App struct {
	cfg        gateway.Config
	dbCfg      db.Config
	store      *db.Store
	srv        *gateway.Server
	services   []gateway.Service
	docker     *dockerx.Client
	logger     *slog.Logger
	metrics    *observability.Registry
	traceStop  func(context.Context) error
	cluster    *cluster.Bus
	governance *governance.Engine
	fidelity   *fidelity.Engine
	chaos      *chaos.Engine
	events     *events.Bus
	background []gateway.LifecycleService
	plugins    *plugins.Manager
	telemetry  *producttelemetry.Manager
	features   featuregate.Gate
	flagsmith  *featuregate.FlagsmithGate // owned Flagsmith poller; nil when the env gate is used
	startedAt  time.Time
	bootStart  time.Time
}

type providerObservers []gateway.ProviderObserver

func (observers providerObservers) ObserveProvider(provider, service, method string, status int, latency time.Duration) {
	for _, observer := range observers {
		if observer != nil {
			observer.ObserveProvider(provider, service, method, status, latency)
		}
	}
}

// isUIPath reports whether a GET path belongs to the embedded dashboard,
// its public-site redirects, or its built static assets rather than to a
// provider emulation endpoint.
func isUIPath(p string) bool {
	if p == "/" || p == "/favicon.ico" || p == "/favicon.svg" {
		return true
	}
	for _, prefix := range []string{"/dashboard", "/login", "/conformance", "/docs", "/assets/", "/service-icons/", "/vite.svg"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// New builds the App: open store → apply all service migrations → build
// router → mount admin/terraform/cost/web UI. Provider registrations live in
// registry.go (SPEC §3.5).
func New(opts Options) (*App, error) {
	bootStart := time.Now()
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	cfg := opts.Gateway
	if cfg.Port == "" && cfg.DefaultRegion == "" {
		cfg = gateway.ConfigFromEnv()
	}
	dbCfg := opts.DB
	if dbCfg.DatabaseURL == "" && dbCfg.SQLitePath == "" {
		dbCfg = db.ConfigFromEnv()
	}
	features, flagsmithGate, err := resolveFeatures(opts, logger)
	if err != nil {
		return nil, err
	}
	flagsmithOwned := flagsmithGate != nil
	defer func() {
		if flagsmithOwned {
			_ = flagsmithGate.Close()
		}
	}()

	store, err := db.Open(dbCfg)
	if err != nil {
		return nil, err
	}

	dockerCli := dockerx.Detect()
	metrics := observability.New()
	otelReceiver := otlpreceiver.New(2048)
	usageTelemetry, err := producttelemetry.NewFromEnv(logger, buildversion.Current)
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("product usage telemetry: %w", err)
	}
	deps := gateway.Deps{Store: store, Docker: dockerCli, Logger: logger, Config: cfg, Observer: providerObservers{metrics, usageTelemetry}}
	pluginRuntime, err := plugins.LoadFromEnv(logger)
	if err != nil {
		store.Close()
		return nil, err
	}
	pluginOwned := true
	defer func() {
		if pluginOwned {
			pluginRuntime.Close()
		}
	}()
	services := registeredServices(deps, pluginRuntime.Services()...)
	catalog := serviceCatalog(services)

	var migrations []db.Migration
	for _, svc := range services {
		migrations = append(migrations, svc.Migrations()...)
	}
	migrations = append(migrations, cluster.Migrations(store)...)
	migrations = append(migrations, governance.Migrations(store)...)
	migrations = append(migrations, fidelity.Migrations(store)...)
	migrations = append(migrations, events.Migrations()...)
	migrations = append(migrations, mockapi.Migrations()...)
	migrations = append(migrations, adminapi.ExtraMigrations()...)
	migrations = append(migrations, conformance.Migrations()...)
	if err := store.ApplyMigrations(migrations); err != nil {
		store.Close()
		return nil, err
	}
	// Marketplace history references workspace metadata, so install it only
	// after the initial alphabetically sorted migration batch has created the
	// workspaces table (notably important on PostgreSQL).
	if err := store.ApplyMigrations(marketplace.Migrations()); err != nil {
		store.Close()
		return nil, err
	}
	if adminapi.EnableAllServicesFromEnv() {
		if err := adminapi.EnsureServicesEnabled(store, catalog); err != nil {
			store.Close()
			return nil, err
		}
	}
	licenseEnforcer, licenseErr := loadLicensing(logger)
	if licenseEnforcer == nil {
		store.Close()
		return nil, licenseErr
	}

	router := gateway.NewRouter(deps)
	router.SetEnabledFunc(func(provider, service string, req *http.Request) bool {
		return adminapi.IsEnabledContext(req.Context(), store, provider, service)
	})
	// Auth/workspace resolution must be the outermost provider interceptor so
	// chaos, enablement, auditing, and service handlers see the same scope.
	if pi := adminapi.ProviderInterceptor(store); pi != nil {
		router.AddInterceptor(pi)
	}
	eventBus, err := events.New(store, logger, events.WithoutAutoStart())
	if err != nil {
		store.Close()
		return nil, err
	}
	eventOwned := true
	defer func() {
		if eventOwned {
			eventBus.Close()
		}
	}()
	router.AddInterceptor(eventBus.Interceptor())
	mockManager, err := mockapi.New(store)
	if err != nil {
		store.Close()
		return nil, err
	}
	var grpcServices []gateway.GRPCService
	for _, svc := range services {
		router.RegisterHTTP(svc)
		if gs, ok := svc.(gateway.GRPCService); ok {
			grpcServices = append(grpcServices, gs)
		}
	}

	root := http.NewServeMux()
	serviceCounts := map[string]int{}
	for provider := range catalog {
		serviceCounts[provider] = router.ServiceCount(provider)
	}
	resourceDeleters := make(map[string]adminapi.ResourceDeleterFunc)
	for _, service := range services {
		key := service.Provider() + "/" + service.Name()
		if deleter, ok := service.(gateway.ResourceDeleter); ok {
			resourceDeleters[key] = deleter.DeleteResource
			continue
		}
		if deleter, ok := service.(gateway.ServiceResourceDeleter); ok {
			fallback := deleter
			serviceName := service.Name()
			resourceDeleters[key] = func(ctx context.Context, typ, name string) error {
				return fallback.DeleteServiceResource(ctx, serviceName, typ, name)
			}
		}
	}
	adminDeps := adminapi.Deps{
		Store:            store,
		Docker:           dockerCli,
		Logger:           logger,
		ResourceDeleters: resourceDeleters,
		License:          licenseEnforcer,
		Features:         features,
		StartedAt:        bootStart,
		ServiceCounts:    serviceCounts,
		ServiceCatalog:   catalog,
		Extra: []adminapi.Mount{{
			Pattern: "GET /plugins",
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"plugins": pluginRuntime.Metadata()})
			}),
		}},
		Ready: func(ctx context.Context) error {
			if err := store.DB().PingContext(ctx); err != nil {
				return err
			}
			var applied int
			return store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&applied)
		},
	}
	adminapi.MountAll(root, adminDeps)
	conformanceService := conformance.NewService(store, features)
	conformance.RegisterPublicRoutes(root, conformanceService)
	root.Handle("/api/v1/conformance/scores", conformance.StructuredErrors(adminapi.ProtectRoot(adminDeps, http.HandlerFunc(conformanceService.Ingest))))
	if observability.EnabledFromEnv() {
		root.Handle("GET /metrics", metrics.Handler(store, buildversion.Current))
	}
	extensions := http.NewServeMux()
	terraform.RegisterRoutes(extensions, store, logger)
	cost.RegisterRoutes(extensions, store)
	marketplaceService, err := marketplace.NewServiceChecked(store, logger)
	if err != nil {
		store.Close()
		return nil, fmt.Errorf("marketplace configuration: %w", err)
	}
	marketplaceService.SetFeatureGate(features)
	marketplace.RegisterRoutes(extensions, marketplaceService)
	producttelemetry.RegisterRoutes(extensions, usageTelemetry)

	// === PHASE-2 EXTENSION POINTS ===
	// Each Phase-2 feature package inserts its wiring at its own marker.
	// Marker PODS: build pod store, apply pod migrations, register pod routes.
	if err := store.ApplyMigrations(pods.Migrations(store.Dialect())); err != nil {
		store.Close()
		return nil, err
	}
	pods.RegisterRoutes(extensions, store)
	// Marker CHAOS: build chaos engine, AddInterceptor, apply migrations, register routes.
	if err := store.ApplyMigrations(chaos.Migrations(store)); err != nil {
		store.Close()
		return nil, err
	}
	clusterBus, err := cluster.New(store, logger)
	if err != nil {
		store.Close()
		return nil, err
	}
	governanceEngine, err := governance.New(store, logger, governance.WithBus(clusterBus))
	if err != nil {
		clusterBus.Close()
		store.Close()
		return nil, err
	}
	router.AddInterceptor(governanceEngine.Interceptor())
	governance.RegisterRoutes(extensions, governanceEngine)
	// Fidelity observes governed provider responses before chaos dispatch and
	// replays only through this in-process router. Its scheduler uses database
	// leases, so multiple PostgreSQL replicas remain safe.
	fidelityEngine, err := fidelity.New(store, logger, fidelity.WithReplayHandler(router))
	if err != nil {
		governanceEngine.Close()
		clusterBus.Close()
		store.Close()
		return nil, err
	}
	router.AddInterceptor(fidelityEngine.Interceptor())
	fidelity.RegisterRoutes(extensions, fidelityEngine)
	chaosEngine, err := chaos.New(store, chaos.WithBus(clusterBus))
	if err != nil {
		fidelityEngine.Close()
		governanceEngine.Close()
		clusterBus.Close()
		store.Close()
		return nil, err
	}
	router.AddInterceptor(chaosEngine.Interceptor())
	chaos.RegisterRoutes(extensions, chaosEngine)
	// Marker SESSIONS: persisted test-run lifecycle, topology snapshots, and
	// evidence exports. It is workspace-scoped by the shared extension guard.
	if err := store.ApplyMigrations(sessions.Migrations()); err != nil {
		chaosEngine.Close()
		fidelityEngine.Close()
		governanceEngine.Close()
		clusterBus.Close()
		store.Close()
		return nil, err
	}
	sessions.RegisterRoutes(extensions, store, logger)
	events.RegisterRoutes(extensions, eventBus)
	if otlpreceiver.EnabledFromEnv() {
		otlpreceiver.RegisterRoutes(extensions, otelReceiver)
	}
	mockapi.RegisterRoutes(extensions, mockManager)
	// Marker LICENSING: expose the centrally loaded license policy.
	licensing.RegisterRoutes(extensions, licenseEnforcer)
	// === END PHASE-2 EXTENSION POINTS ===

	protectedExtensions := adminapi.ProtectRoot(adminDeps, extensions)
	protectedMarketplace := conformance.StructuredErrors(protectedExtensions)
	root.Handle("/api/v1/marketplace/validations/comparisons", protectedMarketplace)
	root.Handle("/api/v1/marketplace/validations/comparisons/", protectedMarketplace)
	for _, prefix := range []string{"/api/v1/terraform", "/api/v1/cost", "/api/v1/marketplace", "/api/v1/telemetry", "/api/v1/pods", "/api/v1/chaos", "/api/v1/sessions", "/api/v1/governance", "/api/v1/fidelity", "/api/v1/events", "/api/v1/webhooks", "/api/v1/webhook-deliveries", "/api/v1/mocks", "/api/v1/otel"} {
		root.Handle(prefix, protectedExtensions)
		root.Handle(prefix+"/", protectedExtensions)
	}
	root.Handle("/api/v1/license", protectedExtensions)
	root.Handle("/mock", protectedExtensions)
	root.Handle("/mock/", protectedExtensions)

	background := []gateway.LifecycleService{}
	for _, service := range services {
		lifecycle, ok := service.(gateway.LifecycleService)
		if !ok {
			continue
		}
		if err := lifecycle.Start(); err != nil {
			for _, started := range background {
				started.Close()
			}
			chaosEngine.Close()
			fidelityEngine.Close()
			governanceEngine.Close()
			clusterBus.Close()
			store.Close()
			return nil, err
		}
		background = append(background, lifecycle)
	}

	var ui http.Handler
	root.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// GET / is shared by the browser presentation response and the S3
		// ListBuckets API. An AWS routing signal wins; an ordinary browser
		// request reaches either headless status or the enabled dashboard.
		providerRoot := r.URL.Path == "/" && router.IsProviderRequest(r)
		if r.Method == http.MethodGet && isUIPath(r.URL.Path) && !providerRoot {
			ui.ServeHTTP(w, r)
			return
		}
		router.ServeHTTP(w, r)
	}))

	grpcMiddleware := adminapi.GRPCMiddleware(store)
	grpcMiddleware.Unary = append(grpcMiddleware.Unary, governanceEngine.GRPCUnaryInterceptor())
	grpcMiddleware.Stream = append(grpcMiddleware.Stream, governanceEngine.GRPCStreamInterceptor())
	grpcMiddleware.Unary = append(grpcMiddleware.Unary, router.GRPCUnaryInterceptor())
	grpcMiddleware.Stream = append(grpcMiddleware.Stream, router.GRPCStreamInterceptor())

	traceStop, tracingEnabled, err := observability.ConfigureTracing(context.Background(), logger, buildversion.Current)
	if err != nil {
		for _, service := range background {
			service.Close()
		}
		chaosEngine.Close()
		fidelityEngine.Close()
		governanceEngine.Close()
		clusterBus.Close()
		store.Close()
		return nil, err
	}
	var handler http.Handler = root
	if observability.EnabledFromEnv() {
		handler = metrics.Middleware(handler)
	}
	handler = usageTelemetry.Middleware(handler)
	handler = observability.TraceMiddleware(handler, tracingEnabled)
	handler = logging.HTTPMiddleware(logger, handler)

	result := &App{
		cfg:        cfg,
		dbCfg:      dbCfg,
		store:      store,
		srv:        gateway.NewServer(cfg, handler, grpcServices, grpcMiddleware),
		services:   services,
		docker:     dockerCli,
		logger:     logger,
		metrics:    metrics,
		traceStop:  traceStop,
		cluster:    clusterBus,
		governance: governanceEngine,
		fidelity:   fidelityEngine,
		chaos:      chaosEngine,
		events:     eventBus,
		background: background,
		plugins:    pluginRuntime,
		telemetry:  usageTelemetry,
		features:   features,
		flagsmith:  flagsmithGate,
		startedAt:  bootStart,
		bootStart:  bootStart,
	}
	ui = webui.Handler(webui.Options{
		DashboardEnabled: func() bool { return result.FeatureEnabled(featuregate.Dashboard) },
	})
	if _, err := eventBus.Publish(context.Background(), events.Event{
		Type: "server.ready", Data: json.RawMessage(`{"status":"ready"}`),
	}); err != nil {
		logger.Warn("nimbus: persist ready event", "err", err)
	}
	eventBus.Start()
	usageTelemetry.Start()
	eventOwned = false
	pluginOwned = false
	if flagsmithGate != nil {
		if err := flagsmithGate.Start(context.Background()); err != nil {
			return nil, fmt.Errorf("feature flagsmith start: %w", err)
		}
	}
	flagsmithOwned = false
	return result, nil
}

// resolveFeatures selects the feature gate. An injected gate remains
// caller-owned; otherwise the app owns any Flagsmith gate it constructs.
func resolveFeatures(opts Options, logger *slog.Logger) (featuregate.Gate, *featuregate.FlagsmithGate, error) {
	if opts.Features != nil {
		return opts.Features, nil, nil
	}
	fallback, err := featuregate.FromEnv()
	if err != nil {
		return nil, nil, fmt.Errorf("feature configuration: %w", err)
	}
	cfg, err := featuregate.ConfigFromOsEnv()
	if err != nil {
		return nil, nil, fmt.Errorf("feature configuration: %w", err)
	}
	if cfg.Enabled && cfg.ServerKey != "" {
		flagsmithGate := featuregate.NewFlagsmithGate(cfg, fallback, logger)
		return flagsmithGate, flagsmithGate, nil
	}
	return fallback, nil, nil
}

// Store returns the underlying state store.
func (a *App) Store() *db.Store { return a.store }

// Config returns the effective gateway configuration.
func (a *App) Config() gateway.Config { return a.cfg }

// FeatureEnabled reports the current feature-delivery decision. It is
// intended for process-owned presentation such as the startup banner and the
// per-request dashboard gate; authorization and correctness must never depend
// on it. A Flagsmith-backed gate evaluates the cached remote value per request
// with the environment fallback before the first successful remote value.
func (a *App) FeatureEnabled(key featuregate.Key) bool {
	if a.features == nil {
		return featuregate.Defaults().Enabled(key)
	}
	return a.features.Enabled(key)
}

// Addr returns the configured listen address (before Listen).
func (a *App) Addr() string { return a.srv.Addr() }

// Serve starts the server on the configured address; it returns
// http.ErrServerClosed on graceful Shutdown.
func (a *App) Serve() error { return a.srv.ListenAndServe() }

// ListenAndServe binds listener (any address, e.g. 127.0.0.1:0 for an
// ephemeral port) and serves; it returns the bound address on success via
// the boundAddr helper, or http.ErrServerClosed on graceful Shutdown.
func (a *App) ListenAndServe(l net.Listener) error { return a.srv.Serve(l) }

// Shutdown gracefully stops HTTP + gRPC and closes the store.
func (a *App) Shutdown(ctx context.Context) error {
	err := a.srv.Shutdown(ctx)
	if a.telemetry != nil {
		a.telemetry.Close()
	}
	if a.events != nil {
		if _, eventErr := a.events.Publish(ctx, events.Event{
			Type: "server.stopping", Data: json.RawMessage(`{"status":"stopping"}`),
		}); eventErr != nil && a.logger != nil {
			a.logger.Warn("nimbus: persist stopping event", "err", eventErr)
		}
		a.events.Close()
	}
	if a.traceStop != nil {
		if traceErr := a.traceStop(ctx); err == nil {
			err = traceErr
		}
	}
	if a.chaos != nil {
		a.chaos.Close()
	}
	if a.fidelity != nil {
		a.fidelity.Close()
	}
	if a.governance != nil {
		a.governance.Close()
	}
	if a.cluster != nil {
		a.cluster.Close()
	}
	for _, service := range a.background {
		service.Close()
	}
	if a.plugins != nil {
		a.plugins.Close()
	}
	if a.flagsmith != nil {
		if cerr := a.flagsmith.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}
	if cerr := a.store.Close(); err == nil {
		err = cerr
	}
	return err
}
