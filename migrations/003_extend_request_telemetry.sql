
ALTER TABLE request_logs
    ALTER COLUMN status_code DROP NOT NULL,
    ALTER COLUMN latency_ms TYPE BIGINT;

ALTER TABLE request_logs
    RENAME COLUMN latency_ms TO total_duration_us;

-- Convert existing millisecond measurements to microseconds.
UPDATE request_logs
SET total_duration_us = total_duration_us * 1000;

ALTER TABLE request_logs
    RENAME CONSTRAINT valid_latency TO valid_total_duration;

ALTER TABLE request_logs
    ADD COLUMN request_id VARCHAR(32),
    ADD COLUMN outcome TEXT,
    ADD COLUMN upstream_duration_us BIGINT,
    ADD COLUMN delivery_failure TEXT,
    ADD COLUMN prompt_tokens BIGINT,
    ADD COLUMN completion_tokens BIGINT,
    ADD COLUMN total_tokens BIGINT;

ALTER TABLE request_logs
    ADD COLUMN gateway_overhead_us BIGINT
        GENERATED ALWAYS AS (
            total_duration_us - upstream_duration_us
        ) STORED,

    ADD COLUMN usage_available BOOLEAN
        GENERATED ALWAYS AS (
            total_tokens IS NOT NULL
        ) STORED;

ALTER TABLE request_logs
    ADD CONSTRAINT unique_request_id
        UNIQUE (request_id),

    ADD CONSTRAINT valid_request_id
        CHECK (
            request_id IS NULL
            OR request_id ~ '^[0-9a-f]{32}$'
        ),

    ADD CONSTRAINT valid_upstream_duration
        CHECK (
            upstream_duration_us >= 0
            AND upstream_duration_us <= total_duration_us
        ),

    ADD CONSTRAINT valid_token_usage
        CHECK (
            (
                prompt_tokens IS NULL
                AND completion_tokens IS NULL
                AND total_tokens IS NULL
            )
            OR
            (
                prompt_tokens IS NOT NULL
                AND completion_tokens IS NOT NULL
                AND total_tokens IS NOT NULL
                AND prompt_tokens >= 0
                AND completion_tokens >= 0
                AND total_tokens >= 0
            )
        );
