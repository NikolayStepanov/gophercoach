package llm

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// GigaChatOptions configures the Sber GigaChat client.
type GigaChatOptions struct {
	AuthKey    string
	Scope      string
	Model      string
	BaseURL    string
	AuthURL    string
	CACertPath string
	HTTPClient *http.Client
}

// GigaChatClient calls the GigaChat OAuth and chat completions endpoints.
type GigaChatClient struct {
	opts       GigaChatOptions
	httpClient *http.Client

	mu          sync.Mutex
	accessToken string
	expiresAt   time.Time
}

// NewGigaChatClient creates a GigaChat client with cached OAuth tokens.
func NewGigaChatClient(opts GigaChatOptions) (*GigaChatClient, error) {
	if opts.Scope == "" {
		opts.Scope = "GIGACHAT_API_PERS"
	}
	if opts.Model == "" {
		opts.Model = "GigaChat"
	}
	if opts.BaseURL == "" {
		opts.BaseURL = "https://api.giga.chat/v1"
	}
	if opts.AuthURL == "" {
		opts.AuthURL = "https://ngw.devices.sberbank.ru:9443/api/v2/oauth"
	}

	httpClient, err := newGigaChatHTTPClient(opts)
	if err != nil {
		return nil, err
	}

	return &GigaChatClient{
		opts:       opts,
		httpClient: httpClient,
	}, nil
}

func newGigaChatHTTPClient(opts GigaChatOptions) (*http.Client, error) {
	if opts.HTTPClient != nil {
		return opts.HTTPClient, nil
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if opts.CACertPath == "" {
		return &http.Client{Timeout: 60 * time.Second, Transport: transport}, nil
	}
	pemData, err := os.ReadFile(opts.CACertPath)
	if err != nil {
		return nil, fmt.Errorf("read GigaChat CA cert: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pemData) {
		return nil, fmt.Errorf("parse GigaChat CA cert %s", opts.CACertPath)
	}
	transport.TLSClientConfig = &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS12,
	}
	return &http.Client{Timeout: 60 * time.Second, Transport: transport}, nil
}

type gigaTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresAt   int64  `json:"expires_at"`
}

func (c *GigaChatClient) token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.accessToken != "" && time.Now().Add(60*time.Second).Before(c.expiresAt) {
		return c.accessToken, nil
	}

	form := url.Values{"scope": {c.opts.Scope}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.opts.AuthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("create GigaChat oauth request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Basic "+c.opts.AuthKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("GigaChat oauth request: %w", redactError(err, c.opts.AuthKey))
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read GigaChat oauth response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GigaChat oauth failed (status %d): %s", resp.StatusCode, redactSecret(truncate(string(raw), 300), c.opts.AuthKey))
	}

	var tok gigaTokenResponse
	if err := json.Unmarshal(raw, &tok); err != nil {
		return "", fmt.Errorf("decode GigaChat oauth response: %w", err)
	}
	if tok.AccessToken == "" {
		return "", fmt.Errorf("GigaChat oauth returned empty access_token")
	}

	expiresAt := time.UnixMilli(tok.ExpiresAt)
	if tok.ExpiresAt == 0 {
		expiresAt = time.Now().Add(25 * time.Minute)
	}
	c.accessToken = tok.AccessToken
	c.expiresAt = expiresAt
	return c.accessToken, nil
}

// Chat requests a completion from GigaChat.
func (c *GigaChatClient) Chat(ctx context.Context, messages []Message) (string, error) {
	token, err := c.token(ctx)
	if err != nil {
		return "", err
	}

	body, err := json.Marshal(chatRequest{
		Model:       c.opts.Model,
		Messages:    messages,
		Temperature: 0.3,
	})
	if err != nil {
		return "", fmt.Errorf("marshal GigaChat request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.opts.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create GigaChat chat request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("GigaChat chat request: %w", redactError(err, token))
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("read GigaChat chat response: %w", err)
	}

	var parsed chatResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("decode GigaChat chat response (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GigaChat chat error (status %d): %s", resp.StatusCode, redactSecret(truncate(string(raw), 300), token))
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("GigaChat returned no choices")
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}
