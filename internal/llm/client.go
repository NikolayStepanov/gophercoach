package llm

import (
	"context"
	"fmt"

	"socratlab/internal/config"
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

// New creates an LLM client for the provider configured in cfg.
func New(cfg *config.Config) (Client, error) {
	switch cfg.LLMProvider {
	case "", "mock":
		return &MockClient{}, nil
	case "openai":
		if cfg.OpenAIAPIKey == "" {
			return nil, fmt.Errorf("OPENAI_API_KEY is required for openai provider")
		}
		return NewOpenAIClient(cfg.OpenAIBaseURL, cfg.OpenAIAPIKey, cfg.OpenAIModel, nil), nil
	case "gigachat":
		if cfg.GigaChatAuthKey == "" {
			return nil, fmt.Errorf("GIGACHAT_AUTH_KEY is required for gigachat provider")
		}
		return NewGigaChatClient(GigaChatOptions{
			AuthKey:    cfg.GigaChatAuthKey,
			Scope:      cfg.GigaChatScope,
			Model:      cfg.GigaChatModel,
			BaseURL:    cfg.GigaChatBaseURL,
			AuthURL:    cfg.GigaChatAuthURL,
			CACertPath: cfg.GigaChatCACert,
		})
	default:
		return nil, fmt.Errorf("unknown LLM_PROVIDER %q", cfg.LLMProvider)
	}
}
