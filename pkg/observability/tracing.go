package observability

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// ConfigureTracing enables OTLP/HTTP export when one of the standard OTLP
// endpoint variables is set. With no endpoint, Nimbus has zero exporter
// goroutines and the returned shutdown is a no-op.
func ConfigureTracing(ctx context.Context, logger *slog.Logger, version string) (func(context.Context) error, bool, error) {
	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"))
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	}
	if endpoint == "" {
		return func(context.Context) error { return nil }, false, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, false, err
	}
	res, err := resource.Merge(resource.Default(), resource.NewWithAttributes(
		semconv.SchemaURL,
		semconv.ServiceName("nimbus"),
		semconv.ServiceVersion(version),
	))
	if err != nil {
		return nil, false, err
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(res))
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	if logger != nil {
		logger.Info("nimbus: OpenTelemetry tracing enabled", "endpoint", endpoint)
	}
	return provider.Shutdown, true, nil
}

func TraceMiddleware(next http.Handler, enabled bool) http.Handler {
	if !enabled {
		return next
	}
	return otelhttp.NewHandler(next, "nimbus.http", otelhttp.WithMessageEvents(otelhttp.ReadEvents, otelhttp.WriteEvents))
}
