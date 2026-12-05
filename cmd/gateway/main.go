package main

import (
	"log"
	"log/slog"
	"net/http"
	"os"

	"ai-gateway/internal/proxy"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	config, err := loadConfig()
	if err != nil {
		log.Fatalf("configuration error: %v", err)
	}

	upstream := proxy.NewUpstreamClient(config.OllamaURL)

	handler, err := proxy.NewHandlerWithCapacity(upstream, config.MaxConcurrentRequests)
	if err != nil {
		log.Fatalf("handler initialization failed: %v", err)
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", healthHandler)

	mux.HandleFunc("POST /v1/chat/completions", handler.HandleChat)

	server := newServer(config.Address, mux)

	log.Println("Ollama upstream:", config.OllamaURL)

	log.Println("Maximum concurrent requests:", config.MaxConcurrentRequests)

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
