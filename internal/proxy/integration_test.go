package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOllamaIntegration(t *testing.T) {
	if os.Getenv("RUN_OLLAMA_INTEGRATION") != "1" {
		t.Skip("Ollama integration test disabled")
	}

	ollamaURL := os.Getenv("OLLAMA_URL")
	if ollamaURL == "" {
		ollamaURL = "http://127.0.0.1:11434"
	}

	model := os.Getenv("OLLAMA_TEST_MODEL")
	if model == "" {
		model = "llama3.2:latest"
	}

	upstream := NewUpstreamClient(ollamaURL)
	handler := NewHandler(upstream)

	mux := http.NewServeMux()
	mux.HandleFunc(
		"POST /v1/chat/completions",
		handler.HandleChat,
	)

	server := httptest.NewServer(mux)
	defer server.Close()

	request := ChatRequest{
		Model: model,
		Messages: []Message{
			{
				Role:    "user",
				Content: "Explain TCP in one short sentence.",
			},
		},
		Stream: false,
	}

	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	client := &http.Client{
		Timeout: 310 * time.Second,
	}

	start := time.Now()

	resp, err := client.Post(
		server.URL+"/v1/chat/completions",
		"application/json",
		strings.NewReader(string(payload)),
	)
	if err != nil {
		t.Fatalf("gateway request failed: %v", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(
		io.LimitReader(
			resp.Body,
			maxResponseBodySize+1,
		),
	)
	if err != nil {
		t.Fatal(err)
	}

	elapsed := time.Since(start)

	if len(body) > maxResponseBodySize {
		t.Fatal("gateway response exceeded size limit")
	}

	if resp.StatusCode != http.StatusOK {
		t.Fatalf(
			"expected 200, got %d: %s",
			resp.StatusCode,
			body,
		)
	}

	var completion ChatResponse

	if err := json.Unmarshal(
		body,
		&completion,
	); err != nil {
		t.Fatalf("invalid response JSON: %v", err)
	}

	if err := completion.Validate(); err != nil {
		t.Fatalf("invalid completion: %v", err)
	}

	content := completion.Choices[0].Message.Content

	if content == nil ||
		strings.TrimSpace(*content) == "" {
		t.Fatal("model returned empty content")
	}

	if completion.Usage == nil {
		t.Fatal("token usage information is missing")
	}

	usage := completion.Usage

	if usage.PromptTokens <= 0 ||
		usage.CompletionTokens <= 0 {
		t.Fatal("invalid token counts")
	}

	if usage.TotalTokens !=
		usage.PromptTokens+usage.CompletionTokens {
		t.Fatal("inconsistent total token count")
	}

	t.Logf("Model: %s", completion.Model)
	t.Logf("Response: %s", *content)
	t.Logf("Latency: %s", elapsed)
	t.Logf("Prompt tokens: %d", usage.PromptTokens)
	t.Logf("Completion tokens: %d", usage.CompletionTokens)
	t.Logf("Total tokens: %d", usage.TotalTokens)

	t.Logf(
		"Effective throughput: %.2f tokens/sec",
		float64(usage.CompletionTokens)/elapsed.Seconds(),
	)
}
