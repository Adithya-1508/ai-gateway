package proxy

import (
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestGatewayOverhead(t *testing.T) {
	tests := []struct {
		name     string
		total    time.Duration
		upstream time.Duration
		want     time.Duration
	}{
		{
			name:     "successful inference",
			total:    1500 * time.Millisecond,
			upstream: 1200 * time.Millisecond,
			want:     300 * time.Millisecond,
		},
		{
			name:     "rejected request",
			total:    2 * time.Millisecond,
			upstream: 0,
			want:     2 * time.Millisecond,
		},
		{
			name:     "zero duration",
			total:    0,
			upstream: 0,
			want:     0,
		},
		{
			name:     "sub-millisecond precision",
			total:    500 * time.Microsecond,
			upstream: 350 * time.Microsecond,
			want:     150 * time.Microsecond,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			timing := RequestTiming{
				TotalDuration:    tt.total,
				UpstreamDuration: tt.upstream,
			}

			got := timing.GatewayOverhead()

			if got != tt.want {
				t.Errorf("expected %s, got %s", tt.want, got)
			}
		})
	}
}

func TestEffectiveTokensPerSecond(t *testing.T) {
	tests := []struct {
		name          string
		usage         *TokenUsage
		duration      time.Duration
		want          float64
		wantAvailable bool
	}{
		{
			name: "normal throughput",
			usage: &TokenUsage{
				CompletionTokens: 100,
			},
			duration:      2 * time.Second,
			want:          50,
			wantAvailable: true,
		},
		{
			name: "fractional throughput",
			usage: &TokenUsage{
				CompletionTokens: 100,
			},
			duration:      3 * time.Second,
			want:          100.0 / 3.0,
			wantAvailable: true,
		},
		{
			name: "sub-second duration",
			usage: &TokenUsage{
				CompletionTokens: 25,
			},
			duration:      500 * time.Millisecond,
			want:          50,
			wantAvailable: true,
		},
		{
			name:          "missing usage",
			usage:         nil,
			duration:      time.Second,
			wantAvailable: false,
		},
		{
			name: "zero duration",
			usage: &TokenUsage{
				CompletionTokens: 100,
			},
			duration:      0,
			wantAvailable: false,
		},
		{
			name: "negative duration",
			usage: &TokenUsage{
				CompletionTokens: 100,
			},
			duration:      -time.Second,
			wantAvailable: false,
		},
		{
			name: "zero completion tokens",
			usage: &TokenUsage{
				CompletionTokens: 0,
			},
			duration:      time.Second,
			want:          0,
			wantAvailable: true,
		},
		{
			name: "negative completion tokens",
			usage: &TokenUsage{
				CompletionTokens: -1,
			},
			duration:      time.Second,
			wantAvailable: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, available := EffectiveTokensPerSecond(
				tt.usage,
				tt.duration,
			)

			if available != tt.wantAvailable {
				t.Fatalf("expected availability %t, got %t", tt.wantAvailable, available)
			}

			if math.IsNaN(got) || math.IsInf(got, 0) {
				t.Fatal("throughput must be finite")
			}

			if math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("expected %.9f, got %.9f", tt.want, got)
			}
		})
	}
}

func TestSafeModelName(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "normal model",
			input: "llama3.2:latest",
			want:  "llama3.2:latest",
		},
		{
			name:  "empty model",
			input: "",
			want:  "",
		},
		{
			name:  "exact boundary",
			input: strings.Repeat("a", 128),
			want:  strings.Repeat("a", 128),
		},
		{
			name:  "oversized model",
			input: strings.Repeat("a", 1000),
			want:  strings.Repeat("a", 128) + "...",
		},
		{
			name:  "unicode boundary",
			input: strings.Repeat("a", 127) + "界",
			want:  strings.Repeat("a", 127) + "...",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SafeModelName(tt.input)

			if got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}

			if !utf8.ValidString(got) {
				t.Fatal("invalid UTF-8 after truncation")
			}

			if len(got) > maxLoggedModelLength+3 {
				t.Fatal("logged model exceeds limit")
			}
		})
	}
}
