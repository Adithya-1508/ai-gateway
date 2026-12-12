package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

const gracefulShutdownTimeout = 30 * time.Second

func serve(ctx context.Context, server *http.Server) error {
	return serveWithTimeout(ctx, server, gracefulShutdownTimeout)
}
func serveWithTimeout(ctx context.Context, server *http.Server, timeout time.Duration) error {
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("listener initialization failed: %w", err)
	}

	defer listener.Close()

	return serveListener(ctx, server, listener, timeout)
}

func serveListener(ctx context.Context, server *http.Server, listener net.Listener, timeout time.Duration) error {
	serverErrors := make(chan error, 1)

	go func() {
		serverErrors <- server.Serve(listener)
	}()

	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}

		return fmt.Errorf("HTTP server failed: %w", err)

	case <-ctx.Done():
		slog.Info("gateway_shutdown_started")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Warn("graceful_shutdown_failed")

		closeErr := server.Close()

		return errors.Join(fmt.Errorf("HTTP shutdown failed: %w", err), closeErr)
	}

	err := <-serverErrors

	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("HTTP server failed: %w", err)
	}

	slog.Info("http_server_stopped")

	return nil
}
