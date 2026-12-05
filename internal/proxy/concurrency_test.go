package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGatewayConcurrencyLimit(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})

	var releaseOnce sync.Once
	var upstreamCalls atomic.Int64

	unblock := func() {
		releaseOnce.Do(func() {
			close(release)
		})
	}

	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			upstreamCalls.Add(1)

			select {
			case started <- struct{}{}:
			default:
			}

			select {
			case <-release:
			case <-r.Context().Done():
				return
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			io.WriteString(w, mockResponse)
		}),
	)
	defer upstreamServer.Close()

	handler := NewHandler(
		NewUpstreamClient(upstreamServer.URL),
	)

	gateway := httptest.NewServer(
		http.HandlerFunc(handler.HandleChat),
	)
	defer gateway.Close()
	defer unblock()

	client := &http.Client{
		Timeout: 5 * time.Second,
	}

	type result struct {
		status int
		err    error
	}

	results := make(chan result, 2)

	sendRequest := func() (int, error) {
		resp, err := client.Post(
			gateway.URL+"/v1/chat/completions",
			"application/json",
			strings.NewReader(validRequest),
		)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()

		_, err = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, err
	}

	// Occupy both available slots.
	for i := 0; i < 2; i++ {
		go func() {
			status, err := sendRequest()
			results <- result{
				status: status,
				err:    err,
			}
		}()
	}

	// Wait until both requests reach upstream.
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("requests did not reach upstream")
		}
	}

	// The gateway is now saturated.
	resp, err := client.Post(
		gateway.URL+"/v1/chat/completions",
		"application/json",
		strings.NewReader(validRequest),
	)
	if err != nil {
		t.Fatal(err)
	}

	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()

	if err != nil {
		t.Fatal(err)
	}

	if resp.StatusCode !=
		http.StatusServiceUnavailable {
		t.Fatalf(
			"expected 503, got %d: %s",
			resp.StatusCode,
			body,
		)
	}

	if resp.Header.Get("Retry-After") != "1" {
		t.Fatal("missing or invalid Retry-After")
	}

	if !strings.Contains(
		string(body),
		"gateway concurrency limit reached",
	) {
		t.Fatalf("unexpected response: %s", body)
	}

	if upstreamCalls.Load() != 2 {
		t.Fatal("rejected request reached upstream")
	}

	t.Log("Third request correctly rejected")

	// Allow admitted requests to finish.
	unblock()

	for i := 0; i < 2; i++ {
		select {
		case res := <-results:
			if res.err != nil {
				t.Fatal(res.err)
			}

			if res.status != http.StatusOK {
				t.Fatalf(
					"expected 200, got %d",
					res.status,
				)
			}

		case <-time.After(3 * time.Second):
			t.Fatal("admitted request did not finish")
		}
	}

	// Verify that capacity has recovered.
	status, err := sendRequest()
	if err != nil {
		t.Fatal(err)
	}

	if status != http.StatusOK {
		t.Fatalf(
			"expected recovery status 200, got %d",
			status,
		)
	}

	if upstreamCalls.Load() != 3 {
		t.Fatalf(
			"expected 3 upstream calls, got %d",
			upstreamCalls.Load(),
		)
	}

	t.Log("Gateway capacity successfully recovered")
}

func TestAdmissionRecoveryAfterFailure(t *testing.T) {
	var upstreamCalls atomic.Int64

	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			call := upstreamCalls.Add(1)

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			if call <= 5 {
				// Deliberately return invalid JSON.
				io.WriteString(w, `{"broken":`)
				return
			}

			io.WriteString(w, mockResponse)
		}),
	)
	defer upstreamServer.Close()

	handler := NewHandler(
		NewUpstreamClient(upstreamServer.URL),
	)

	for i := 0; i < 5; i++ {
		request := httptest.NewRequest(
			http.MethodPost,
			"/v1/chat/completions",
			strings.NewReader(validRequest),
		)

		recorder := httptest.NewRecorder()

		handler.HandleChat(recorder, request)

		if recorder.Code != http.StatusBadGateway {
			t.Fatalf(
				"request %d: expected 502, got %d",
				i+1,
				recorder.Code,
			)
		}
	}

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"expected recovery status 200, got %d",
			recorder.Code,
		)
	}

	if upstreamCalls.Load() != 6 {
		t.Fatalf(
			"expected 6 upstream calls, got %d",
			upstreamCalls.Load(),
		)
	}

	t.Log("Capacity recovered after 5 upstream failures")
}

func TestAdmissionRecoveryAfterCancellation(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})

	var upstreamCalls atomic.Int64

	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			call := upstreamCalls.Add(1)

			if call == 1 {
				io.Copy(io.Discard, r.Body)

				close(started)

				select {
				case <-r.Context().Done():
					close(cancelled)
				case <-time.After(5 * time.Second):
				}

				return
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			io.WriteString(w, mockResponse)
		}),
	)
	defer upstreamServer.Close()

	handler := NewHandler(
		NewUpstreamClient(upstreamServer.URL),
	)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	).WithContext(ctx)

	finished := make(chan struct{})

	go func() {
		defer close(finished)

		recorder := httptest.NewRecorder()
		handler.HandleChat(recorder, request)
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not reach upstream")
	}

	cancel()

	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not handle cancellation")
	}

	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not observe cancellation")
	}

	// Verify that both admission slots are available.
	if !handler.admission.TryAcquire() {
		t.Fatal("first admission slot unavailable")
	}
	defer handler.admission.Release()

	if !handler.admission.TryAcquire() {
		t.Fatal("second admission slot unavailable")
	}
	defer handler.admission.Release()

	t.Log("Both admission slots recovered after cancellation")
}
