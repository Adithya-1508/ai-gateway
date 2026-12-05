package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"time"
)

const maxRequestBodySize = 4 * 1024 * 1024
const responseWriteTimeout = 10 * time.Second

type Handler struct {
	upstream  *UpstreamClient
	admission *AdmissionController
}

func NewHandler(upstream *UpstreamClient) *Handler {
	handler, err := NewHandlerWithCapacity(upstream, 2)

	if err != nil {
		panic(err)
	}

	return handler
}

func NewHandlerWithCapacity(upstream *UpstreamClient, maxConcurrent int) (*Handler, error) {
	admission, err := NewAdmissionController(maxConcurrent)

	if err != nil {
		return nil, err
	}

	return &Handler{
		upstream:  upstream,
		admission: admission,
	}, nil
}

func (h *Handler) HandleChat(w http.ResponseWriter, r *http.Request) {
	if !h.admission.TryAcquire() {
		w.Header().Set("Retry-After", "1")

		writeError(
			w,
			http.StatusServiceUnavailable,
			"gateway concurrency limit reached",
		)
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
		handleDecodeError(w, err)
		return
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		handleDecodeError(w, err)
		return
	}

	if req == nil {
		writeError(w, http.StatusBadRequest, "request must be a JSON object")
		return
	}

	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	resp, err := h.upstream.Chat(r.Context(), *req)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}

		log.Printf("inference failed: %v", err)

		var netErr net.Error

		if errors.Is(err, context.DeadlineExceeded) ||
			(errors.As(err, &netErr) && netErr.Timeout()) {
			writeError(w, http.StatusGatewayTimeout, "inference provider timed out")
			return
		}

		writeError(w, http.StatusBadGateway, "inference provider unavailable")
		return
	}

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		writeError(w, http.StatusBadGateway, "unexpected inference provider redirect")
		return
	}

	if err := setResponseWriteDeadline(w); err != nil {
		log.Printf("failed to set response deadline: %v", err)
		return
	}

	if resp.ContentType != "" {
		w.Header().Set("Content-Type", resp.ContentType)
	}

	w.WriteHeader(resp.StatusCode)

	if _, err := w.Write(resp.Body); err != nil {
		log.Printf("response write failed: %v", err)
	}
}

func handleDecodeError(w http.ResponseWriter, err error) {
	var sizeErr *http.MaxBytesError

	if errors.As(err, &sizeErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body exceeds 4 MiB")
		return
	}

	var netErr net.Error

	if errors.As(err, &netErr) && netErr.Timeout() {
		writeError(w, http.StatusRequestTimeout, "request body read timed out")
		return
	}

	writeError(w, http.StatusBadRequest, "invalid JSON request body")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, ErrorResponse{
		Error: message,
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	if err := setResponseWriteDeadline(w); err != nil {
		log.Printf("failed to set response deadline: %v", err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("response encoding failed: %v", err)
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
