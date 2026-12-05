package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const telemetryMockResponse = `{
	"id": "chatcmpl-telemetry",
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
}`

func captureTelemetryLogs(t *testing.T) *bytes.Buffer {
	t.Helper()

	buffer := &bytes.Buffer{}

	previousLogger := slog.Default()

	logger := slog.New(
		slog.NewJSONHandler(buffer, nil),
	)

	slog.SetDefault(logger)

	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	return buffer
}

func readCompletionEvent(
	t *testing.T,
	buffer *bytes.Buffer,
) map[string]any {
	t.Helper()

	decoder := json.NewDecoder(
		bytes.NewReader(buffer.Bytes()),
	)

	var completion map[string]any
	count := 0

	for {
		var event map[string]any

		err := decoder.Decode(&event)

		if err == io.EOF {
			break
		}

		if err != nil {
			t.Fatalf(
				"invalid structured log: %v",
				err,
			)
		}

		if event["msg"] == "request_completed" {
			completion = event
			count++
		}
	}

	if count != 1 {
		t.Fatalf(
			"expected exactly one completion event, got %d",
			count,
		)
	}

	return completion
}

func TestRequestTelemetryIntegration(t *testing.T) {
	tests := []struct {
		name           string
		request        string
		upstreamStatus int
		upstreamBody   string
		wantStatus     int
		wantOutcome    string
		wantUsage      bool
		wantCalls      int
	}{
		{
			name:           "successful inference",
			request:        validRequest,
			upstreamStatus: http.StatusOK,
			upstreamBody:   telemetryMockResponse,
			wantStatus:     http.StatusOK,
			wantOutcome:    "success",
			wantUsage:      true,
			wantCalls:      1,
		},
		{
			name:           "success without usage",
			request:        validRequest,
			upstreamStatus: http.StatusOK,
			upstreamBody:   mockResponse,
			wantStatus:     http.StatusOK,
			wantOutcome:    "success",
			wantCalls:      1,
		},
		{
			name:        "malformed JSON",
			request:     `{"model":`,
			wantStatus:  http.StatusBadRequest,
			wantOutcome: "invalid_request",
		},
		{
			name:        "invalid request fields",
			request:     `{}`,
			wantStatus:  http.StatusBadRequest,
			wantOutcome: "validation_failed",
		},
		{
			name:        "null request",
			request:     `null`,
			wantStatus:  http.StatusBadRequest,
			wantOutcome: "invalid_request",
		},
		{
			name:           "invalid upstream response",
			request:        validRequest,
			upstreamStatus: http.StatusOK,
			upstreamBody:   `{"invalid": true}`,
			wantStatus:     http.StatusBadGateway,
			wantOutcome:    "upstream_failure",
			wantCalls:      1,
		},
		{
			name:           "upstream rate limit",
			request:        validRequest,
			upstreamStatus: http.StatusTooManyRequests,
			upstreamBody:   `{"error":"rate limited"}`,
			wantStatus:     http.StatusTooManyRequests,
			wantOutcome:    "upstream_http_error",
			wantCalls:      1,
		},
		{
			name:           "unexpected redirect",
			request:        validRequest,
			upstreamStatus: http.StatusTemporaryRedirect,
			upstreamBody:   `{"error":"redirect"}`,
			wantStatus:     http.StatusBadGateway,
			wantOutcome:    "upstream_redirect",
			wantCalls:      1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buffer := captureTelemetryLogs(t)

			calls := make(chan struct{}, 10)

			upstream := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					calls <- struct{}{}

					w.Header().Set(
						"Content-Type",
						"application/json",
					)

					w.WriteHeader(tt.upstreamStatus)
					io.WriteString(w, tt.upstreamBody)
				}),
			)
			defer upstream.Close()

			handler := NewHandler(
				NewUpstreamClient(upstream.URL),
			)

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(tt.request),
			)

			recorder := httptest.NewRecorder()

			handler.HandleChat(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Fatalf(
					"expected HTTP %d, got %d",
					tt.wantStatus,
					recorder.Code,
				)
			}

			if len(calls) != tt.wantCalls {
				t.Fatalf(
					"expected %d upstream calls, got %d",
					tt.wantCalls,
					len(calls),
				)
			}

			event := readCompletionEvent(t, buffer)

			if event["outcome"] != tt.wantOutcome {
				t.Fatalf(
					"expected outcome %s, got %v",
					tt.wantOutcome,
					event["outcome"],
				)
			}

			if event["status_code"] != float64(tt.wantStatus) {
				t.Fatalf(
					"incorrect telemetry status: %v",
					event["status_code"],
				)
			}

			responseID := recorder.Header().Get(
				RequestIDHeader,
			)

			if responseID == "" {
				t.Fatal("missing response request ID")
			}

			if event["request_id"] != responseID {
				t.Fatal("request ID correlation failed")
			}

			if event["usage_available"] != tt.wantUsage {
				t.Fatal("incorrect usage availability")
			}

			assertTelemetryTiming(t, event)

			if tt.wantUsage {
				assertTelemetryUsage(t, event)
			} else {
				assertMissingTelemetryUsage(t, event)
			}

			if tt.wantCalls == 0 {
				if event["upstream_duration_ms"] != float64(0) {
					t.Fatal(
						"rejected request recorded upstream duration",
					)
				}
			}
		})
	}
}

func assertTelemetryTiming(
	t *testing.T,
	event map[string]any,
) {
	t.Helper()

	total, totalOK :=
		event["total_duration_ms"].(float64)

	upstream, upstreamOK :=
		event["upstream_duration_ms"].(float64)

	overhead, overheadOK :=
		event["gateway_overhead_ms"].(float64)

	if !totalOK || !upstreamOK || !overheadOK {
		t.Fatal("missing or invalid duration fields")
	}

	for _, value := range []float64{
		total, upstream, overhead,
	} {
		if math.IsNaN(value) ||
			math.IsInf(value, 0) ||
			value < 0 {
			t.Fatal("invalid duration measurement")
		}
	}

	if upstream > total {
		t.Fatal("upstream duration exceeds total duration")
	}

	if math.Abs(total-upstream-overhead) > 1e-6 {
		t.Fatal("duration accounting is inconsistent")
	}
}

func assertTelemetryUsage(
	t *testing.T,
	event map[string]any,
) {
	t.Helper()

	expected := map[string]float64{
		"prompt_tokens":     33,
		"completion_tokens": 75,
		"total_tokens":      108,
	}

	for key, want := range expected {
		if event[key] != want {
			t.Fatalf(
				"%s: expected %v, got %v",
				key,
				want,
				event[key],
			)
		}
	}

	metrics := []struct {
		tpsField      string
		durationField string
	}{
		{
			"effective_end_to_end_tps",
			"total_duration_ms",
		},
		{
			"effective_upstream_tps",
			"upstream_duration_ms",
		},
	}

	for _, metric := range metrics {
		duration := event[metric.durationField].(float64)

		value, exists := event[metric.tpsField]

		if duration == 0 {
			if exists {
				t.Fatal("TPS reported for zero duration")
			}
			continue
		}

		got, ok := value.(float64)

		if !ok {
			t.Fatalf(
				"missing throughput: %s",
				metric.tpsField,
			)
		}

		want := 75.0 / (duration / 1000)

		if math.IsNaN(got) ||
			math.IsInf(got, 0) ||
			math.Abs(got-want) >
				1e-9*math.Max(1, math.Abs(want)) {
			t.Fatalf(
				"expected TPS %v, got %v",
				want,
				got,
			)
		}
	}
}

func assertMissingTelemetryUsage(
	t *testing.T,
	event map[string]any,
) {
	t.Helper()

	fields := []string{
		"prompt_tokens",
		"completion_tokens",
		"total_tokens",
		"effective_end_to_end_tps",
		"effective_upstream_tps",
	}

	for _, field := range fields {
		if _, exists := event[field]; exists {
			t.Fatalf(
				"unexpected unavailable field: %s",
				field,
			)
		}
	}
}

func TestTelemetryAdmissionRejected(t *testing.T) {
	buffer := captureTelemetryLogs(t)

	handler, err := NewHandlerWithCapacity(
		NewUpstreamClient("http://127.0.0.1:1"),
		1,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Occupy the only available admission slot.
	if !handler.admission.TryAcquire() {
		t.Fatal("failed to acquire admission slot")
	}
	defer handler.admission.Release()

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf(
			"expected HTTP 503, got %d",
			recorder.Code,
		)
	}

	if recorder.Header().Get("Retry-After") != "1" {
		t.Fatal("missing Retry-After header")
	}

	event := readCompletionEvent(t, buffer)

	if event["outcome"] != "capacity_exhausted" {
		t.Fatalf(
			"unexpected outcome: %v",
			event["outcome"],
		)
	}

	if event["status_code"] != float64(503) {
		t.Fatal("incorrect telemetry status")
	}

	requestID := recorder.Header().Get(RequestIDHeader)

	if requestID == "" || event["request_id"] != requestID {
		t.Fatal("request ID correlation failed")
	}

	if event["upstream_duration_ms"] != float64(0) {
		t.Fatal("rejected request reached upstream")
	}

	if event["usage_available"] != false {
		t.Fatal("unexpected token usage")
	}

	assertTelemetryTiming(t, event)
	assertMissingTelemetryUsage(t, event)
}

func TestTelemetryOversizedRequest(t *testing.T) {
	buffer := captureTelemetryLogs(t)

	handler := NewHandler(
		NewUpstreamClient("http://127.0.0.1:1"),
	)

	body := `{"model":"` +
		strings.Repeat("a", maxRequestBodySize) +
		`"}`

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(body),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf(
			"expected HTTP 413, got %d",
			recorder.Code,
		)
	}

	event := readCompletionEvent(t, buffer)

	if event["outcome"] != "request_too_large" {
		t.Fatalf(
			"unexpected outcome: %v",
			event["outcome"],
		)
	}

	if event["status_code"] != float64(413) {
		t.Fatal("incorrect telemetry status")
	}

	if event["upstream_duration_ms"] != float64(0) {
		t.Fatal("oversized request reached upstream")
	}

	if event["usage_available"] != false {
		t.Fatal("unexpected token usage")
	}

	requestID := recorder.Header().Get(RequestIDHeader)

	if requestID == "" || event["request_id"] != requestID {
		t.Fatal("request ID correlation failed")
	}

	assertTelemetryTiming(t, event)
	assertMissingTelemetryUsage(t, event)
}

func TestTelemetryUpstreamTimeout(t *testing.T) {
	buffer := captureTelemetryLogs(t)

	upstream := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}),
	)
	defer upstream.Close()

	client := NewUpstreamClient(upstream.URL)

	// Override the timeout only for this test.
	client.client.Timeout = 100 * time.Millisecond

	handler := NewHandler(client)

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusGatewayTimeout {
		t.Fatalf(
			"expected HTTP 504, got %d",
			recorder.Code,
		)
	}

	event := readCompletionEvent(t, buffer)

	if event["outcome"] != "upstream_timeout" {
		t.Fatalf(
			"unexpected outcome: %v",
			event["outcome"],
		)
	}

	if event["status_code"] != float64(504) {
		t.Fatal("incorrect telemetry status")
	}

	if event["usage_available"] != false {
		t.Fatal("unexpected token usage")
	}

	assertTelemetryTiming(t, event)
	assertMissingTelemetryUsage(t, event)
}

func TestTelemetryCancelledRequest(t *testing.T) {
	buffer := captureTelemetryLogs(t)

	handler := NewHandler(
		NewUpstreamClient("http://127.0.0.1:1"),
	)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	).WithContext(ctx)

	// Cancel before upstream execution.
	cancel()

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	event := readCompletionEvent(t, buffer)

	if event["outcome"] != "cancelled" {
		t.Fatalf(
			"unexpected outcome: %v",
			event["outcome"],
		)
	}

	if _, exists := event["status_code"]; exists {
		t.Fatal("fabricated status for cancelled request")
	}

	if event["usage_available"] != false {
		t.Fatal("unexpected token usage")
	}

	assertTelemetryTiming(t, event)
	assertMissingTelemetryUsage(t, event)
}

func TestTelemetryConcurrentRequests(t *testing.T) {
	buffer := captureTelemetryLogs(t)

	upstream := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			io.WriteString(w, telemetryMockResponse)
		}),
	)
	defer upstream.Close()

	const requestCount = 20

	handler, err := NewHandlerWithCapacity(
		NewUpstreamClient(upstream.URL),
		requestCount,
	)
	if err != nil {
		t.Fatal(err)
	}

	recorders := make(
		[]*httptest.ResponseRecorder,
		requestCount,
	)

	var wg sync.WaitGroup

	start := make(chan struct{})

	for i := 0; i < requestCount; i++ {
		recorders[i] = httptest.NewRecorder()

		wg.Add(1)

		go func(index int) {
			defer wg.Done()

			<-start

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(validRequest),
			)

			handler.HandleChat(
				recorders[index],
				request,
			)
		}(i)
	}

	close(start)
	wg.Wait()

	expectedIDs := make(map[string]bool)

	for _, recorder := range recorders {
		if recorder.Code != http.StatusOK {
			t.Fatalf(
				"expected HTTP 200, got %d",
				recorder.Code,
			)
		}

		id := recorder.Header().Get(RequestIDHeader)

		if id == "" {
			t.Fatal("missing request ID")
		}

		if expectedIDs[id] {
			t.Fatal("duplicate response request ID")
		}

		expectedIDs[id] = true
	}

	decoder := json.NewDecoder(
		bytes.NewReader(buffer.Bytes()),
	)

	seen := make(map[string]bool)

	for {
		var event map[string]any

		err := decoder.Decode(&event)

		if err == io.EOF {
			break
		}

		if err != nil {
			t.Fatalf("invalid JSON event: %v", err)
		}

		if event["msg"] != "request_completed" {
			continue
		}

		id, ok := event["request_id"].(string)

		if !ok || !expectedIDs[id] {
			t.Fatal("unexpected request ID")
		}

		if seen[id] {
			t.Fatal("duplicate completion event")
		}

		seen[id] = true

		if event["outcome"] != "success" {
			t.Fatal("unexpected request outcome")
		}

		if event["status_code"] != float64(200) {
			t.Fatal("incorrect status code")
		}

		if event["usage_available"] != true {
			t.Fatal("missing usage")
		}

		assertTelemetryTiming(t, event)
		assertTelemetryUsage(t, event)
	}

	if len(seen) != requestCount {
		t.Fatalf(
			"expected %d completion events, got %d",
			requestCount,
			len(seen),
		)
	}

	t.Logf(
		"Verified %d independent completion events",
		len(seen),
	)
}

type timeoutRequestBody struct{}

func (timeoutRequestBody) Read(
	p []byte,
) (int, error) {
	return 0, os.ErrDeadlineExceeded
}

func (timeoutRequestBody) Close() error {
	return nil
}

func TestTelemetryRequestReadTimeout(t *testing.T) {
	buffer := captureTelemetryLogs(t)

	handler := NewHandler(
		NewUpstreamClient("http://127.0.0.1:1"),
	)

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		nil,
	)

	request.Body = timeoutRequestBody{}

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusRequestTimeout {
		t.Fatalf(
			"expected HTTP 408, got %d",
			recorder.Code,
		)
	}

	event := readCompletionEvent(t, buffer)

	if event["outcome"] != "request_read_timeout" {
		t.Fatalf(
			"unexpected outcome: %v",
			event["outcome"],
		)
	}

	if event["status_code"] != float64(408) {
		t.Fatal("incorrect telemetry status")
	}

	if event["upstream_duration_ms"] != float64(0) {
		t.Fatal("timed-out request recorded upstream duration")
	}

	if event["usage_available"] != false {
		t.Fatal("unexpected token usage")
	}

	id := recorder.Header().Get(RequestIDHeader)

	if id == "" || event["request_id"] != id {
		t.Fatal("request ID correlation failed")
	}

	assertTelemetryTiming(t, event)
	assertMissingTelemetryUsage(t, event)
}

type failingTelemetryWriter struct {
	*httptest.ResponseRecorder
}

func (w *failingTelemetryWriter) Write(
	p []byte,
) (int, error) {
	return 0, io.ErrClosedPipe
}

func TestTelemetryErrorResponseWriteFailure(t *testing.T) {
	buffer := captureTelemetryLogs(t)

	handler := NewHandler(
		NewUpstreamClient("http://127.0.0.1:1"),
	)

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{}`),
	)

	writer := &failingTelemetryWriter{
		ResponseRecorder: httptest.NewRecorder(),
	}

	handler.HandleChat(writer, request)

	event := readCompletionEvent(t, buffer)

	if event["outcome"] != "validation_failed" {
		t.Fatalf(
			"unexpected outcome: %v",
			event["outcome"],
		)
	}

	if event["delivery_failure"] != "response_write_failure" {
		t.Fatalf(
			"unexpected delivery failure: %v",
			event["delivery_failure"],
		)
	}

	if event["status_code"] != float64(400) {
		t.Fatal("incorrect committed response status")
	}

	id := writer.Header().Get(RequestIDHeader)

	if id == "" || event["request_id"] != id {
		t.Fatal("request ID correlation failed")
	}

	assertTelemetryTiming(t, event)
	assertMissingTelemetryUsage(t, event)
}

type failingDeadlineWriter struct {
	*httptest.ResponseRecorder
}

func (w *failingDeadlineWriter) SetWriteDeadline(
	deadline time.Time,
) error {
	return io.ErrClosedPipe
}

func TestTelemetryDeadlineFailure(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantOutcome string
	}{
		{
			name:        "validation failure",
			body:        `{}`,
			wantOutcome: "validation_failed",
		},
		{
			name:        "malformed JSON",
			body:        `{"model":`,
			wantOutcome: "invalid_request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buffer := captureTelemetryLogs(t)

			handler := NewHandler(
				NewUpstreamClient("http://127.0.0.1:1"),
			)

			request := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(tt.body),
			)

			writer := &failingDeadlineWriter{
				ResponseRecorder: httptest.NewRecorder(),
			}

			func() {
				defer func() {
					if recovered := recover(); recovered != http.ErrAbortHandler {
						t.Fatalf(
							"expected handler abort, got %v",
							recovered,
						)
					}
				}()

				handler.HandleChat(writer, request)
			}()

			event := readCompletionEvent(t, buffer)

			if event["outcome"] != tt.wantOutcome {
				t.Fatalf(
					"expected outcome %s, got %v",
					tt.wantOutcome,
					event["outcome"],
				)
			}

			if event["delivery_failure"] != "deadline_failure" {
				t.Fatalf(
					"unexpected delivery failure: %v",
					event["delivery_failure"],
				)
			}

			if _, exists := event["status_code"]; exists {
				t.Fatal("unexpected committed response status")
			}

			id := writer.Header().Get(RequestIDHeader)

			if id == "" || event["request_id"] != id {
				t.Fatal("request ID correlation failed")
			}

			if event["usage_available"] != false {
				t.Fatal("unexpected token usage")
			}

			assertTelemetryTiming(t, event)
			assertMissingTelemetryUsage(t, event)

			// Verify admission capacity is recovered
			// even when the handler aborts.
			for i := 0; i < 2; i++ {
				if !handler.admission.TryAcquire() {
					t.Fatal("admission capacity was not recovered")
				}
			}

			handler.admission.Release()
			handler.admission.Release()
		})
	}
}
