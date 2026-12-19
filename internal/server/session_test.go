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
	)
	exp := time.Now().Add(time.Hour)

	token, err := sealLLMCredentials(secret, "openai", apiKey, exp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(token, apiKey) {
		t.Fatal("sealed cookie contains plaintext API key")
	}

	provider, gotKey, err := openLLMCredentials(secret, token)
	if err != nil {
		t.Fatal(err)
	}
	if provider != "openai" || gotKey != apiKey {
		t.Fatalf("round-trip mismatch: provider=%q key=%q", provider, gotKey)
	}

	t.Run("wrong secret", func(t *testing.T) {
		if _, _, err := openLLMCredentials("other-secret", token); err == nil {
			t.Fatal("expected error with wrong secret")
		}
	})

	t.Run("tampered ciphertext", func(t *testing.T) {
		tampered := token[:len(token)-2] + "AA"
		if _, _, err := openLLMCredentials(secret, tampered); err == nil {
			t.Fatal("expected error for tampered token")
		}
	})

	t.Run("garbage token", func(t *testing.T) {
		for _, bad := range []string{"", "not-base64!!!", "AAAA"} {
			if _, _, err := openLLMCredentials(secret, bad); err == nil {
				t.Fatalf("expected error for %q", bad)
			}
		}
	})

	t.Run("expired", func(t *testing.T) {
		expired, err := sealLLMCredentials(secret, "openai", apiKey, time.Now().Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := openLLMCredentials(secret, expired); err == nil {
			t.Fatal("expected error for expired token")
		}
	})
}
