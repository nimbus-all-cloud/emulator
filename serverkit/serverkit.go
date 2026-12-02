// Package serverkit provides public lifecycle primitives for embedding
// an in-process or ephemeral Nimbus emulator instance within tests and tools.
package serverkit

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// Server encapsulates a running in-process Nimbus instance.
type Server struct {
	app      *app.App
	listener net.Listener
	endpoint string
}

// Options configures an embedded Nimbus Server.
type Options struct {
	Region     string
	SQLitePath string
	Logger     *slog.Logger
}

// Start launches an in-process Nimbus server bound to 127.0.0.1 on an
// available ephemeral port.
func Start(opts Options) (*Server, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("serverkit: listen failed: %w", err)
	}

	port := fmt.Sprintf("%d", l.Addr().(*net.TCPAddr).Port)
	endpoint := fmt.Sprintf("http://%s", l.Addr().String())

	a, err := app.New(app.Options{
		Gateway: gateway.Config{
			Port:          port,
			DefaultRegion: opts.Region,
		},
		DB: db.Config{
			SQLitePath: opts.SQLitePath,
		},
		Logger: opts.Logger,
	})
	if err != nil {
		_ = l.Close()
		return nil, fmt.Errorf("serverkit: app initialization failed: %w", err)
	}

	s := &Server{
		app:      a,
		listener: l,
		endpoint: endpoint,
	}

	go func() {
		_ = a.ListenAndServe(l)
	}()

	return s, nil
}

// Endpoint returns the HTTP base URL ("http://127.0.0.1:PORT").
func (s *Server) Endpoint() string {
	return s.endpoint
}

// DB returns the underlying SQLite database handle, allowing consistent snapshot/restore operations.
func (s *Server) DB() *sql.DB {
	return s.app.Store().DB()
}

// Shutdown gracefully terminates the embedded server.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.app.Shutdown(ctx)
}
