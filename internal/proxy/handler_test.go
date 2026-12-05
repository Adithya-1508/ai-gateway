package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const validRequest = `{
	"model": "llama3.2",
	"messages": [
		{
			"role": "user",
			"content": "Hello"
		}
	],
	"stream": false
}`

const mockResponse = `{
	"id": "chatcmpl-test",
	"object": "chat.completion",
	"model": "llama3.2",
	"choices": [
		{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": "Hello from mock Ollama"
			},
			"finish_reason": "stop"
		}
	]
}`

func TestHandleChatSuccess(t *testing.T) {
	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			if r.Method != http.MethodPost {
				t.Errorf(
					"unexpected method: %s",
					r.Method,
				)
			}

			if r.URL.Path != "/v1/chat/completions" {
				t.Errorf(
					"unexpected path: %s",
					r.URL.Path,
				)
			}

			var received ChatRequest

			if err := json.NewDecoder(
				r.Body,
			).Decode(&received); err != nil {
				t.Errorf("decode failed: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			if received.Model != "llama3.2" {
				t.Errorf(
					"unexpected model: %s",
					received.Model,
				)
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.WriteHeader(http.StatusOK)
			io.WriteString(w, mockResponse)
		}),
	)
	defer upstreamServer.Close()

	upstream := NewUpstreamClient(upstreamServer.URL)
	handler := NewHandler(upstream)

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	)

	req.Header.Set(
		"Content-Type",
		"application/json",
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"status = %d, expected 200; body = %s",
			recorder.Code,
			recorder.Body.String(),
		)
	}

	if recorder.Body.String() != mockResponse {
		t.Errorf(
			"unexpected response: %s",
			recorder.Body.String(),
		)
	}
}

func TestHandleChatInvalidRequests(t *testing.T) {
	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			t.Error("invalid request reached upstream")
			w.WriteHeader(http.StatusInternalServerError)
		}),
	)
	defer upstreamServer.Close()

	handler := NewHandler(
		NewUpstreamClient(upstreamServer.URL),
	)

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{
			"malformed JSON",
			`{"model":`,
			http.StatusBadRequest,
		},
		{
			"null request",
			`null`,
			http.StatusBadRequest,
		},
		{
			"empty body",
			``,
			http.StatusBadRequest,
		},
		{
			"wrong field type",
			`{"model":123}`,
			http.StatusBadRequest,
		},
		{
			"multiple JSON objects",
			validRequest + `{}`,
			http.StatusBadRequest,
		},
		{
			"unknown field",
			`{"unknown":true}`,
			http.StatusBadRequest,
		},
		{
			"oversized request",
			`{"model":"` +
				strings.Repeat("a", maxRequestBodySize) +
				`"}`,
			http.StatusRequestEntityTooLarge,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(tt.body),
			)

			recorder := httptest.NewRecorder()

			handler.HandleChat(recorder, req)

			if recorder.Code != tt.wantStatus {
				t.Errorf(
					"status = %d, expected %d",
					recorder.Code,
					tt.wantStatus,
				)
			}
		})
	}
}

func TestHandleChatMalformedUpstream(t *testing.T) {
	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.WriteHeader(http.StatusOK)
			io.WriteString(w, `{"broken":`)
		}),
	)
	defer upstreamServer.Close()

	handler := NewHandler(
		NewUpstreamClient(upstreamServer.URL),
	)

	req := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, req)

	if recorder.Code != http.StatusBadGateway {
		t.Errorf(
			"status = %d, expected 502",
			recorder.Code,
		)
	}
}

func TestHandleChatUpstreamErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		wantStatus int
		body       string
	}{
		{
			name:       "model not found",
			status:     http.StatusNotFound,
			wantStatus: http.StatusNotFound,
			body:       `{"error":"model not found"}`,
		},
		{
			name:       "rate limited",
			status:     http.StatusTooManyRequests,
			wantStatus: http.StatusTooManyRequests,
			body:       `{"error":"rate limited"}`,
		},
		{
			name:       "provider unavailable",
			status:     http.StatusServiceUnavailable,
			wantStatus: http.StatusServiceUnavailable,
			body:       `{"error":"unavailable"}`,
		},
		{
			name:       "unexpected redirect",
			status:     http.StatusTemporaryRedirect,
			wantStatus: http.StatusBadGateway,
			body:       "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					if r.URL.Path != "/v1/chat/completions" {
						t.Error("unexpected redirected request")
					}

					if tt.status == http.StatusTemporaryRedirect {
						w.Header().Set("Location", "/unexpected")
					}

					w.Header().Set("Content-Type", "application/json")

					w.WriteHeader(tt.status)
					io.WriteString(w, tt.body)
				}),
			)
			defer server.Close()

			handler := NewHandler(NewUpstreamClient(server.URL))

			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(validRequest))

			recorder := httptest.NewRecorder()
			handler.HandleChat(recorder, req)

			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, expected %d", recorder.Code, tt.wantStatus)
			}

			if tt.status == tt.wantStatus &&
				recorder.Body.String() != tt.body {
				t.Error("upstream body was not preserved")
			}
		})
	}
}

func TestHandleChatUpstreamTimeout(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)

			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}),
	)
	defer server.Close()

	upstream := NewUpstreamClient(server.URL)
	upstream.client.Timeout = 200 * time.Millisecond

	handler := NewHandler(upstream)

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(validRequest))

	recorder := httptest.NewRecorder()
	handler.HandleChat(recorder, req)

	if recorder.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, expected 504", recorder.Code)
	}
}

func TestHandleChatInvalidResponseSchema(t *testing.T) {
	tests := []string{
		`null`,
		`42`,
		`[]`,
		`{}`,
		`{"unexpected":"response"}`,
		`{"choices":[]}`,
		`{"choices":[{}]}`,
	}

	for _, body := range tests {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(
				http.HandlerFunc(func(
					w http.ResponseWriter,
					r *http.Request,
				) {
					w.Header().Set(
						"Content-Type",
						"application/json",
					)
					io.WriteString(w, body)
				}),
			)
			defer server.Close()

			handler := NewHandler(
				NewUpstreamClient(server.URL),
			)

			req := httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				strings.NewReader(validRequest))

			recorder := httptest.NewRecorder()
			handler.HandleChat(recorder, req)

			if recorder.Code != http.StatusBadGateway {
				t.Errorf("status = %d, expected 502", recorder.Code)
			}
		})
	}
}
