package proxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func BenchmarkGatewayHandler(b *testing.B) {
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

	previousLogger := slog.Default()

	logger := slog.New(
		slog.NewJSONHandler(io.Discard, nil),
	)

	slog.SetDefault(logger)

	defer slog.SetDefault(previousLogger)

	handler := NewHandler(
		NewUpstreamClient(upstream.URL),
	)

	b.ReportAllocs()

	for b.Loop() {
		request := httptest.NewRequest(
			http.MethodPost,
			"/v1/chat/completions",
			strings.NewReader(validRequest),
		)

		recorder := httptest.NewRecorder()

		handler.HandleChat(recorder, request)

		if recorder.Code != http.StatusOK {
			b.Fatalf(
				"expected HTTP 200, got %d",
				recorder.Code,
			)
		}
	}
}
