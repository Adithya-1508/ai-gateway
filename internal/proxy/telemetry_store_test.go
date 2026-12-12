package proxy

import (
	"context"
	"testing"
	"time"
)

func TestNoopTelemetryStore_Save(t *testing.T) {
	store := NoopTelemetryStore{}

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

	err := store.Save(context.Background(), telemetry)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}
