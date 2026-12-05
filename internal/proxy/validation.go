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
