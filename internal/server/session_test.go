package server

import (
	"strings"
	"testing"
	"time"
)

func TestSealOpenLLMCredentials(t *testing.T) {
	const (
		secret = "test-session-secret-with-enough-entropy"
		apiKey = "sk-proj-super-secret-student-key-1234567890"
		model  = "gpt://folder-a/yandexgpt-5.1/latest"
	)
	exp := time.Now().Add(time.Hour)

	token, err := sealLLMCredentials(secret, "yandex", apiKey, model, exp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(token, apiKey) || strings.Contains(token, model) {
		t.Fatal("sealed cookie contains plaintext secrets")
	}

	provider, gotKey, gotModel, err := openLLMCredentials(secret, token)
	if err != nil {
		t.Fatal(err)
	}
	if provider != "yandex" || gotKey != apiKey || gotModel != model {
		t.Fatalf("round-trip mismatch: provider=%q key=%q model=%q", provider, gotKey, gotModel)
	}

	t.Run("legacy cookie without model", func(t *testing.T) {
		// Cookie, выданная старой версией без поля model (omitempty даёт тот же формат).
		legacy, err := sealLLMCredentials(secret, "openai", apiKey, "", exp)
		if err != nil {
			t.Fatal(err)
		}
		provider, gotKey, gotModel, err := openLLMCredentials(secret, legacy)
		if err != nil {
			t.Fatal(err)
		}
		if provider != "openai" || gotKey != apiKey || gotModel != "" {
			t.Fatalf("legacy round-trip mismatch: provider=%q key=%q model=%q", provider, gotKey, gotModel)
		}
	})

	t.Run("wrong secret", func(t *testing.T) {
		if _, _, _, err := openLLMCredentials("other-secret", token); err == nil {
			t.Fatal("expected error with wrong secret")
		}
	})

	t.Run("tampered ciphertext", func(t *testing.T) {
		tampered := token[:len(token)-2] + "AA"
		if _, _, _, err := openLLMCredentials(secret, tampered); err == nil {
			t.Fatal("expected error for tampered token")
		}
	})

	t.Run("garbage token", func(t *testing.T) {
		for _, bad := range []string{"", "not-base64!!!", "AAAA"} {
			if _, _, _, err := openLLMCredentials(secret, bad); err == nil {
				t.Fatalf("expected error for %q", bad)
			}
		}
	})

	t.Run("expired", func(t *testing.T) {
		expired, err := sealLLMCredentials(secret, "openai", apiKey, "", time.Now().Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := openLLMCredentials(secret, expired); err == nil {
			t.Fatal("expected error for expired token")
		}
	})
}
