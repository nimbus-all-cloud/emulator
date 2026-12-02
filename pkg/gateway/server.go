package gateway

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"google.golang.org/grpc"
)

// Server serves HTTP/1.1 + h2c (gRPC) on one port (SPEC §3.1).
// Requests with Content-Type: application/grpc over HTTP/2 are handed to the
// grpc.Server; everything else goes to the HTTP handler.
type Server struct {
	cfg  Config
	http *http.Server
	grpc *grpc.Server
}

// GRPCMiddleware configures cross-cutting behavior for gRPC calls. The order
// is significant: the first interceptor is outermost, matching Router's HTTP
// interceptor contract.
type GRPCMiddleware struct {
	Unary  []grpc.UnaryServerInterceptor
	Stream []grpc.StreamServerInterceptor
}

// NewServer builds the h2c server. grpcServices may be empty; when non-nil a
// grpc.Server is created and every GRPCService is registered on it.
func NewServer(cfg Config, handler http.Handler, grpcServices []GRPCService, middleware ...GRPCMiddleware) *Server {
	var gs *grpc.Server
	if len(grpcServices) > 0 {
		var unary []grpc.UnaryServerInterceptor
		var stream []grpc.StreamServerInterceptor
		for _, configured := range middleware {
			unary = append(unary, configured.Unary...)
			stream = append(stream, configured.Stream...)
		}
		var options []grpc.ServerOption
		if len(unary) > 0 {
			options = append(options, grpc.ChainUnaryInterceptor(unary...))
		}
		if len(stream) > 0 {
			options = append(options, grpc.ChainStreamInterceptor(stream...))
		}
		gs = grpc.NewServer(options...)
		for _, svc := range grpcServices {
			svc.RegisterGRPC(gs)
		}
	}
	h := handler
	if gs != nil {
		h = grpcHandoff(gs, handler)
	}
	return &Server{
		cfg:  cfg,
		grpc: gs,
		http: &http.Server{
			Addr:              ":" + cfg.Port,
			Handler:           h2c.NewHandler(h, &http2.Server{}),
			ReadHeaderTimeout: 30 * time.Second,
		},
	}
}

// grpcHandoff routes gRPC requests (HTTP/2 + application/grpc) to the
// grpc.Server and everything else to the HTTP handler.
func grpcHandoff(gs *grpc.Server, other http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			gs.ServeHTTP(w, r)
			return
		}
		other.ServeHTTP(w, r)
	})
}

// GRPCServer exposes the underlying grpc.Server, or nil when no gRPC services
// are registered.
func (s *Server) GRPCServer() *grpc.Server { return s.grpc }

// Addr returns the configured listen address.
func (s *Server) Addr() string { return s.http.Addr }

// ListenAndServe starts the server; it returns http.ErrServerClosed on a
// graceful Shutdown.
func (s *Server) ListenAndServe() error { return s.http.ListenAndServe() }

// Serve accepts connections on an already-bound listener (e.g. one bound to
// 127.0.0.1:0 for an ephemeral test port). It returns http.ErrServerClosed
// on a graceful Shutdown.
func (s *Server) Serve(l net.Listener) error { return s.http.Serve(l) }

// Shutdown gracefully stops the HTTP server and the gRPC server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.grpc != nil {
		stopped := make(chan struct{})
		go func() {
			s.grpc.GracefulStop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-ctx.Done():
			s.grpc.Stop()
		}
	}
	return s.http.Shutdown(ctx)
}
