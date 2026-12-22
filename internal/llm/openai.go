package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// OpenAIClient calls an OpenAI-compatible chat completions API.
type OpenAIClient struct {
	baseURL    string
	apiKey     string
	model      string
	authScheme string
	httpClient *http.Client

	mu           sync.Mutex
	modelChecked bool
}

// OpenAIOptions configures an OpenAI-compatible client.
type OpenAIOptions struct {
	BaseURL    string
	APIKey     string
	Model      string
	AuthScheme string // "Bearer" (по умолчанию) или "Api-Key" (Yandex AI Studio)
	HTTPClient *http.Client
}

// NewOpenAIClient creates a client for baseURL with the given API key and model.
func NewOpenAIClient(opts OpenAIOptions) *OpenAIClient {
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	authScheme := opts.AuthScheme
	if authScheme == "" {
		authScheme = "Bearer"
	}
	return &OpenAIClient{
		baseURL:    strings.TrimRight(opts.BaseURL, "/"),
		apiKey:     opts.APIKey,
		model:      opts.Model,
		authScheme: authScheme,
		httpClient: httpClient,
	}
}

type chatRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature float64   `json:"temperature"`
}

type chatResponse struct {
	Choices []struct {
		Message Message `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Chat requests a completion from the OpenAI-compatible endpoint.
func (c *OpenAIClient) Chat(ctx context.Context, messages []Message) (string, error) {
	model, err := c.resolveModel(ctx)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(chatRequest{
		Model:       model,
		Messages:    messages,
		Temperature: 0.3,
	})
	if err != nil {
		return "", fmt.Errorf("marshal openai request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create openai request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", c.authScheme+" "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("openai request: %w", redactError(err, c.apiKey))
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("read openai response: %w", err)
	}

	var parsed chatResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("decode openai response (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		if parsed.Error != nil {
			return "", fmt.Errorf("openai error (status %d): %s", resp.StatusCode, redactSecret(parsed.Error.Message, c.apiKey))
		}
		return "", fmt.Errorf("openai unexpected status %d", resp.StatusCode)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("openai returned no choices")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

// resolveModel expands a short model name into a full provider URI using the
// /models catalog of the given key. Yandex AI Studio требует URI вида
// gpt://<folder>/<model>, а folder у каждого API-ключа свой, поэтому имя
// модели разрешается по каталогу ключа. Каталог недоступен или имя не найдено —
// оригинальное имя сохраняется (часть OpenAI-совместимых API каталог не публикует).
func (c *OpenAIClient) resolveModel(ctx context.Context) (string, error) {
	if strings.Contains(c.model, "://") {
		return c.model, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.modelChecked {
		return c.model, nil
	}
	c.modelChecked = true

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/models", http.NoBody)
	if err != nil {
		return c.model, nil
	}
	req.Header.Set("Authorization", c.authScheme+" "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.model, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return c.model, nil
	}
	var catalog struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&catalog); err != nil {
		return c.model, nil
	}
	suffix := "/" + c.model
	for _, m := range catalog.Data {
		if m.ID == c.model || strings.HasSuffix(m.ID, suffix) {
			c.model = m.ID
			return c.model, nil
		}
	}
	return c.model, nil
}
