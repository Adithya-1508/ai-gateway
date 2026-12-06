package proxy

import (
	"context"
	"log/slog"
	"time"
	"unicode/utf8"
)

const maxLoggedModelLength = 128
const maxTelemetryAttributes = 14

type RequestTiming struct {
	Model            string
	TotalDuration    time.Duration
	UpstreamDuration time.Duration
}

type RequestTelemetry struct {
	RequestID       string
	Model           string
	Timing          RequestTiming
	Usage           *TokenUsage
	Outcome         string
	StatusCode      int
	DeliveryFailure string
}

func (t RequestTiming) GatewayOverhead() time.Duration {
	return t.TotalDuration - t.UpstreamDuration
}

func EffectiveTokensPerSecond(usage *TokenUsage, duration time.Duration) (float64, bool) {
	if usage == nil || duration <= 0 || usage.CompletionTokens < 0 {
		return 0, false
	}
	return float64(usage.CompletionTokens) / duration.Seconds(), true
}

func (t RequestTelemetry) Log(logger *slog.Logger) {
	attributes := make([]slog.Attr, 0, maxTelemetryAttributes)

	attributes = append(
		attributes,
		slog.String("request_id", t.RequestID),
		slog.String("model", t.Model),
		slog.String("outcome", t.Outcome),

		slog.Float64(
			"total_duration_ms",
			float64(t.Timing.TotalDuration)/
				float64(time.Millisecond),
		),

		slog.Float64(
			"upstream_duration_ms",
			float64(t.Timing.UpstreamDuration)/
				float64(time.Millisecond),
		),

		slog.Float64(
			"gateway_overhead_ms",
			float64(t.Timing.GatewayOverhead())/
				float64(time.Millisecond),
		),

		slog.Bool("usage_available", t.Usage != nil),
	)

	if t.StatusCode != 0 {
		attributes = append(
			attributes,
			slog.Int("status_code", t.StatusCode),
		)
	}

	if t.DeliveryFailure != "" {
		attributes = append(
			attributes,
			slog.String(
				"delivery_failure",
				t.DeliveryFailure,
			),
		)
	}

	if t.Usage != nil {
		attributes = append(
			attributes,
			slog.Int(
				"prompt_tokens",
				t.Usage.PromptTokens,
			),
			slog.Int(
				"completion_tokens",
				t.Usage.CompletionTokens,
			),
			slog.Int(
				"total_tokens",
				t.Usage.TotalTokens,
			),
		)
	}

	if tps, available := EffectiveTokensPerSecond(
		t.Usage,
		t.Timing.TotalDuration,
	); available {
		attributes = append(
			attributes,
			slog.Float64(
				"effective_end_to_end_tps",
				tps,
			),
		)
	}

	if tps, available := EffectiveTokensPerSecond(
		t.Usage,
		t.Timing.UpstreamDuration,
	); available {
		attributes = append(
			attributes,
			slog.Float64(
				"effective_upstream_tps",
				tps,
			),
		)
	}

	logger.LogAttrs(
		context.Background(),
		slog.LevelInfo,
		"request_completed",
		attributes...,
	)
}

func SafeModelName(model string) string {
	if len(model) <= maxLoggedModelLength {
		return model
	}

	end := maxLoggedModelLength

	for end > 0 && !utf8.RuneStart(model[end]) {
		end--
	}

	return model[:end] + "..."
}
