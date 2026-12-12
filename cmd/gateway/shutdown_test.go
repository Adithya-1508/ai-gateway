package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestServe_IdleShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	server := &http.Server{
		Addr: "127.0.0.1:0",
		Handler: http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.WriteHeader(http.StatusOK)
		}),
	}

	done := make(chan error, 1)

	go func() {
		done <- serveWithTimeout(
			ctx,
			server,
			time.Second,
		)
	}()

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown failed: %v", err)
		}

	case <-time.After(3 * time.Second):
		t.Fatal("server did not terminate")
	}
}
