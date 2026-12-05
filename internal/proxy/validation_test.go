package proxy

import "testing"

func TestChatRequestValidate(t *testing.T) {
	validMessages := []Message{
		{
			Role:    "user",
			Content: "Hello",
		},
	}

	tests := []struct {
		name    string
		request ChatRequest
		wantErr bool
	}{
		{
			name: "valid request",
			request: ChatRequest{
				Model:    "llama3.2",
				Messages: validMessages,
			},
			wantErr: false,
		},
		{
			name: "missing model",
			request: ChatRequest{
				Messages: validMessages,
			},
			wantErr: true,
		},
		{
			name: "whitespace model",
			request: ChatRequest{
				Model:    "   ",
				Messages: validMessages,
			},
			wantErr: true,
		},
		{
			name: "empty messages",
			request: ChatRequest{
				Model: "llama3.2",
			},
			wantErr: true,
		},
		{
			name: "invalid role",
			request: ChatRequest{
				Model: "llama3.2",
				Messages: []Message{
					{
						Role:    "admin",
						Content: "Hello",
					},
				},
			},
			wantErr: true,
		},
		{
			name: "empty content",
			request: ChatRequest{
				Model: "llama3.2",
				Messages: []Message{
					{
						Role:    "user",
						Content: " ",
					},
				},
			},
			wantErr: true,
		},
		{
			name: "unsupported streaming",
			request: ChatRequest{
				Model:    "llama3.2",
				Messages: validMessages,
				Stream:   true,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.request.Validate()

			if (err != nil) != tt.wantErr {
				t.Errorf(
					"Validate() error = %v, wantErr = %v",
					err,
					tt.wantErr,
				)
			}
		})
	}
}
