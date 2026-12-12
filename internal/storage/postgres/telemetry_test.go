package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"ai-gateway/internal/proxy"
)

func TestTelemetryStore_Save_Integration(t *testing.T) {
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
		t.Fatalf("pool initialization failed: %v", err)
	}
	defer pool.Close()

	store := NewTelemetryStore(pool)

	var id [16]byte

	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal("failed to generate test request ID")
	}

	requestID := hex.EncodeToString(id[:])

	defer func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		_, err := pool.Exec(
			cleanupCtx,
			"DELETE FROM request_logs WHERE request_id = $1",
			requestID,
		)

		if err != nil {
			t.Error("failed to clean up test record")
		}
	}()

	telemetry := proxy.RequestTelemetry{
		RequestID:  requestID,
		Model:      "llama3.2",
		Outcome:    "success",
		StatusCode: 200,

		Timing: proxy.RequestTiming{
			TotalDuration:    9074 * time.Microsecond,
			UpstreamDuration: 3815 * time.Microsecond,
		},

		Usage: &proxy.TokenUsage{
			PromptTokens:     33,
			CompletionTokens: 75,
			TotalTokens:      108,
		},
	}

	if err := store.Save(ctx, telemetry); err != nil {
		t.Fatalf("telemetry save failed: %v", err)
	}

	var model string
	var outcome string
	var statusCode int
	var totalDuration int64
	var upstreamDuration int64
	var overhead int64
	var promptTokens int64
	var completionTokens int64
	var totalTokens int64
	var usageAvailable bool

	err = pool.QueryRow(ctx, `
		SELECT
			model,
			outcome,
			status_code,
			total_duration_us,
			upstream_duration_us,
			gateway_overhead_us,
			prompt_tokens,
			completion_tokens,
			total_tokens,
			usage_available
		FROM request_logs
		WHERE request_id = $1
	`, requestID).Scan(
		&model,
		&outcome,
		&statusCode,
		&totalDuration,
		&upstreamDuration,
		&overhead,
		&promptTokens,
		&completionTokens,
		&totalTokens,
		&usageAvailable,
	)

	if err != nil {
		t.Fatalf("failed to retrieve record: %v", err)
	}

	if model != "llama3.2" ||
		outcome != "success" ||
		statusCode != 200 {
		t.Fatal("incorrect request metadata")
	}

	if totalDuration != 9074 ||
		upstreamDuration != 3815 ||
		overhead != 5259 {
		t.Fatal("incorrect request timing")
	}

	if promptTokens != 33 ||
		completionTokens != 75 ||
		totalTokens != 108 ||
		!usageAvailable {
		t.Fatal("incorrect token usage")
	}

	t.Log("Telemetry successfully persisted")
	t.Log("Request metadata verified")
	t.Log("Generated overhead verified")
	t.Log("Token usage verified")
}

func newRepositoryTestTelemetry(t *testing.T) proxy.RequestTelemetry {
	t.Helper()

	var id [16]byte

	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal("failed to generate request ID")
	}

	return proxy.RequestTelemetry{
		RequestID:  hex.EncodeToString(id[:]),
		Model:      "llama3.2",
		Outcome:    "success",
		StatusCode: 200,
		Timing: proxy.RequestTiming{
			TotalDuration:    10 * time.Millisecond,
			UpstreamDuration: 8 * time.Millisecond,
		},
	}
}

func TestTelemetryStore_EdgeCases(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")

	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	pool, err := NewPool(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	store := NewTelemetryStore(pool)

	newTelemetry := func(t *testing.T) proxy.RequestTelemetry {
		t.Helper()

		telemetry := newRepositoryTestTelemetry(t)

		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(
				context.Background(),
				5*time.Second,
			)
			defer cancel()

			_, err := pool.Exec(
				cleanupCtx,
				"DELETE FROM request_logs WHERE request_id = $1",
				telemetry.RequestID,
			)
			if err != nil {
				t.Error("test record cleanup failed")
			}
		})

		return telemetry
	}

	t.Run("missing_usage", func(t *testing.T) {
		telemetry := newTelemetry(t)

		if err := store.Save(ctx, telemetry); err != nil {
			t.Fatal(err)
		}

		var allNull bool
		var available bool

		err := pool.QueryRow(ctx, `
			SELECT
				prompt_tokens IS NULL
				AND completion_tokens IS NULL
				AND total_tokens IS NULL,
				usage_available
			FROM request_logs
			WHERE request_id = $1
		`, telemetry.RequestID).Scan(
			&allNull,
			&available,
		)

		if err != nil {
			t.Fatal(err)
		}

		if !allNull || available {
			t.Fatal("missing usage was incorrectly stored")
		}
	})

	t.Run("zero_usage", func(t *testing.T) {
		telemetry := newTelemetry(t)
		telemetry.Usage = &proxy.TokenUsage{}

		if err := store.Save(ctx, telemetry); err != nil {
			t.Fatal(err)
		}

		var prompt, completion, total int64
		var available bool

		err := pool.QueryRow(ctx, `
			SELECT
				prompt_tokens,
				completion_tokens,
				total_tokens,
				usage_available
			FROM request_logs
			WHERE request_id = $1
		`, telemetry.RequestID).Scan(
			&prompt,
			&completion,
			&total,
			&available,
		)

		if err != nil {
			t.Fatal(err)
		}

		if prompt != 0 || completion != 0 ||
			total != 0 || !available {
			t.Fatal("zero usage was incorrectly stored")
		}
	})

	t.Run("missing_status", func(t *testing.T) {
		telemetry := newTelemetry(t)
		telemetry.StatusCode = 0
		telemetry.Outcome = "cancelled"

		if err := store.Save(ctx, telemetry); err != nil {
			t.Fatal(err)
		}

		var statusNull bool

		err := pool.QueryRow(ctx, `
			SELECT status_code IS NULL
			FROM request_logs
			WHERE request_id = $1
		`, telemetry.RequestID).Scan(&statusNull)

		if err != nil {
			t.Fatal(err)
		}

		if !statusNull {
			t.Fatal("missing status must be NULL")
		}
	})

	t.Run("duplicate_request_id", func(t *testing.T) {
		telemetry := newTelemetry(t)

		if err := store.Save(ctx, telemetry); err != nil {
			t.Fatal(err)
		}

		if err := store.Save(ctx, telemetry); err == nil {
			t.Fatal("duplicate request ID accepted")
		}

		var count int

		err := pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM request_logs
			WHERE request_id = $1
		`, telemetry.RequestID).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 1 {
			t.Fatalf("expected one record, got %d", count)
		}
	})

	t.Run("cancelled_context", func(t *testing.T) {
		telemetry := newTelemetry(t)

		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()

		err := store.Save(cancelledCtx, telemetry)

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation error, got %v", err)
		}

		var count int

		err = pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM request_logs
			WHERE request_id = $1
		`, telemetry.RequestID).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatal("cancelled operation persisted a record")
		}
	})

	t.Run("negative_duration", func(t *testing.T) {
		telemetry := newTelemetry(t)

		telemetry.Timing.TotalDuration = -time.Millisecond

		if err := store.Save(ctx, telemetry); err == nil {
			t.Fatal("negative duration accepted")
		}
	})

	t.Run("missing_request_id", func(t *testing.T) {
		telemetry := newRepositoryTestTelemetry(t)
		telemetry.RequestID = ""

		if err := store.Save(ctx, telemetry); err == nil {
			t.Fatal("missing request ID accepted")
		}
	})
}

func TestTelemetryStore_ConcurrentSave(t *testing.T) {
	const requestCount = 20

	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	pool, err := NewPool(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	store := NewTelemetryStore(pool)

	records := make(
		[]proxy.RequestTelemetry,
		requestCount,
	)

	requestIDs := make([]string, requestCount)

	for i := range records {
		records[i] = newRepositoryTestTelemetry(t)

		records[i].Usage = &proxy.TokenUsage{
			PromptTokens:     33,
			CompletionTokens: 75,
			TotalTokens:      108,
		}

		requestIDs[i] = records[i].RequestID
	}

	defer func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		_, err := pool.Exec(cleanupCtx, `
			DELETE FROM request_logs
			WHERE request_id = ANY($1::varchar[])
		`, requestIDs)

		if err != nil {
			t.Error("concurrent test cleanup failed")
		}
	}()

	var wg sync.WaitGroup

	start := make(chan struct{})
	results := make(chan error, requestCount)

	for _, telemetry := range records {
		wg.Add(1)

		go func(record proxy.RequestTelemetry) {
			defer wg.Done()

			<-start

			results <- store.Save(ctx, record)
		}(telemetry)
	}

	close(start)

	wg.Wait()
	close(results)

	successfulWrites := 0

	for err := range results {
		if err != nil {
			t.Errorf("concurrent save failed: %v", err)
			continue
		}

		successfulWrites++
	}

	var persistedCount int
	var uniqueCount int
	var validCount int

	err = pool.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(DISTINCT request_id),
			COUNT(*) FILTER (
				WHERE status_code = 200
				AND outcome = 'success'
				AND prompt_tokens = 33
				AND completion_tokens = 75
				AND total_tokens = 108
				AND usage_available = TRUE
				AND total_duration_us = 10000
				AND upstream_duration_us = 8000
				AND gateway_overhead_us = 2000
			)
		FROM request_logs
		WHERE request_id = ANY($1::varchar[])
	`, requestIDs).Scan(
		&persistedCount,
		&uniqueCount,
		&validCount,
	)

	if err != nil {
		t.Fatal(err)
	}

	if successfulWrites != requestCount {
		t.Errorf("expected %d successful writes, got %d",
			requestCount, successfulWrites)
	}

	if persistedCount != requestCount {
		t.Errorf("expected %d records, got %d",
			requestCount, persistedCount)
	}

	if uniqueCount != requestCount {
		t.Errorf("expected %d unique IDs, got %d",
			requestCount, uniqueCount)
	}

	if validCount != requestCount {
		t.Errorf("expected %d valid records, got %d",
			requestCount, validCount)
	}

	stats := pool.Stat()

	if stats.MaxConns() != 4 ||
		stats.TotalConns() > 4 {
		t.Error("unexpected connection pool configuration")
	}

	t.Logf("Concurrent operations: %d", requestCount)
	t.Logf("Successful writes: %d", successfulWrites)
	t.Logf("Persisted records: %d", persistedCount)
	t.Logf("Unique request IDs: %d", uniqueCount)
	t.Logf("Valid records: %d", validCount)
	t.Logf("Maximum connections: %d", stats.MaxConns())
	t.Logf("Established connections: %d", stats.TotalConns())
	t.Logf("Idle connections: %d", stats.IdleConns())
}
