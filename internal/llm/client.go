package llm

import (
	"context"
)

// Role identifies the author of a chat message.
type Role string

const (
	// RoleSystem sets the agent instructions.
	RoleSystem Role = "system"
	// RoleUser is a message from the student or orchestrator.
	RoleUser Role = "user"
	// RoleAssistant is a previous reply from the model.
	RoleAssistant Role = "assistant"
)

// Message is a single chat completion message.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// Client sends a sanitized conversation to an LLM provider.
type Client interface {
	Chat(ctx context.Context, messages []Message) (string, error)
}
