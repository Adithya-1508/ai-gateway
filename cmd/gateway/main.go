package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"ai-gateway/internal/proxy"
)

func main() {
	ollamaURL := os.Getenv("OLLAMA_URL")

	if ollamaURL == "" {
		ollamaURL = "http://127.0.0.1:11434"
	}

	upstream := proxy.NewUpstreamClient(ollamaURL)
	handler := proxy.NewHandler(upstream)

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", healthHandler)
	mux.HandleFunc(
		"POST /v1/chat/completions",
		handler.HandleChat,
	)

	server := &http.Server{
		Addr:              "127.0.0.1:8080",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Println("Ollama upstream:", ollamaURL)
	log.Println("Starting AI Gateway on", server.Addr)

	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"ok"}`))
}
