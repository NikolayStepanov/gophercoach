package llm

import (
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"gophercoach/internal/config"
)

// Supported LLM provider identifiers.
const (
	ProviderMock     = "mock"
	ProviderGigaChat = "gigachat"
	ProviderCloudRU  = "cloudru"
	ProviderYandex   = "yandex"
	ProviderOpenAI   = "openai"

	// AuthSchemeBearer — стандартная авторизация OpenAI-совместимых API.
	AuthSchemeBearer = "Bearer"
	// AuthSchemeAPIKey — авторизация заголовком "Authorization: Api-Key <key>" (Yandex AI Studio).
	AuthSchemeAPIKey = "Api-Key"

	maxAPIKeyLen     = 512
	maxCachedClients = 256
	clientCacheTTL   = 24 * time.Hour
)

// Errors returned by credential validation and provider key checks.
var (
	ErrInvalidAPIKey = errors.New("invalid API key")
	ErrMissingAPIKey = errors.New("API key is required")
)

// Credentials identifies the LLM provider and per-session secret key of a student.
type Credentials struct {
	Provider string
	APIKey   string
}

// ProviderPreset describes a selectable real LLM provider on the login page.
type ProviderPreset struct {
	ID      string
	Title   string
	BaseURL string
	Model   string
	Auth    string // схема авторизации OpenAI-совместимых API; пусто для GigaChat (свой OAuth)
}

type cacheEntry struct {
	key      [32]byte
	client   Client
	lastUsed time.Time
}

// SessionFactory creates and caches per-session LLM clients without persisting API keys.
type SessionFactory struct {
	cfg        *config.Config
	httpClient *http.Client

	mu      sync.Mutex
	entries map[[32]byte]*list.Element
	lru     *list.List
}

// NewSessionFactory creates a factory configured with server-wide provider endpoints and models.
func NewSessionFactory(cfg *config.Config) *SessionFactory {
	return &SessionFactory{
		cfg:     cfg,
		entries: make(map[[32]byte]*list.Element),
		lru:     list.New(),
	}
}

// SetHTTPClient overrides the HTTP client used by newly created provider clients (for tests).
func (f *SessionFactory) SetHTTPClient(c *http.Client) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.httpClient = c
}

// DefaultProvider returns the provider selected in server configuration.
func (f *SessionFactory) DefaultProvider() string {
	return NormalizeProvider(f.cfg.LLMProvider)
}

// NormalizeProvider canonicalizes a provider name.
func NormalizeProvider(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "" {
		return ProviderMock
	}
	return p
}

// IsProvider reports whether p is a known real (non-mock) provider.
func IsProvider(p string) bool {
	switch NormalizeProvider(p) {
	case ProviderGigaChat, ProviderCloudRU, ProviderYandex, ProviderOpenAI:
		return true
	}
	return false
}

// Presets returns the selectable real providers for the login page.
func (f *SessionFactory) Presets() []ProviderPreset {
	return []ProviderPreset{
		{ID: ProviderGigaChat, Title: "GigaChat (Сбер)", BaseURL: f.cfg.GigaChatBaseURL, Model: f.cfg.GigaChatModel},
		{ID: ProviderCloudRU, Title: "Cloud.ru Foundation Models", BaseURL: f.cfg.CloudRUBaseURL, Model: f.cfg.CloudRUModel, Auth: AuthSchemeBearer},
		{ID: ProviderYandex, Title: "Yandex AI Studio", BaseURL: f.cfg.YandexBaseURL, Model: f.cfg.YandexModel, Auth: AuthSchemeAPIKey},
		{ID: ProviderOpenAI, Title: "OpenAI / OpenRouter / DeepSeek", BaseURL: f.cfg.OpenAIBaseURL, Model: f.cfg.OpenAIModel, Auth: AuthSchemeBearer},
	}
}

func (f *SessionFactory) preset(id string) (ProviderPreset, bool) {
	id = NormalizeProvider(id)
	for _, p := range f.Presets() {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderPreset{}, false
}

// Validate checks credential format without calling external APIs.
func (c Credentials) Validate() error {
	if NormalizeProvider(c.Provider) == ProviderMock {
		return nil
	}
	key := strings.TrimSpace(c.APIKey)
	if key == "" {
		return ErrMissingAPIKey
	}
	if !IsProvider(c.Provider) {
		return fmt.Errorf("unknown LLM provider %q", c.Provider)
	}
	if len(key) > maxAPIKeyLen || strings.IndexFunc(key, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return ErrInvalidAPIKey
	}
	return nil
}

// Client returns a cached or newly created client for the given credentials.
func (f *SessionFactory) Client(creds Credentials) (Client, error) {
	creds.Provider = NormalizeProvider(creds.Provider)
	if err := creds.Validate(); err != nil {
		return nil, err
	}
	if creds.Provider == ProviderMock {
		return &MockClient{}, nil
	}

	cacheKey := sha256.Sum256([]byte(creds.Provider + "\x00" + creds.APIKey))
	now := time.Now()

	f.mu.Lock()
	defer f.mu.Unlock()

	if el, ok := f.entries[cacheKey]; ok {
		entry := el.Value.(*cacheEntry)
		if now.Sub(entry.lastUsed) < clientCacheTTL {
			entry.lastUsed = now
			f.lru.MoveToFront(el)
			return entry.client, nil
		}
		f.removeElement(el)
	}

	client, err := f.buildClient(creds)
	if err != nil {
		return nil, err
	}
	for len(f.entries) >= maxCachedClients {
		oldest := f.lru.Back()
		if oldest == nil {
			break
		}
		f.removeElement(oldest)
	}
	el := f.lru.PushFront(&cacheEntry{key: cacheKey, client: client, lastUsed: now})
	f.entries[cacheKey] = el
	return client, nil
}

func (f *SessionFactory) removeElement(el *list.Element) {
	entry := el.Value.(*cacheEntry)
	delete(f.entries, entry.key)
	f.lru.Remove(el)
}

func (f *SessionFactory) buildClient(creds Credentials) (Client, error) {
	if creds.Provider == ProviderGigaChat {
		return NewGigaChatClient(GigaChatOptions{
			AuthKey:    creds.APIKey,
			Scope:      f.cfg.GigaChatScope,
			Model:      f.cfg.GigaChatModel,
			BaseURL:    f.cfg.GigaChatBaseURL,
			AuthURL:    f.cfg.GigaChatAuthURL,
			CACertPath: f.cfg.GigaChatCACert,
			HTTPClient: f.httpClient,
		})
	}
	preset, ok := f.preset(creds.Provider)
	if !ok {
		return nil, fmt.Errorf("unknown LLM provider %q", creds.Provider)
	}
	return NewOpenAIClient(OpenAIOptions{
		BaseURL:    preset.BaseURL,
		APIKey:     creds.APIKey,
		Model:      preset.Model,
		AuthScheme: preset.Auth,
		HTTPClient: f.httpClient,
	}), nil
}

// Validate verifies the API key against the provider without running a chat completion.
func (f *SessionFactory) Validate(ctx context.Context, creds Credentials) error {
	creds.Provider = NormalizeProvider(creds.Provider)
	if err := creds.Validate(); err != nil {
		return err
	}
	if creds.Provider == ProviderMock {
		return nil
	}
	client, err := f.Client(creds)
	if err != nil {
		return err
	}

	switch creds.Provider {
	case ProviderGigaChat:
		gc, ok := client.(*GigaChatClient)
		if !ok {
			return errors.New("unexpected GigaChat client type")
		}
		if _, err := gc.token(ctx); err != nil {
			return classifyProviderError(err, creds.APIKey)
		}
		return nil
	default:
		return f.validateOpenAIKey(ctx, creds)
	}
}

func (f *SessionFactory) validateOpenAIKey(ctx context.Context, creds Credentials) error {
	preset, ok := f.preset(creds.Provider)
	if !ok {
		return fmt.Errorf("unknown LLM provider %q", creds.Provider)
	}
	baseURL := strings.TrimRight(preset.BaseURL, "/")
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", http.NoBody)
	if err != nil {
		return fmt.Errorf("create openai models request: %w", err)
	}
	authScheme := preset.Auth
	if authScheme == "" {
		authScheme = AuthSchemeBearer
	}
	req.Header.Set("Authorization", authScheme+" "+creds.APIKey)
	req.Header.Set("Accept", "application/json")

	httpClient := f.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("openai models request: %w", redactError(err, creds.APIKey))
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrInvalidAPIKey
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		// Некоторые OpenAI-совместимые прокси (vLLM) не реализуют GET /models.
		return nil
	default:
		return fmt.Errorf("openai models check failed (status %d)", resp.StatusCode)
	}
}

func classifyProviderError(err error, apiKey string) error {
	msg := redactSecret(err.Error(), apiKey)
	if strings.Contains(msg, "status 401") || strings.Contains(msg, "status 403") || strings.Contains(msg, "status 400") {
		return fmt.Errorf("%w: %s", ErrInvalidAPIKey, msg)
	}
	return errors.New(msg)
}

func redactError(err error, apiKey string) error {
	return errors.New(redactSecret(err.Error(), apiKey))
}

func redactSecret(msg, secret string) string {
	if secret == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "[REDACTED]")
}
