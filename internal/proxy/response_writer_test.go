package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStatusResponseWriter(t *testing.T) {
	tests := []struct {
		name   string
		action func(*statusResponseWriter)
		want   int
	}{
		{
			name: "explicit success",
			action: func(w *statusResponseWriter) {
				w.WriteHeader(http.StatusOK)
			},
			want: http.StatusOK,
		},
		{
			name: "explicit client error",
			action: func(w *statusResponseWriter) {
				w.WriteHeader(http.StatusBadRequest)
			},
			want: http.StatusBadRequest,
		},
		{
			name: "implicit success",
			action: func(w *statusResponseWriter) {
				w.Write([]byte("hello"))
			},
			want: http.StatusOK,
		},
		{
			name: "first final status wins",
			action: func(w *statusResponseWriter) {
				w.WriteHeader(http.StatusBadRequest)
				w.WriteHeader(http.StatusOK)
			},
			want: http.StatusBadRequest,
		},
		{
			name: "no response written",
			action: func(w *statusResponseWriter) {
			},
			want: 0,
		},
		{
			name: "write preserves explicit status",
			action: func(w *statusResponseWriter) {
				w.WriteHeader(
					http.StatusServiceUnavailable,
				)
				w.Write([]byte("unavailable"))
			},
			want: http.StatusServiceUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			writer := newStatusResponseWriter(recorder)

			tt.action(writer)

			if got := writer.StatusCode(); got != tt.want {
				t.Fatalf("expected status %d, got %d", tt.want, got)
			}

			if tt.want != 0 && recorder.Code != tt.want {
				t.Fatalf("underlying status: expected %d, got %d", tt.want, recorder.Code)
			}
		})
	}
}

func TestStatusResponseWriterUnwrap(t *testing.T) {
	recorder := httptest.NewRecorder()
	writer := newStatusResponseWriter(recorder)

	if writer.Unwrap() != recorder {
		t.Fatal("unwrap did not return original writer")
	}
}
