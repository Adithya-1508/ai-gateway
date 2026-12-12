package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"
)

const telemetryPersistenceTimeout = 250 * time.Millisecond
const maxRequestBodySize = 4 * 1024 * 1024
const responseWriteTimeout = 10 * time.Second

type Handler struct {
	upstream  *UpstreamClient
	admission *AdmissionController
	store     TelemetryStore
}

func NewHandler(upstream *UpstreamClient) *Handler {
	handler, err := NewHandlerWithCapacity(upstream, 2)

	if err != nil {
		panic(err)
	}

	return handler
}

func NewHandlerWithCapacity(upstream *UpstreamClient, maxConcurrent int) (*Handler, error) {
	return NewHandlerWithStore(upstream, maxConcurrent, NoopTelemetryStore{})
}

func NewHandlerWithStore(upstream *UpstreamClient, maxConcurrent int, store TelemetryStore) (*Handler, error) {
	admission, err := NewAdmissionController(maxConcurrent)
	if err != nil {
		return nil, err
	}

	if store == nil {
		return nil, errors.New("telemetry store is required")
	}

	return &Handler{
		upstream:  upstream,
		admission: admission,
		store:     store,
	}, nil
}

func (h *Handler) HandleChat(w http.ResponseWriter, r *http.Request) {

	start := time.Now()

	responseWriter := newStatusResponseWriter(w)
	w = responseWriter

	telemetry := RequestTelemetry{
		Outcome: "incomplete",
	}

	defer func() {
		telemetry.Timing.TotalDuration = time.Since(start)

		telemetry.StatusCode = responseWriter.StatusCode()

		if responseWriter.DeadlineError() != nil {
			telemetry.DeliveryFailure = "deadline_failure"
		} else if responseWriter.WriteError() != nil {
			telemetry.DeliveryFailure = "response_write_failure"
		}

		if telemetry.DeliveryFailure != "" {
			logger := slog.Default().With("request_id", telemetry.RequestID)

			logger.Error("response_delivery_failed", "failure", telemetry.DeliveryFailure, "outcome", telemetry.Outcome)
		}
		telemetry.Log(slog.Default())

		h.persistTelemetry(r.Context(), telemetry)
	}()

	requestID, err := NewRequestID()
	if err != nil {
		telemetry.Outcome = "request_id_failure"

		writeError(w, http.StatusInternalServerError, "failed to initialize request")
		return
	}

	telemetry.RequestID = requestID

	w.Header().Set(RequestIDHeader, requestID)

	r = r.WithContext(WithRequestID(r.Context(), requestID))

	if !h.admission.TryAcquire() {

		telemetry.Outcome = "capacity_exhausted"

		w.Header().Set("Retry-After", "1")

		writeError(w, http.StatusServiceUnavailable, "gateway concurrency limit reached")
		return
	}

	defer h.admission.Release()

	r.Body = http.MaxBytesReader(
		w, r.Body, maxRequestBodySize,
	)
	defer r.Body.Close()

	var req *ChatRequest

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&req); err != nil {
		status, message, outcome := classifyDecodeError(err)

		telemetry.Outcome = outcome
		writeError(w, status, message)
		return
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		status, message, outcome := classifyDecodeError(err)

		telemetry.Outcome = outcome
		writeError(w, status, message)
		return
	}

	if req == nil {

		telemetry.Outcome = "invalid_request"

		writeError(w, http.StatusBadRequest, "request must be a JSON object")
		return
	}

	if err := req.Validate(); err != nil {

		telemetry.Outcome = "validation_failed"

		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	telemetry.Model = SafeModelName(req.Model)

	upstreamStart := time.Now()

	resp, err := h.upstream.Chat(r.Context(), *req)

	telemetry.Timing.UpstreamDuration = time.Since(upstreamStart)

	if err != nil {

		if ctxErr := r.Context().Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				telemetry.Outcome = "request_context_timeout"
			} else {
				telemetry.Outcome = "cancelled"
			}

			return
		}

		slog.Error(
			"inference_failed",
			"request_id", requestID,
			"error_type", fmt.Sprintf("%T", err),
		)

		var netErr net.Error

		if errors.Is(err, context.DeadlineExceeded) ||
			(errors.As(err, &netErr) && netErr.Timeout()) {

			telemetry.Outcome = "upstream_timeout"

			writeError(w, http.StatusGatewayTimeout, "inference provider timed out")
			return
		}

		telemetry.Outcome = "upstream_failure"

		writeError(w, http.StatusBadGateway, "inference provider unavailable")
		return
	}

	telemetry.Usage = resp.Usage

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {

		telemetry.Outcome = "upstream_redirect"

		writeError(w, http.StatusBadGateway, "unexpected inference provider redirect")
		return
	}

	if err := setResponseWriteDeadline(w); err != nil {

		telemetry.Outcome = "deadline_failure"

		panic(http.ErrAbortHandler)
	}

	if resp.ContentType != "" {
		w.Header().Set("Content-Type", resp.ContentType)
	}

	w.WriteHeader(resp.StatusCode)

	if _, err := w.Write(resp.Body); err != nil {

		telemetry.Outcome = "response_write_failure"

		slog.Error(
			"response_write_failed",
			"request_id", requestID,
			"error_type", fmt.Sprintf("%T", err),
		)

		return
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		telemetry.Outcome = "success"
	} else {
		telemetry.Outcome = "upstream_http_error"
	}
}

func classifyDecodeError(err error) (int, string, string) {
	var sizeErr *http.MaxBytesError

	if errors.As(err, &sizeErr) {
		return http.StatusRequestEntityTooLarge, "request body exceeds 4 MiB", "request_too_large"
	}

	var netErr net.Error

	if errors.As(err, &netErr) && netErr.Timeout() {
		return http.StatusRequestTimeout, "request body read timed out", "request_read_timeout"
	}

	return http.StatusBadRequest, "invalid JSON request body", "invalid_request"
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, ErrorResponse{
		Error: message,
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	if err := setResponseWriteDeadline(w); err != nil {
		panic(http.ErrAbortHandler)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		return
	}
}

func setResponseWriteDeadline(w http.ResponseWriter) error {
	controller := http.NewResponseController(w)

	err := controller.SetWriteDeadline(time.Now().Add(responseWriteTimeout))

	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}

	return err
}

func (h *Handler) persistTelemetry(ctx context.Context, telemetry RequestTelemetry) {
	// No valid request identity is available.
	if telemetry.RequestID == "" {
		return
	}

	persistCtx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx),
		telemetryPersistenceTimeout,
	)
	defer cancel()

	if err := h.store.Save(persistCtx, telemetry); err != nil {
		slog.Error(
			"telemetry_persistence_failed",
			"request_id", telemetry.RequestID,
			"outcome", telemetry.Outcome,
			"error_type", fmt.Sprintf("%T", err),
			"timeout", errors.Is(err, context.DeadlineExceeded),
		)
	}
}
