package proxy

import (
	"errors"
	"fmt"
	"strings"
)

func (req ChatRequest) Validate() error {
	if strings.TrimSpace(req.Model) == "" {
		return errors.New("model is required")
	}

	if len(req.Messages) == 0 {
		return errors.New("at least one message is required")
	}

	for i, msg := range req.Messages {
		switch msg.Role {
		case "system", "user", "assistant":
		default:
			return fmt.Errorf(
				"messages[%d]: invalid role", i,
			)
		}

		if strings.TrimSpace(msg.Content) == "" {
			return fmt.Errorf(
				"messages[%d]: content is required", i,
			)
		}
	}

	if req.Stream {
		return errors.New("streaming is not supported yet")
	}

	return nil
}

func (resp ChatResponse) Validate() error {
	if strings.TrimSpace(resp.ID) == "" {
		return errors.New("response ID is required")
	}

	if resp.Object != "chat.completion" {
		return errors.New("invalid response object type")
	}

	if strings.TrimSpace(resp.Model) == "" {
		return errors.New("response model is required")
	}

	if len(resp.Choices) == 0 {
		return errors.New("response choices are required")
	}

	for i, choice := range resp.Choices {
		if choice.Message == nil {
			return fmt.Errorf(
				"choices[%d]: message is required",
				i,
			)
		}

		if choice.Message.Role != "assistant" {
			return fmt.Errorf(
				"choices[%d]: invalid response role",
				i,
			)
		}

		if choice.Message.Content == nil {
			return fmt.Errorf(
				"choices[%d]: content is required",
				i,
			)
		}

		if choice.FinishReason == "" {
			return fmt.Errorf("choices[%d]: finish reason is required", i)
		}
	}

	if resp.Usage != nil {
		if resp.Usage.PromptTokens < 0 || resp.Usage.CompletionTokens < 0 || resp.Usage.TotalTokens < 0 {
			return errors.New("invalid token usage")
		}
	}

	return nil
}
