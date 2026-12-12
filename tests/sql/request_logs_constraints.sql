
BEGIN;

INSERT INTO request_logs (
    request_id,
    model,
    outcome,
    total_duration_us,
    upstream_duration_us
)
VALUES (
    'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
    'constraint-test',
    'success',
    1000,
    800
);

DO $$
BEGIN

    -- T01: Duplicate request ID
    BEGIN
        INSERT INTO request_logs (
            request_id, model, total_duration_us
        )
        VALUES (
            'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
            'test', 1000
        );

        RAISE EXCEPTION 'T01 FAIL: Duplicate ID accepted';
    EXCEPTION
        WHEN unique_violation THEN
            RAISE NOTICE 'T01 PASS: Duplicate ID rejected';
    END;

    -- T02: Malformed request ID
    BEGIN
        INSERT INTO request_logs (
            request_id, model, total_duration_us
        )
        VALUES ('invalid-id', 'test', 1000);

        RAISE EXCEPTION 'T02 FAIL: Invalid ID accepted';
    EXCEPTION
        WHEN check_violation THEN
            RAISE NOTICE 'T02 PASS: Invalid ID rejected';
    END;

    -- T03: Negative duration
    BEGIN
        INSERT INTO request_logs (
            model, total_duration_us
        )
        VALUES ('test', -100);

        RAISE EXCEPTION 'T03 FAIL: Negative duration accepted';
    EXCEPTION
        WHEN check_violation THEN
            RAISE NOTICE 'T03 PASS: Negative duration rejected';
    END;

    -- T04: Upstream exceeds total duration
    BEGIN
        INSERT INTO request_logs (
            model, total_duration_us, upstream_duration_us
        )
        VALUES ('test', 1000, 2000);

        RAISE EXCEPTION 'T04 FAIL: Invalid timing accepted';
    EXCEPTION
        WHEN check_violation THEN
            RAISE NOTICE 'T04 PASS: Invalid timing rejected';
    END;

    -- T05: Negative token usage
    BEGIN
        INSERT INTO request_logs (
            model, total_duration_us,
            prompt_tokens, completion_tokens, total_tokens
        )
        VALUES ('test', 1000, -1, 20, 19);

        RAISE EXCEPTION 'T05 FAIL: Negative tokens accepted';
    EXCEPTION
        WHEN check_violation THEN
            RAISE NOTICE 'T05 PASS: Negative tokens rejected';
    END;

    -- T06: Incomplete token usage
    BEGIN
        INSERT INTO request_logs (
            model, total_duration_us, prompt_tokens
        )
        VALUES ('test', 1000, 20);

        RAISE EXCEPTION 'T06 FAIL: Partial usage accepted';
    EXCEPTION
        WHEN check_violation THEN
            RAISE NOTICE 'T06 PASS: Partial usage rejected';
    END;

    -- T07: Invalid HTTP status
    BEGIN
        INSERT INTO request_logs (
            model, total_duration_us, status_code
        )
        VALUES ('test', 1000, 999);

        RAISE EXCEPTION 'T07 FAIL: Invalid status accepted';
    EXCEPTION
        WHEN check_violation THEN
            RAISE NOTICE 'T07 PASS: Invalid status rejected';
    END;

END;
$$;

ROLLBACK;
