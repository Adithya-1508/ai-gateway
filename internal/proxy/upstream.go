package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxResponseBodySize = 16 * 1024 * 1024

type UpstreamClient struct {
	baseURL string
	client  *http.Client
}

type UpstreamResponse struct {
	StatusCode  int
	ContentType string
	Body        []byte
	Usage       *TokenUsage
}

func NewUpstreamClient(baseURL string) *UpstreamClient {
	return &UpstreamClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		client: &http.Client{
			Timeout: 300 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (u *UpstreamClient) Chat(ctx context.Context, req ChatRequest) (*UpstreamResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode upstream request: %w", err)
	}

	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.baseURL+"/v1/chat/completions", bytes.NewReader((payload)))
	if err != nil {
		return nil, fmt.Errorf("create upstream request: %w", err)
	}

	upstreamReq.Header.Set("Content-Type", "application/json")

	if requestID := RequestIDFromContext(ctx); requestID != "" {
		upstreamReq.Header.Set(RequestIDHeader, requestID)
	}

	resp, err := u.client.Do(upstreamReq)
	if err != nil {
		return nil, fmt.Errorf("upstream request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize+1))
	if err != nil {
		return nil, fmt.Errorf("read upstream response: %w", err)
	}

	if len(body) > maxResponseBodySize {
		return nil, errors.New("upstream response exceeds maximum size")
	}

	var usage *TokenUsage

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var completion ChatResponse

		if err := json.Unmarshal(body, &completion); err != nil {
			return nil, fmt.Errorf("decode upstream response: %w", err)
		}

		if err := completion.Validate(); err != nil {
			return nil, fmt.Errorf("invalid upstream response: %w", err)
		}

		usage = completion.Usage
	}

	return &UpstreamResponse{
		StatusCode:  resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Body:        body,
		Usage:       usage,
	}, nil
}
