package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestChatRequest() ChatRequest {
	return ChatRequest{
		Model: "llama3.2",
		Messages: []Message{
			{
				Role:    "user",
				Content: "Hello",
			},
		},
		Stream: false,
	}
}

func TestUpstreamConnectionFailure(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.WriteHeader(http.StatusOK)
		}),
	)

	url := server.URL
	server.Close()

	client := NewUpstreamClient(url)
	client.client.Timeout = 2 * time.Second

	resp, err := client.Chat(
		context.Background(),
		newTestChatRequest(),
	)

	if err == nil {
		t.Fatal("expected connection failure")
	}

	if resp != nil {
		t.Fatal("expected nil response")
	}
}

func TestUpstreamTimeout(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			io.Copy(io.Discard, r.Body)

			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				return
			}
		}),
	)
	defer server.Close()

	client := NewUpstreamClient(server.URL)
	client.client.Timeout = 200 * time.Millisecond

	resp, err := client.Chat(
		context.Background(),
		newTestChatRequest(),
	)

	if err == nil {
		t.Fatal("expected timeout error")
	}

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}

	if resp != nil {
		t.Fatal("expected nil response")
	}
}

func TestUpstreamCancellation(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})

	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			io.Copy(io.Discard, r.Body)
			close(started)

			select {
			case <-r.Context().Done():
				close(cancelled)
			case <-time.After(5 * time.Second):
			}
		}),
	)
	defer server.Close()

	client := NewUpstreamClient(server.URL)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	result := make(chan error, 1)

	go func() {
		_, err := client.Chat(
			ctx,
			newTestChatRequest(),
		)
		result <- err
	}()

	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("upstream request did not start")
	}

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf(
				"expected cancellation, got %v",
				err,
			)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client did not return after cancellation")
	}

	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not observe cancellation")
	}
}

func TestUpstreamOversizedResponse(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			io.WriteString(
				w,
				`{"content":"`+
					strings.Repeat(
						"a",
						maxResponseBodySize,
					)+
					`"}`,
			)
		}),
	)
	defer server.Close()

	client := NewUpstreamClient(server.URL)

	resp, err := client.Chat(
		context.Background(),
		newTestChatRequest(),
	)

	if err == nil {
		t.Fatal("expected oversized response error")
	}

	if resp != nil {
		t.Fatal("expected nil response")
	}

	if !strings.Contains(
		err.Error(),
		"exceeds maximum size",
	) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUpstreamTokenUsage(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    *TokenUsage
	}{
		{
			name: "usage present",
			payload: `{
				"id": "chatcmpl-test",
				"object": "chat.completion",
				"model": "llama3.2",
				"choices": [{
					"index": 0,
					"message": {
						"role": "assistant",
						"content": "Hello"
					},
					"finish_reason": "stop"
				}],
				"usage": {
					"prompt_tokens": 42,
					"completion_tokens": 31,
					"total_tokens": 73
				}
			}`,
			want: &TokenUsage{
				PromptTokens:     42,
				CompletionTokens: 31,
				TotalTokens:      73,
			},
		},
		{
			name:    "usage absent",
			payload: mockResponse,
			want:    nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					w.Header().Set(
						"Content-Type",
						"application/json",
					)

					io.WriteString(w, tt.payload)
				}),
			)
			defer server.Close()

			client := NewUpstreamClient(server.URL)

			resp, err := client.Chat(
				context.Background(),
				newTestChatRequest(),
			)
			if err != nil {
				t.Fatal(err)
			}

			if string(resp.Body) != tt.payload {
				t.Fatal("raw response was modified")
			}

			if tt.want == nil {
				if resp.Usage != nil {
					t.Fatal("expected absent token usage")
				}
				return
			}

			if resp.Usage == nil {
				t.Fatal("expected token usage")
			}

			if *resp.Usage != *tt.want {
				t.Fatalf("expected %+v, got %+v", *tt.want, *resp.Usage)
			}
		})
	}
}
