// Package gateway implements routing, middleware, and service contracts.
package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"google.golang.org/grpc"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
)

// Config is the static gateway configuration from env (SPEC §3.2).
type Config struct {
	Port          string // PORT, default "1704"
	DefaultRegion string // NIMBUS_DEFAULT_REGION, default "us-east-1"
	PublicURL     string // NIMBUS_PUBLIC_URL, default "http://localhost:<PORT>"
	ProviderURL   string // NIMBUS_PROXY_PUBLIC_URL, default PublicURL
}

// ConfigFromEnv reads the gateway and advertised provider endpoint settings.
func ConfigFromEnv() Config {
	cfg := Config{
		Port:          os.Getenv("PORT"),
		DefaultRegion: os.Getenv("NIMBUS_DEFAULT_REGION"),
		PublicURL:     os.Getenv("NIMBUS_PUBLIC_URL"),
		ProviderURL:   os.Getenv("NIMBUS_PROXY_PUBLIC_URL"),
	}
	if cfg.Port == "" {
		cfg.Port = "1704"
	}
	if cfg.DefaultRegion == "" {
		cfg.DefaultRegion = "us-east-1"
	}
	if cfg.PublicURL == "" {
		cfg.PublicURL = "http://localhost:" + cfg.Port
	}
	if cfg.ProviderURL == "" {
		cfg.ProviderURL = cfg.PublicURL
	}
	return cfg
}

// Deps are the shared dependencies handed to every emulated service.
type Deps struct {
	Store    *db.Store
	Docker   *dockerx.Client // nil-safe: Docker unavailable → simulated mode
	Logger   *slog.Logger
	Config   Config
	Observer ProviderObserver // nil-safe operational metrics hook
}

// ProviderObserver receives one completed, resolved provider call. It keeps
// gateway independent from the concrete Prometheus/telemetry implementation.
type ProviderObserver interface {
	ObserveProvider(provider, service, method string, status int, latency time.Duration)
}

// Logger returns a usable logger even when Deps.Logger is nil.
func (d Deps) LoggerOrDefault() *slog.Logger {
	if d.Logger != nil {
		return d.Logger
	}
	return slog.Default()
}

// Service is implemented by every emulated service (SPEC §3.5).
type Service interface {
	Provider() string           // "aws" | "azure" | "gcp"
	Name() string               // "s3", "sqs", "pubsub", ...
	Migrations() []db.Migration // DDL owned by this service
	// RegisterHTTP mounts the service's emulation endpoints.
	// The mux patterns are already provider-scoped by the router
	// (e.g. an AWS service sees paths AFTER /aws stripping).
	RegisterHTTP(mux *http.ServeMux)
}

// ResourceDeleter is the optional lifecycle contract used by the admin API's
// single and bulk resource deletion endpoints. Implementations remove
// service-owned state and external side effects (for example Docker child
// containers); the admin API removes the canonical registry row afterwards.
// typ and name are the final two segments of the registry resource ID.
type ResourceDeleter interface {
	Service
	DeleteResource(ctx context.Context, typ, name string) error
}

// ServiceResourceDeleter is the provider-level fallback for services whose
// resource state follows shared table conventions. App binds the concrete
// service name when registering it. A service-specific ResourceDeleter takes
// precedence when external runtimes or custom cascades require it.
type ServiceResourceDeleter interface {
	Service
	DeleteServiceResource(ctx context.Context, service, typ, name string) error
}

// GRPCService is the optional interface for gRPC-capable services (GCP Pub/Sub).
type GRPCService interface {
	Service
	RegisterGRPC(s *grpc.Server)
}

// LifecycleService is implemented by provider services with background work.
// App starts these only after every migration and extension is ready, and
// closes them before the shared store. Most services remain request-driven
// and do not implement this interface.
type LifecycleService interface {
	Service
	Start() error
	Close()
}
