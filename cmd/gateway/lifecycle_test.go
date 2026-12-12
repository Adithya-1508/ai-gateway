package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHandlerLifecycle_Drain(t *testing.T) {
	lifecycle := newHandlerLifecycle()

	if !lifecycle.begin() {
		t.Fatal("first handler rejected")
	}

	if !lifecycle.begin() {
		t.Fatal("second handler rejected")
	}

	lifecycle.seal()

	if lifecycle.begin() {
		t.Fatal("sealed lifecycle accepted a handler")
	}

	lifecycle.end()

	select {
	case <-lifecycle.drained:
		t.Fatal("lifecycle drained prematurely")
	default:
	}

	lifecycle.end()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel()

	if err := lifecycle.wait(ctx); err != nil {
		t.Fatalf("drain failed: %v", err)
	}

	t.Log("New handlers rejected after sealing")
	t.Log("Existing handlers drained successfully")
}

func TestHandlerLifecycle_Empty(t *testing.T) {
	lifecycle := newHandlerLifecycle()

	lifecycle.seal()
	lifecycle.seal()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel()

	if err := lifecycle.wait(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestHandlerLifecycle_Timeout(t *testing.T) {
	lifecycle := newHandlerLifecycle()

	if !lifecycle.begin() {
		t.Fatal("handler rejected")
	}
	defer lifecycle.end()

	lifecycle.seal()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		100*time.Millisecond,
	)
	defer cancel()

	err := lifecycle.wait(ctx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
}

func TestHandlerLifecycle_DeferredCleanup(t *testing.T) {
	lifecycle := newHandlerLifecycle()

	cleanupStarted := make(chan struct{})
	cleanupRelease := make(chan struct{})
	handlerDone := make(chan struct{})

	released := false

	defer func() {
		if !released {
			close(cleanupRelease)
		}
	}()

	handler := lifecycle.wrap(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			defer func() {
				close(cleanupStarted)
				<-cleanupRelease
			}()

			w.WriteHeader(http.StatusOK)
		}),
	)

	go func() {
		defer close(handlerDone)

		handler.ServeHTTP(
			httptest.NewRecorder(),
			httptest.NewRequest(
				http.MethodPost,
				"/v1/chat/completions",
				nil,
			),
		)
	}()

	select {
	case <-cleanupStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("deferred cleanup did not start")
	}

	lifecycle.seal()

	select {
	case <-lifecycle.drained:
		t.Fatal("handler drained before deferred cleanup")
	default:
	}

	close(cleanupRelease)
	released = true

	if err := lifecycle.drain(time.Second); err != nil {
		t.Fatal(err)
	}

	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Fatal("handler did not finish")
	}

	t.Log("Deferred cleanup completed before lifecycle drained")
}
