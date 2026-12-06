package proxy

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func BenchmarkRequestTelemetryLog(b *testing.B) {
	logger := slog.New(
		slog.NewJSONHandler(io.Discard, nil),
	)

	telemetry := RequestTelemetry{
		RequestID:  "0123456789abcdef0123456789abcdef",
		Model:      "llama3.2",
		Outcome:    "success",
		StatusCode: 200,

		Timing: RequestTiming{
			TotalDuration:    150 * time.Millisecond,
			UpstreamDuration: 140 * time.Millisecond,
		},

		Usage: &TokenUsage{
			PromptTokens:     33,
			CompletionTokens: 75,
			TotalTokens:      108,
		},
	}

	b.ReportAllocs()

	for b.Loop() {
		telemetry.Log(logger)
	}
}
