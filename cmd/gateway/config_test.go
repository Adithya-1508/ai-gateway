package main

import (
	"os"
	"testing"
)

func TestLoadConfigDefault(t *testing.T) {
	t.Setenv("MAX_CONCURRENT_REQUESTS", "")

	if err := os.Unsetenv("MAX_CONCURRENT_REQUESTS"); err != nil {
		t.Fatal(err)
	}

	config, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}

	if config.MaxConcurrentRequests != 2 {
		t.Fatalf("expected default capacity 2, got %d", config.MaxConcurrentRequests)
	}
}

func TestLoadConfigConcurrency(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int
		wantErr bool
	}{
		{"minimum", "1", 1, false},
		{"normal", "4", 4, false},
		{"maximum", "64", 64, false},
		{"whitespace", " 2 ", 2, false},
		{"zero", "0", 0, true},
		{"negative", "-1", 0, true},
		{"excessive", "65", 0, true},
		{"non_numeric", "abc", 0, true},
		{"decimal", "2.5", 0, true},
		{"empty", "", 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MAX_CONCURRENT_REQUESTS", tt.value)

			config, err := loadConfig()

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected configuration error")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if config.MaxConcurrentRequests != tt.want {
				t.Fatalf("expected %d, got %d", tt.want, config.MaxConcurrentRequests)
			}
		})
	}
}

func TestLoadConfigDatabaseURL(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{
			name:  "disabled",
			value: "",
			want:  "",
		},
		{
			name:  "whitespace",
			value: "   ",
			want:  "",
		},
		{
			name:  "configured",
			value: "postgres://localhost/gateway",
			want:  "postgres://localhost/gateway",
		},
		{
			name:  "trimmed",
			value: " postgres://localhost/gateway ",
			want:  "postgres://localhost/gateway",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", tt.value)
			t.Setenv("MAX_CONCURRENT_REQUESTS", "2")

			config, err := loadConfig()
			if err != nil {
				t.Fatal(err)
			}

			if config.DatabaseURL != tt.want {
				t.Fatal("unexpected database configuration")
			}
		})
	}
}
