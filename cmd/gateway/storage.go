package main

import (
	"context"

	"ai-gateway/internal/proxy"
	"ai-gateway/internal/storage/postgres"
)

func initializeTelemetryStore(ctx context.Context, databaseURL string) (proxy.TelemetryStore, func(), error) {
	if databaseURL == "" {
		return proxy.NoopTelemetryStore{}, func() {}, nil
	}

	pool, err := postgres.NewPool(ctx, databaseURL)

	if err != nil {
		return nil, nil, err
	}

	store := postgres.NewTelemetryStore(pool)

	return store, pool.Close, nil
}
