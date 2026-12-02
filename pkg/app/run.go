package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/logging"
)

// RunMain configures logging, initializes an App from environment variables,
// serves HTTP and gRPC until SIGTERM or SIGINT, and returns the process exit
// code. Both cmd/server and the multi-call `nimbus-server` / `nimbus serve`
// entrypoint delegate here so container images ship a single static binary.
func RunMain() int {
	logger, configuredLevel, err := logging.NewFromEnv(os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nimbus: logging configuration:", err)
		return 1
	}
	slog.SetDefault(logger)
	logger.Info("nimbus: logging configured", "minimum_level", configuredLevel.String())

	a, err := New(Options{Logger: logger})
	if err != nil {
		logger.Error("init", "err", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	listener, err := net.Listen("tcp", a.Addr())
	if err != nil {
		logger.Error("listen", "addr", a.Addr(), "err", err)
		return 1
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- a.ListenAndServe(listener)
	}()
	if logging.Enabled(logger, slog.LevelInfo) {
		fmt.Print(a.Banner())
	}

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.Shutdown(shutdownCtx); err != nil {
			logger.Error("shutdown", "err", err)
			return 1
		}
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("serve", "err", err)
			return 1
		}
	}
	return 0
}
