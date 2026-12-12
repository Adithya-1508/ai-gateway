package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"ai-gateway/internal/proxy"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		slog.Error("gateway_failed", "error", err.Error())
		os.Exit(1)
	}

}

func run(ctx context.Context) error {
	config, err := loadConfig()
	if err != nil {
		return fmt.Errorf("configuration error: %w", err)
	}

	store, cleanup, err := initializeTelemetryStore(ctx, config.DatabaseURL)

	if err != nil {
		return fmt.Errorf("telemetry initialization failed: %w", err)
	}

	safeToCloseStore := true

	defer func() {
		if !safeToCloseStore {
			slog.Warn("telemetry_store_cleanup_skipped")
			return
		}

		cleanup()
		slog.Info("telemetry_store_closed")
	}()

	upstream := proxy.NewUpstreamClient(config.OllamaURL)

	handler, err := proxy.NewHandlerWithStore(upstream, config.MaxConcurrentRequests, store)
	if err != nil {
		return fmt.Errorf("handler initialization failed: %w", err)
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", healthHandler)

	mux.HandleFunc("POST /v1/chat/completions", handler.HandleChat)

	lifecycle := newHandlerLifecycle()

	server := newServer(config.Address, lifecycle.wrap(mux))

	slog.Info(
		"gateway_starting",
		"address", server.Addr,
		"max_concurrent_requests",
		config.MaxConcurrentRequests,
		"persistence_enabled",
		config.DatabaseURL != "",
	)

	serveErr := serve(ctx, server)

	// Ensure connections are closed even if serving
	// ended because of an unexpected listener error.
	closeErr := server.Close()

	if err := lifecycle.drain(handlerCleanupTimeout); err != nil {
		safeToCloseStore = false

		slog.Error("handler_drain_failed")

		return errors.Join(serveErr, closeErr, fmt.Errorf("handler cleanup failed: %w", err))
	}

	slog.Info("handlers_drained")

	return errors.Join(serveErr, closeErr)
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"ok"}`))
}
