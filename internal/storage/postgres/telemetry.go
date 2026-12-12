package postgres

import (
	"context"
	"errors"

	"ai-gateway/internal/proxy"

	"github.com/jackc/pgx/v5/pgxpool"
)

type TelemetryStore struct {
	pool *pgxpool.Pool
}

func NewTelemetryStore(pool *pgxpool.Pool) *TelemetryStore {
	return &TelemetryStore{
		pool: pool,
	}
}

// Compile-time interface verification.
var _ proxy.TelemetryStore = (*TelemetryStore)(nil)

const insertTelemetry = `
INSERT INTO request_logs (
	request_id,
	model,
	status_code,
	outcome,
	total_duration_us,
	upstream_duration_us,
	delivery_failure,
	prompt_tokens,
	completion_tokens,
	total_tokens
)
VALUES (
	$1, $2, $3, $4, $5,
	$6, $7, $8, $9, $10
)
`

func (s *TelemetryStore) Save(ctx context.Context, telemetry proxy.RequestTelemetry) error {

	if s.pool == nil {
		return errors.New("database pool is unavailable")
	}

	if telemetry.RequestID == "" || telemetry.Outcome == "" {
		return errors.New("missing required telemetry fields")
	}

	if telemetry.Timing.TotalDuration < 0 || telemetry.Timing.UpstreamDuration < 0 || telemetry.Timing.UpstreamDuration > telemetry.Timing.TotalDuration {
		return errors.New("invalid request timing")
	}

	var statusCode any
	if telemetry.StatusCode != 0 {
		statusCode = telemetry.StatusCode
	}

	var deliveryFailure any
	if telemetry.DeliveryFailure != "" {
		deliveryFailure = telemetry.DeliveryFailure
	}

	var promptTokens any
	var completionTokens any
	var totalTokens any

	if telemetry.Usage != nil {
		promptTokens = int64(telemetry.Usage.PromptTokens)
		completionTokens = int64(telemetry.Usage.CompletionTokens)
		totalTokens = int64(telemetry.Usage.TotalTokens)
	}

	_, err := s.pool.Exec(
		ctx,
		insertTelemetry,
		telemetry.RequestID,
		telemetry.Model,
		statusCode,
		telemetry.Outcome,
		telemetry.Timing.TotalDuration.Microseconds(),
		telemetry.Timing.UpstreamDuration.Microseconds(),
		deliveryFailure,
		promptTokens,
		completionTokens,
		totalTokens,
	)

	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("failed to persist request telemetry")
	}

	return nil
}
