package main

import (
	"ai-gateway/internal/proxy"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestInitializeTelemetryStore_Disabled(
	t *testing.T,
) {
	store, cleanup, err := initializeTelemetryStore(
		context.Background(),
		"",
	)

	if err != nil {
		t.Fatal(err)
	}

	if cleanup == nil {
		t.Fatal("expected cleanup function")
	}

	defer cleanup()

	if _, ok := store.(proxy.NoopTelemetryStore); !ok {
		t.Fatal("expected no-op telemetry store")
	}
}

func TestInitializeTelemetryStore_InvalidURL(
	t *testing.T,
) {
	store, cleanup, err := initializeTelemetryStore(
		context.Background(),
		"postgres://%",
	)

	if err == nil {
		t.Fatal("expected configuration error")
	}

	if store != nil {
		t.Fatal("expected nil store")
	}

	if cleanup != nil {
		t.Fatal("expected nil cleanup function")
	}
}

func TestServe_ActiveRequestDraining(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	shutdownStarted := make(chan struct{})

	server := &http.Server{
		Handler: http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			close(started)

			<-release

			w.WriteHeader(http.StatusOK)
			w.Write([]byte("completed"))
		}),
	}

	defer server.Close()

	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()

	server.RegisterOnShutdown(func() {
		close(shutdownStarted)
	})

	serverDone := make(chan error, 1)

	go func() {
		serverDone <- serveListener(
			ctx,
			server,
			listener,
			5*time.Second,
		)
	}()

	type responseResult struct {
		status int
		body   string
		err    error
	}

	responseDone := make(chan responseResult, 1)

	client := &http.Client{
		Timeout: 7 * time.Second,
	}
	defer client.CloseIdleConnections()

	go func() {
		resp, err := client.Get(
			"http://" + listener.Addr().String(),
		)
		if err != nil {
			responseDone <- responseResult{err: err}
			return
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)

		responseDone <- responseResult{
			status: resp.StatusCode,
			body:   string(body),
			err:    err,
		}
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not reach handler")
	}

	cancel()

	select {
	case <-shutdownStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not begin")
	}

	// Shutdown must not complete while the handler is blocked.
	select {
	case err := <-serverDone:
		t.Fatalf("server terminated prematurely: %v", err)
	default:
	}

	// New connections must be rejected during shutdown.
	conn, err := net.DialTimeout(
		"tcp",
		listener.Addr().String(),
		time.Second,
	)

	if err == nil {
		conn.Close()
		t.Fatal("server accepted a new connection during shutdown")
	}

	close(release)
	released = true

	select {
	case result := <-responseDone:
		if result.err != nil {
			t.Fatal(result.err)
		}

		if result.status != http.StatusOK {
			t.Fatalf("unexpected HTTP status: %d", result.status)
		}

		if result.body != "completed" {
			t.Fatal("response body was not preserved")
		}

	case <-time.After(5 * time.Second):
		t.Fatal("active request did not complete")
	}

	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatalf("graceful shutdown failed: %v", err)
		}

	case <-time.After(5 * time.Second):
		t.Fatal("server did not terminate")
	}

	t.Log("Active request completed successfully")
	t.Log("New connections rejected during shutdown")
	t.Log("Graceful shutdown completed")
}

func TestServe_ForcedShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	started := make(chan struct{})
	handlerDone := make(chan struct{})

	server := &http.Server{
		Handler: http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			defer close(handlerDone)

			close(started)

			// Remain active until the connection is closed.
			<-r.Context().Done()
		}),
	}

	defer server.Close()

	serverDone := make(chan error, 1)

	go func() {
		serverDone <- serveListener(
			ctx,
			server,
			listener,
			200*time.Millisecond,
		)
	}()

	client := &http.Client{
		Timeout: 5 * time.Second,
	}
	defer client.CloseIdleConnections()

	clientDone := make(chan error, 1)

	go func() {
		resp, err := client.Get(
			"http://" + listener.Addr().String(),
		)

		if resp != nil {
			resp.Body.Close()
		}

		clientDone <- err
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not reach handler")
	}

	cancel()

	select {
	case err := <-serverDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf(
				"expected shutdown deadline error, got %v",
				err,
			)
		}

	case <-time.After(3 * time.Second):
		t.Fatal("forced shutdown did not terminate")
	}

	select {
	case <-handlerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("request context was not cancelled")
	}

	select {
	case err := <-clientDone:
		if err == nil {
			t.Fatal("expected client connection failure")
		}

	case <-time.After(3 * time.Second):
		t.Fatal("client connection did not terminate")
	}

	t.Log("Shutdown deadline exceeded as expected")
	t.Log("Active request context cancelled")
	t.Log("Client connection forcibly closed")
}

func TestServe_ListenerStartupFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	server := &http.Server{
		Addr: listener.Addr().String(),
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	err = serveWithTimeout(
		ctx,
		server,
		time.Second,
	)

	if err == nil {
		t.Fatal("expected listener startup failure")
	}

	var netErr *net.OpError

	if !errors.As(err, &netErr) {
		t.Fatalf("expected network error, got %v", err)
	}

	t.Log("Occupied listener correctly rejected")
	t.Log("Startup error propagated successfully")
}
