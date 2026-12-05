package proxy

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
)

const maxRequestBodySize = 4 * 1024 * 1024

func HandleChat(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusBadRequest,
			"request must be a JSON object")
		return
	}

	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "validated",
		"model":         req.Model,
		"message_count": len(req.Messages),
		"stream":        req.Stream,
	})
}

func handleDecodeError(w http.ResponseWriter, err error) {
	var sizeErr *http.MaxBytesError

	if errors.As(err, &sizeErr) {
		writeError(w, http.StatusRequestEntityTooLarge,
			"request body exceeds 4 MiB")
		return
	}

	writeError(w, http.StatusBadRequest,
		"invalid JSON request body")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, ErrorResponse{
		Error: message,
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("response encoding failed: %v", err)
	}
}
