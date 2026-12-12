package proxy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingTelemetryStore struct {
	mu         sync.Mutex
	records    []RequestTelemetry
	contextErr error
}

func (s *recordingTelemetryStore) Save(
	ctx context.Context,
	telemetry RequestTelemetry,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.contextErr = ctx.Err()

	if s.contextErr != nil {
		return s.contextErr
	}

	s.records = append(s.records, telemetry)

	return nil
}

func TestNewHandlerWithStore(t *testing.T) {
	store := &recordingTelemetryStore{}

	upstream := NewUpstreamClient("http://127.0.0.1:11435")

	handler, err := NewHandlerWithStore(upstream, 2, store)
	if err != nil {
		t.Fatalf("handler initialization failed: %v", err)
	}

	if handler.store != store {
		t.Fatal("telemetry store was not injected")
	}
}

func TestNewHandlerWithStore_NilStore(t *testing.T) {
	upstream := NewUpstreamClient("http://127.0.0.1:11435")

	handler, err := NewHandlerWithStore(upstream, 2, nil)

	if err == nil {
		t.Fatal("expected nil store to be rejected")
	}

	if handler != nil {
		t.Fatal("expected nil handler")
	}
}

type failingTelemetryStore struct{}

func (failingTelemetryStore) Save(
	_ context.Context,
	_ RequestTelemetry,
) error {
	return errors.New("simulated database failure")
}

type blockingTelemetryStore struct{}

func (blockingTelemetryStore) Save(
	ctx context.Context,
	_ RequestTelemetry,
) error {
	<-ctx.Done()

	return ctx.Err()
}

func TestPersistTelemetry_Timeout(t *testing.T) {
	upstream := NewUpstreamClient(
		"http://127.0.0.1:11435",
	)

	handler, err := NewHandlerWithStore(
		upstream,
		2,
		blockingTelemetryStore{},
	)
	if err != nil {
		t.Fatal(err)
	}

	telemetry := RequestTelemetry{
		RequestID: "0123456789abcdef0123456789abcdef",
		Outcome:   "success",
	}

	start := time.Now()

	handler.persistTelemetry(
		context.Background(),
		telemetry,
	)

	elapsed := time.Since(start)

	if elapsed < telemetryPersistenceTimeout {
		t.Fatalf(
			"persistence returned prematurely: %v",
			elapsed,
		)
	}

	if elapsed > 2*time.Second {
		t.Fatalf(
			"persistence exceeded acceptable test duration: %v",
			elapsed,
		)
	}

	t.Logf("Persistence returned after %v", elapsed)
}

func TestPersistTelemetry_CancelledRequest(t *testing.T) {
	store := &recordingTelemetryStore{}

	handler, err := NewHandlerWithStore(
		NewUpstreamClient("http://127.0.0.1:11435"),
		2,
		store,
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	handler.persistTelemetry(
		ctx,
		RequestTelemetry{
			RequestID: "0123456789abcdef0123456789abcdef",
			Outcome:   "cancelled",
		},
	)

	if store.contextErr != nil {
		t.Fatalf(
			"persistence context unexpectedly cancelled: %v",
			store.contextErr,
		)
	}

	if len(store.records) != 1 {
		t.Fatal("expected one telemetry record")
	}

	if store.records[0].Outcome != "cancelled" {
		t.Fatal("incorrect persisted outcome")
	}
}

func newPersistenceTestUpstream() *httptest.Server {
	return httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.Write([]byte(`{
				"id": "chatcmpl-test",
				"object": "chat.completion",
				"model": "llama3.2",
				"choices": [{
					"index": 0,
					"message": {
						"role": "assistant",
						"content": "Test response"
					},
					"finish_reason": "stop"
				}],
				"usage": {
					"prompt_tokens": 33,
					"completion_tokens": 75,
					"total_tokens": 108
				}
			}`))
		}),
	)
}

func TestHandler_PersistenceFailure(t *testing.T) {
	upstream := newPersistenceTestUpstream()
	defer upstream.Close()

	handler, err := NewHandlerWithStore(
		NewUpstreamClient(upstream.URL),
		2,
		failingTelemetryStore{},
	)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
			"model": "llama3.2",
			"messages": [{
				"role": "user",
				"content": "Hello"
			}],
			"stream": false
		}`),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"expected HTTP 200, got %d",
			recorder.Code,
		)
	}

	if !strings.Contains(
		recorder.Body.String(),
		"Test response",
	) {
		t.Fatal("inference response was not preserved")
	}

	if recorder.Header().Get(RequestIDHeader) == "" {
		t.Fatal("missing request ID")
	}
}

func TestHandler_PersistsTelemetry(t *testing.T) {
	upstream := newPersistenceTestUpstream()
	defer upstream.Close()

	store := &recordingTelemetryStore{}

	handler, err := NewHandlerWithStore(
		NewUpstreamClient(upstream.URL),
		2,
		store,
	)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
			"model": "llama3.2",
			"messages": [{
				"role": "user",
				"content": "Hello"
			}],
			"stream": false
		}`),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", recorder.Code)
	}

	if len(store.records) != 1 {
		t.Fatalf(
			"expected one record, got %d",
			len(store.records),
		)
	}

	record := store.records[0]

	if record.RequestID == "" ||
		record.RequestID != recorder.Header().Get(RequestIDHeader) {
		t.Fatal("request ID mismatch")
	}

	if record.StatusCode != 200 ||
		record.Outcome != "success" ||
		record.Model != "llama3.2" {
		t.Fatal("incorrect request metadata")
	}

	if record.Usage == nil ||
		record.Usage.PromptTokens != 33 ||
		record.Usage.CompletionTokens != 75 ||
		record.Usage.TotalTokens != 108 {
		t.Fatal("incorrect token usage")
	}

	if record.Timing.TotalDuration <
		record.Timing.UpstreamDuration {
		t.Fatal("invalid request timing")
	}

	if record.DeliveryFailure != "" {
		t.Fatal("unexpected delivery failure")
	}
}

func TestHandler_ConcurrentPersistence(t *testing.T) {
	const requestCount = 20

	upstream := newPersistenceTestUpstream()
	defer upstream.Close()

	store := &recordingTelemetryStore{}

	handler, err := NewHandlerWithStore(
		NewUpstreamClient(upstream.URL),
		requestCount,
		store,
	)
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		statusCode int
		requestID  string
	}

	results := make(chan result, requestCount)
	start := make(chan struct{})

	var wg sync.WaitGroup

	for i := 0; i < requestCount; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(`{
					"model": "llama3.2",
					"messages": [{
						"role": "user",
						"content": "Hello"
					}],
					"stream": false
				}`),
			)

			recorder := httptest.NewRecorder()

			handler.HandleChat(recorder, request)

			results <- result{
				statusCode: recorder.Code,
				requestID: recorder.Header().Get(
					RequestIDHeader,
				),
			}
		}()
	}

	close(start)

	wg.Wait()
	close(results)

	responseIDs := make(map[string]bool)

	for response := range results {
		if response.statusCode != http.StatusOK {
			t.Errorf(
				"unexpected HTTP status: %d",
				response.statusCode,
			)
		}

		if response.requestID == "" {
			t.Error("missing request ID")
		}

		if responseIDs[response.requestID] {
			t.Errorf(
				"duplicate response request ID: %s",
				response.requestID,
			)
		}

		responseIDs[response.requestID] = true
	}

	if len(store.records) != requestCount {
		t.Fatalf(
			"expected %d records, got %d",
			requestCount,
			len(store.records),
		)
	}

	persistedIDs := make(map[string]bool)

	for _, record := range store.records {
		if persistedIDs[record.RequestID] {
			t.Errorf(
				"duplicate persisted ID: %s",
				record.RequestID,
			)
		}

		persistedIDs[record.RequestID] = true

		if !responseIDs[record.RequestID] {
			t.Error("persisted request ID has no matching response")
		}

		if record.Outcome != "success" ||
			record.StatusCode != http.StatusOK {
			t.Error("incorrect persisted outcome")
		}

		if record.Usage == nil ||
			record.Usage.TotalTokens != 108 {
			t.Error("incorrect token usage")
		}
	}

	for requestID := range responseIDs {
		if !persistedIDs[requestID] {
			t.Errorf(
				"missing telemetry for request: %s",
				requestID,
			)
		}
	}

	t.Logf("Concurrent requests: %d", requestCount)
	t.Logf("Unique response IDs: %d", len(responseIDs))
	t.Logf("Persisted records: %d", len(store.records))
	t.Logf("Unique persisted IDs: %d", len(persistedIDs))
}
