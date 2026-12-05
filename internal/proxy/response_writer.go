package proxy

import (
	"errors"
	"io"
	"net/http"
	"time"
)

type statusResponseWriter struct {
	http.ResponseWriter
	statusCode  int
	writeErr    error
	deadlineErr error
}

func newStatusResponseWriter(w http.ResponseWriter) *statusResponseWriter {
	return &statusResponseWriter{
		ResponseWriter: w,
	}
}

func (w *statusResponseWriter) WriteHeader(code int) {
	if w.statusCode != 0 {
		return
	}

	if code >= 100 && code < 200 &&
		code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}

	w.ResponseWriter.WriteHeader(code)
	w.statusCode = code
}

func (w *statusResponseWriter) Write(body []byte) (int, error) {
	if w.statusCode == 0 {
		w.WriteHeader(http.StatusOK)
	}

	n, err := w.ResponseWriter.Write(body)

	if err == nil && n != len(body) {
		err = io.ErrShortWrite
	}

	if err != nil && w.writeErr == nil {
		w.writeErr = err
	}

	return n, err
}

func (w *statusResponseWriter) StatusCode() int {
	return w.statusCode
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *statusResponseWriter) WriteError() error {
	return w.writeErr
}

func (w *statusResponseWriter) DeadlineError() error {
	return w.deadlineErr
}

func (w *statusResponseWriter) SetWriteDeadline(deadline time.Time) error {
	controller := http.NewResponseController(w.ResponseWriter)

	err := controller.SetWriteDeadline(deadline)

	if err != nil && !errors.Is(err, http.ErrNotSupported) && w.deadlineErr == nil {
		w.deadlineErr = err
	}

	return err
}
