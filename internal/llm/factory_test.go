package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gophercoach/internal/config"
)

func TestCredentialsValidate(t *testing.T) {
	cases := []struct {
		name    string
		creds   Credentials
		wantErr error
	}{
		{"mock without key", Credentials{Provider: "mock"}, nil},
		{"missing key", Credentials{Provider: "openai"}, ErrMissingAPIKey},
		{"whitespace key", Credentials{Provider: "openai", APIKey: "sk-abc def"}, ErrInvalidAPIKey},
		{"too long", Credentials{Provider: "gigachat", APIKey: strings.Repeat("a", maxAPIKeyLen+1)}, ErrInvalidAPIKey},
		{"cloudru with key", Credentials{Provider: "cloudru", APIKey: "cloud-key"}, nil},
		{"yandex with key", Credentials{Provider: "yandex", APIKey: "yandex-key"}, nil},
		{"unknown provider", Credentials{Provider: "unknown", APIKey: "key"}, errors.New("unknown")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.creds.Validate()
			if tc.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != nil && err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestSessionFactoryCachesGigaChatClients(t *testing.T) {
	var tokenCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			tokenCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "tok-" + r.Header.Get("Authorization"),
				"expires_at":   time.Now().Add(30 * time.Minute).UnixMilli(),
			})
		case "/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": "ok"}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := NewSessionFactory(&config.Config{
		LLMProvider:     "gigachat",
		GigaChatBaseURL: srv.URL,
		GigaChatAuthURL: srv.URL + "/oauth",
	})
	ctx := context.Background()
	credsA := Credentials{Provider: "gigachat", APIKey: "key-a"}
	credsB := Credentials{Provider: "gigachat", APIKey: "key-b"}

	c1, err := f.Client(credsA)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := f.Client(credsA)
	if err != nil {
		t.Fatal(err)
	}
	c3, err := f.Client(credsB)
	if err != nil {
		t.Fatal(err)
	}
	if c1 != c2 {
		t.Fatal("expected same cached client for identical credentials")
	}
	if c1 == c3 {
		t.Fatal("different keys must not share a client")
	}

	for _, c := range []Client{c1, c2, c3} {
		if _, err := c.Chat(ctx, []Message{{Role: RoleUser, Content: "hi"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Validate(ctx, credsA); err != nil {
		t.Fatal(err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected 1 OAuth call per distinct key (2 total), got %d", tokenCalls.Load())
	}
}

func TestSessionFactoryValidateOpenAI(t *testing.T) {
	const secretKey = "sk-or-v1-super-secret-key-abcdef1234567890"
	var mode atomic.Value
	mode.Store("ok")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		switch mode.Load().(string) {
		case "ok":
			if r.Header.Get("Authorization") != "Bearer "+secretKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
		case "no_models":
			http.NotFound(w, r)
		case "reject_echo":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("invalid key: " + secretKey))
		case "server_error_echo":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream failure for " + secretKey))
		}
	}))
	defer srv.Close()

	f := NewSessionFactory(&config.Config{LLMProvider: "openai", OpenAIBaseURL: srv.URL})
	ctx := context.Background()
	creds := Credentials{Provider: "openai", APIKey: secretKey}

	if err := f.Validate(ctx, creds); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}

	mode.Store("no_models")
	if err := f.Validate(ctx, creds); err != nil {
		t.Fatalf("404 /models should be tolerated: %v", err)
	}

	mode.Store("reject_echo")
	err := f.Validate(ctx, creds)
	if !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("expected ErrInvalidAPIKey, got %v", err)
	}
	if strings.Contains(err.Error(), secretKey) {
		t.Fatalf("API key leaked in error: %v", err)
	}

	mode.Store("server_error_echo")
	err = f.Validate(ctx, creds)
	if err == nil {
		t.Fatal("expected error on 500")
	}
	if strings.Contains(err.Error(), secretKey) {
		t.Fatalf("API key leaked in 500 error: %v", err)
	}
}

func TestSessionFactoryModelsCatalog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Api-Key yandex-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"id": "gpt://folder-a/yandexgpt/latest"},
				{"id": "gpt://folder-a/yandexgpt-5.1/latest"},
				{"id": "emb://folder-a/text-search-query/latest"},
			},
		})
	}))
	defer srv.Close()

	f := NewSessionFactory(&config.Config{
		LLMProvider:   "gigachat",
		YandexBaseURL: srv.URL,
		YandexModel:   "yandexgpt/latest",
	})
	models, err := f.Models(context.Background(), Credentials{Provider: "yandex", APIKey: "yandex-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("emb:// models must be filtered, got %d entries", len(models))
	}
	if models[0].ID != "gpt://folder-a/yandexgpt/latest" || models[0].Label != "yandexgpt" {
		t.Fatalf("unexpected first model: %+v", models[0])
	}
	if models[1].Label != "yandexgpt-5.1" {
		t.Fatalf("unexpected label: %+v", models[1])
	}

	if _, err := f.Models(context.Background(), Credentials{Provider: "yandex", APIKey: "wrong"}); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("expected ErrInvalidAPIKey for rejected key, got %v", err)
	}
}

func TestSessionFactorySeparatesClientsByModel(t *testing.T) {
	f := NewSessionFactory(&config.Config{LLMProvider: "gigachat"})
	creds := Credentials{Provider: "yandex", APIKey: "same-key"}
	c1, err := f.Client(creds)
	if err != nil {
		t.Fatal(err)
	}
	creds.Model = "gpt://folder-a/yandexgpt-5.1/latest"
	c2, err := f.Client(creds)
	if err != nil {
		t.Fatal(err)
	}
	if c1 == c2 {
		t.Fatal("different models must not share a client")
	}
	oai, ok := c2.(*OpenAIClient)
	if !ok {
		t.Fatalf("expected *OpenAIClient, got %T", c2)
	}
	if oai.model != "gpt://folder-a/yandexgpt-5.1/latest" {
		t.Fatalf("model not passed to client: %q", oai.model)
	}
}

func TestSessionFactoryValidateYandexSendsApiKeyHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Api-Key yandex-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	f := NewSessionFactory(&config.Config{
		LLMProvider:   "gigachat",
		YandexBaseURL: srv.URL,
	})
	creds := Credentials{Provider: "yandex", APIKey: "yandex-secret"}
	if err := f.Validate(context.Background(), creds); err != nil {
		t.Fatalf("yandex key rejected: %v", err)
	}

	client, err := f.Client(creds)
	if err != nil {
		t.Fatal(err)
	}
	oai, ok := client.(*OpenAIClient)
	if !ok {
		t.Fatalf("expected *OpenAIClient, got %T", client)
	}
	if oai.authScheme != AuthSchemeAPIKey || oai.baseURL != srv.URL {
		t.Fatalf("unexpected client: scheme=%q base=%q", oai.authScheme, oai.baseURL)
	}
}
