package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ai-gateway/internal/proxy"
)

func TestSlowRequestBody(t *testing.T) {
	var upstreamCalls atomic.Int64

	upstreamServer := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			upstreamCalls.Add(1)
			w.WriteHeader(http.StatusOK)
		}),
	)
	defer upstreamServer.Close()

	upstream := proxy.NewUpstreamClient(
		upstreamServer.URL,
	)
	handler := proxy.NewHandler(upstream)

	mux := http.NewServeMux()
	mux.HandleFunc(
		"POST /v1/chat/completions",
		handler.HandleChat,
	)

	server := newServer("127.0.0.1:0", mux)

	// Shorter deadlines for automated testing.
	server.ReadHeaderTimeout = time.Second
	server.ReadTimeout = 300 * time.Millisecond

	listener, err := net.Listen(
		"tcp",
		server.Addr,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	defer server.Close()

	go server.Serve(listener)

	conn, err := net.DialTimeout(
		"tcp",
		listener.Addr().String(),
		time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if err := conn.SetDeadline(
		time.Now().Add(3 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	partialBody := `{"model":"llama3.2",`

	request := fmt.Sprintf(
		"POST /v1/chat/completions HTTP/1.1\r\n"+
			"Host: localhost\r\n"+
			"Content-Type: application/json\r\n"+
			"Content-Length: 1000\r\n"+
			"\r\n"+
			"%s",
		partialBody,
	)

	start := time.Now()

	if _, err := io.WriteString(
		conn,
		request,
	); err != nil {
		t.Fatal(err)
	}

	response, err := http.ReadResponse(
		bufio.NewReader(conn),
		&http.Request{Method: http.MethodPost},
	)
	if err != nil {
		t.Fatalf(
			"failed to read timeout response: %v",
			err,
		)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	elapsed := time.Since(start)

	if response.StatusCode !=
		http.StatusRequestTimeout {
		t.Fatalf(
			"expected 408, got %d: %s",
			response.StatusCode,
			body,
		)
	}

	if !strings.Contains(
		string(body),
		"request body read timed out",
	) {
		t.Fatalf("unexpected error body: %s", body)
	}

	if upstreamCalls.Load() != 0 {
		t.Fatal("incomplete request reached upstream")
	}

	t.Logf("Timeout status: %d", response.StatusCode)
	t.Logf("Elapsed: %s", elapsed)
	t.Logf("Upstream calls: %d", upstreamCalls.Load())
}
