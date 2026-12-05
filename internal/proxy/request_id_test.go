package proxy

import (
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewRequestID(t *testing.T) {
	seen := make(map[string]struct{})

	for i := 0; i < 1000; i++ {
		id, err := NewRequestID()
		if err != nil {
			t.Fatal(err)
		}

		if len(id) != 32 {
			t.Fatalf("expected 32 characters, got %d", len(id))
		}

		decoded, err := hex.DecodeString(id)
		if err != nil {
			t.Fatal("request ID is not valid hexadecimal")
		}

		if len(decoded) != 16 {
			t.Fatal("expected 128-bit identifier")
		}

		if _, exists := seen[id]; exists {
			t.Fatalf("duplicate request ID: %s", id)
		}

		seen[id] = struct{}{}
	}
}

func TestRequestIDContext(t *testing.T) {
	parent := context.Background()

	if got := RequestIDFromContext(parent); got != "" {
		t.Fatal("expected missing request ID")
	}

	ctx := WithRequestID(parent, "test-request-123")

	if got := RequestIDFromContext(ctx); got != "test-request-123" {
		t.Fatalf("unexpected request ID: %s", got)
	}

	if got := RequestIDFromContext(parent); got != "" {
		t.Fatal("parent context was modified")
	}
}

func TestRequestIDPropagation(t *testing.T) {
	upstreamIDs := make(chan string, 1)

	upstream := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			upstreamIDs <- r.Header.Get(RequestIDHeader)

			w.Header().Set("Content-Type", "application/json")

			io.WriteString(w, mockResponse)
		}),
	)
	defer upstream.Close()

	handler := NewHandler(NewUpstreamClient(upstream.URL))

	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(validRequest))

	// Ensure client-supplied IDs are not trusted.
	request.Header.Set(RequestIDHeader, "client-supplied-id")

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recorder.Code)
	}

	responseID := recorder.Header().Get(
		RequestIDHeader,
	)

	if responseID == "" {
		t.Fatal("missing response request ID")
	}

	if responseID == "client-supplied-id" {
		t.Fatal("client-supplied ID was reused")
	}

	select {
	case upstreamID := <-upstreamIDs:
		if upstreamID != responseID {
			t.Fatalf("response ID %s differs from upstream ID %s", responseID, upstreamID)
		}
	default:
		t.Fatal("upstream request ID was not captured")
	}

	t.Logf("Propagated request ID: %s", responseID)
}
