package main

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const handlerCleanupTimeout = 2 * time.Second

type handlerLifecycle struct {
	mu      sync.Mutex
	active  int
	sealed  bool
	drained chan struct{}
}

func newHandlerLifecycle() *handlerLifecycle {
	return &handlerLifecycle{
		drained: make(chan struct{}),
	}
}

func (l *handlerLifecycle) begin() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.sealed {
		return false
	}

	l.active++

	return true
}

func (l *handlerLifecycle) end() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.active--

	if l.sealed && l.active == 0 {
		close(l.drained)
	}
}

func (l *handlerLifecycle) seal() {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.sealed {
		return
	}

	l.sealed = true

	if l.active == 0 {
		close(l.drained)
	}
}

func (l *handlerLifecycle) wait(ctx context.Context) error {
	select {
	case <-l.drained:
		return nil

	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *handlerLifecycle) wrap(
	next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		if !l.begin() {
			http.Error(
				w,
				"gateway shutting down",
				http.StatusServiceUnavailable,
			)
			return
		}

		defer l.end()

		next.ServeHTTP(w, r)
	})
}

func (l *handlerLifecycle) drain(
	timeout time.Duration,
) error {
	l.seal()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		timeout,
	)
	defer cancel()

	return l.wait(ctx)
}
