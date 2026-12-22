package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookie = "gophercoach_session"
	teacherCookie = "gophercoach_teacher"
	llmCookie     = "gophercoach_llm"
)

type llmCookiePayload struct {
	Provider string `json:"provider"`
	APIKey   string `json:"key"`
	Model    string `json:"model,omitempty"`
	Exp      int64  `json:"exp"`
}

func signValue(secret, value string, exp time.Time) string {
	payload := fmt.Sprintf("%s|%d", value, exp.Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
}

func verifyValue(secret, token string) (string, bool) {
	encodedPayload, sigPart, ok := strings.Cut(token, ".")
	if !ok || strings.Contains(sigPart, ".") {
		return "", false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return "", false
	}
	payload := string(payloadBytes)
	value, expPart, ok := strings.CutLast(payload, "|")
	if !ok {
		return "", false
	}
	expUnix, err := strconv.ParseInt(expPart, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		return "", false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	wantSig := mac.Sum(nil)
	gotSig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil || !hmac.Equal(gotSig, wantSig) {
		return "", false
	}
	return value, true
}

func setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure включается автоматически при работе через TLS; локальный запуск идёт по HTTP.
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	setCookie(w, r, name, "", -1)
}

func newLLMCookieGCM(secret string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "gophercoach/llm-key/v1", 32)
	if err != nil {
		return nil, fmt.Errorf("derive llm cookie key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return gcm, nil
}

func sealLLMCredentials(secret, provider, apiKey, model string, exp time.Time) (string, error) {
	gcm, err := newLLMCookieGCM(secret)
	if err != nil {
		return "", err
	}
	plaintext, err := json.Marshal(llmCookiePayload{Provider: provider, APIKey: apiKey, Model: model, Exp: exp.Unix()})
	if err != nil {
		return "", fmt.Errorf("marshal llm cookie payload: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(gcm.Seal(nonce, nonce, plaintext, nil)), nil
}

func openLLMCredentials(secret, token string) (provider, apiKey, model string, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", "", "", errors.New("invalid llm cookie encoding")
	}
	gcm, err := newLLMCookieGCM(secret)
	if err != nil {
		return "", "", "", err
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return "", "", "", errors.New("llm cookie too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", "", "", errors.New("llm cookie authentication failed")
	}
	var payload llmCookiePayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return "", "", "", errors.New("invalid llm cookie payload")
	}
	if payload.Exp == 0 || time.Now().Unix() > payload.Exp {
		return "", "", "", errors.New("llm cookie expired")
	}
	return payload.Provider, payload.APIKey, payload.Model, nil
}
