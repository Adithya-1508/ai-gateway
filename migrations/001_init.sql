CREATE TABLE request_logs (
    id BIGSERIAL PRIMARY KEY,
    model TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    latency_ms INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT valid_status_code
        CHECK (status_code BETWEEN 100 AND 599),

    CONSTRAINT valid_latency
        CHECK (latency_ms >= 0)
);