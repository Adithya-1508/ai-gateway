package postgres

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestNewPool_EmptyURL(t *testing.T) {
	pool, err := NewPool(context.Background(), "")

	if err == nil {
		t.Fatal("expected an error for empty database URL")
	}

	if pool != nil {
		pool.Close()
		t.Fatal("expected nil pool")
	}
}

func TestNewPool_Integration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")

	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	pool, err := NewPool(ctx, databaseURL)
	if err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer pool.Close()

	var result int

	err = pool.QueryRow(ctx, "SELECT 1").Scan(&result)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	if result != 1 {
		t.Fatalf("expected 1, got %d", result)
	}

	t.Logf("Database connection successful")
	t.Logf("Maximum connections: %d", pool.Stat().MaxConns())
	t.Logf("Total connections: %d", pool.Stat().TotalConns())
	t.Logf("Idle connections: %d", pool.Stat().IdleConns())
}
