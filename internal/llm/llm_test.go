package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenAIClientChat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected auth header %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"role": "assistant", "content": "Ответ модели"}},
			},
		})
	}))
	defer srv.Close()

	client := NewOpenAIClient(OpenAIOptions{
		BaseURL:    srv.URL,
		APIKey:     "test-key",
		Model:      "test-model",
		HTTPClient: srv.Client(),
	})
	got, err := client.Chat(context.Background(), []Message{{Role: RoleUser, Content: "Привет"}})
	if err != nil {
		t.Fatal(err)
	}
	if got != "Ответ модели" {
		t.Fatalf("got %q", got)
	}
}

func TestOpenAIClientApiKeyAuthScheme(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Api-Key yandex-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"role": "assistant", "content": "Ответ YandexGPT"}},
			},
		})
	}))
	defer srv.Close()

	client := NewOpenAIClient(OpenAIOptions{
		BaseURL:    srv.URL,
		APIKey:     "yandex-key",
		Model:      "yandexgpt-lite",
		AuthScheme: AuthSchemeAPIKey,
		HTTPClient: srv.Client(),
	})
	got, err := client.Chat(context.Background(), []Message{{Role: RoleUser, Content: "Привет"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "YandexGPT") {
		t.Fatalf("got %q", got)
	}
}

func TestGigaChatClientOAuthAndChat(t *testing.T) {
	var tokenCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			tokenCalls.Add(1)
			if r.Header.Get("Authorization") != "Basic abc123" {
				t.Errorf("unexpected basic auth %q", r.Header.Get("Authorization"))
			}
			_ = r.ParseForm()
			if r.Form.Get("scope") != "GIGACHAT_API_PERS" {
				t.Errorf("unexpected scope %q", r.Form.Get("scope"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "giga-token",
				"expires_at":   time.Now().Add(30 * time.Minute).UnixMilli(),
			})
		case "/chat/completions":
			if r.Header.Get("Authorization") != "Bearer giga-token" {
				t.Errorf("unexpected bearer %q", r.Header.Get("Authorization"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"role": "assistant", "content": "Ответ GigaChat"}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := NewGigaChatClient(GigaChatOptions{
		AuthKey:    "abc123",
		BaseURL:    srv.URL,
		AuthURL:    srv.URL + "/oauth",
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := client.Chat(context.Background(), []Message{{Role: RoleUser, Content: "Вопрос"}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, "GigaChat") {
			t.Fatalf("got %q", got)
		}
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("expected token to be cached (1 call), got %d calls", tokenCalls.Load())
	}
}
