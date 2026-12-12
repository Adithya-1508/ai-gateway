package proxy

import "context"

// TelemetryStore persists complete gateway request telemetry
type TelemetryStore interface {
	Save(ctx context.Context, telemetry RequestTelemetry) error
}

// NoopTelemetryStore discards telemetry when persistence is disabled.
type NoopTelemetryStore struct{}

func (NoopTelemetryStore) Save(_ context.Context, _ RequestTelemetry) error {
	return nil
}

// Verify interface compliance at compile time.
var _ TelemetryStore = NoopTelemetryStore{}
