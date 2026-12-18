package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookie = "socratlab_session"
	teacherCookie = "socratlab_teacher"
)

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
