package main

import (
	"flag"
	"io"
	"log"
	"net/http"
	"time"
)

const mockResponse = `{
	"id": "chatcmpl-mock",
	"object": "chat.completion",
	"model": "llama3.2",
	"choices": [
		{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": "Mock inference response"
			},
			"finish_reason": "stop"
		}
	],
	"usage": {
		"prompt_tokens": 33,
		"completion_tokens": 75,
		"total_tokens": 108
	}
}`

func main() {
	delay := flag.Duration(
		"delay",
		0,
		"simulated inference latency",
	)

	flag.Parse()

	if *delay < 0 {
		log.Fatal("delay cannot be negative")
	}

	mux := http.NewServeMux()

	mux.HandleFunc(
		"POST /v1/chat/completions",
		func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(
				w, r.Body, 4*1024*1024,
			)
			defer r.Body.Close()

			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				http.Error(
					w,
					"failed to read request",
					http.StatusBadRequest,
				)
				return
			}

			if *delay > 0 {
				timer := time.NewTimer(*delay)
				defer timer.Stop()

				select {
				case <-timer.C:
				case <-r.Context().Done():
					return
				}
			}

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			w.WriteHeader(http.StatusOK)

			_, _ = io.WriteString(w, mockResponse)
		},
	)

	server := &http.Server{
		Addr:              "127.0.0.1:11435",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf(
		"Mock provider listening on %s, delay=%s",
		server.Addr,
		*delay,
	)

	log.Fatal(server.ListenAndServe())
}
