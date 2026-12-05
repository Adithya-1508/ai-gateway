package proxy

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type pipeListener struct {
	connections chan net.Conn
	done        chan struct{}
	once        sync.Once
	addr        net.Addr
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() {
		close(l.done)
	})

	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return l.addr
}

type observedConn struct {
	net.Conn
	writeStarted chan struct{}
	writeErrors  chan error
	once         sync.Once
}

func (c *observedConn) Write(
	data []byte,
) (int, error) {
	c.once.Do(func() {
		close(c.writeStarted)
	})

	n, err := c.Conn.Write(data)

	if err != nil {
		select {
		case c.writeErrors <- err:
		default:
		}
	}

	return n, err
}

func TestSlowResponseReader(t *testing.T) {
	var upstreamCalls atomic.Int64

	largeResponse := `{
		"id": "chatcmpl-large",
		"object": "chat.completion",
		"model": "llama3.2",
		"choices": [{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": "` +
		strings.Repeat("a", 64*1024) +
		`"
			},
			"finish_reason": "stop"
		}]
	}`

	upstream := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			call := upstreamCalls.Add(1)

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			if call == 1 {
				io.WriteString(w, largeResponse)
				return
			}

			io.WriteString(w, mockResponse)
		}),
	)
	defer upstream.Close()

	handler, err := NewHandlerWithCapacity(
		NewUpstreamClient(upstream.URL),
		1,
	)
	if err != nil {
		t.Fatal(err)
	}

	serverConn, clientConn := net.Pipe()

	observed := &observedConn{
		Conn:         serverConn,
		writeStarted: make(chan struct{}),
		writeErrors:  make(chan error, 1),
	}

	listener := &pipeListener{
		connections: make(chan net.Conn, 1),
		done:        make(chan struct{}),
		addr:        serverConn.LocalAddr(),
	}

	listener.connections <- observed

	handlerFinished := make(chan struct{})

	server := &http.Server{
		Handler: http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			defer close(handlerFinished)

			handler.HandleChat(w, r)
		}),
		ReadHeaderTimeout: time.Second,
		ReadTimeout:       3 * time.Second,
	}

	defer server.Close()
	defer serverConn.Close()
	defer clientConn.Close()

	go server.Serve(listener)

	if err := clientConn.SetWriteDeadline(
		time.Now().Add(3 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	request := fmt.Sprintf(
		"POST /v1/chat/completions HTTP/1.1\r\n"+
			"Host: localhost\r\n"+
			"Content-Type: application/json\r\n"+
			"Content-Length: %d\r\n"+
			"\r\n%s",
		len(validRequest),
		validRequest,
	)

	if _, err := io.WriteString(
		clientConn, request,
	); err != nil {
		t.Fatal(err)
	}

	// Wait until the server attempts a real write.
	select {
	case <-observed.writeStarted:
		t.Log("Server started response delivery")
	case <-time.After(3 * time.Second):
		t.Fatal("server did not attempt response write")
	}

	start := time.Now()

	// Do not read anything from clientConn.
	// The server write must block.

	select {
	case <-handlerFinished:
		t.Log("Slow response handler terminated")
	case <-time.After(15 * time.Second):
		t.Fatal("slow reader retained admission capacity")
	}

	// Confirm the write actually failed with a timeout.
	select {
	case writeErr := <-observed.writeErrors:
		netErr, ok := writeErr.(net.Error)

		if !ok || !netErr.Timeout() {
			t.Fatalf(
				"expected write timeout, got %v",
				writeErr,
			)
		}

		t.Logf("Confirmed write timeout: %v", writeErr)

	default:
		t.Fatal("no response write timeout observed")
	}

	t.Logf("Blocked write duration: %s", time.Since(start))

	// Keep the stalled client open while checking
	// whether the admission slot can be reused.

	recoveryRequest := httptest.NewRequest(
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(validRequest),
	)

	recorder := httptest.NewRecorder()

	handler.HandleChat(recorder, recoveryRequest)

	if recorder.Code != http.StatusOK {
		t.Fatalf(
			"expected recovery status 200, got %d",
			recorder.Code,
		)
	}

	if upstreamCalls.Load() != 2 {
		t.Fatalf(
			"expected 2 upstream calls, got %d",
			upstreamCalls.Load(),
		)
	}

	t.Log("Admission capacity recovered from slow reader")
}
