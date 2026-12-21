package maxbot

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSecureWebhook(t *testing.T) {
	const secret = "wh-secret-123"
	called := false
	next := func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}
	handler := secureWebhook(secret, next)

	cases := []struct {
		name       string
		header     string
		wantStatus int
		wantCall   bool
	}{
		{name: "valid secret", header: secret, wantStatus: http.StatusOK, wantCall: true},
		{name: "wrong secret", header: "wh-secret-124", wantStatus: http.StatusUnauthorized},
		{name: "empty secret", header: "", wantStatus: http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			req := httptest.NewRequest(http.MethodPost, "/webhook", http.NoBody)
			if tc.header != "" {
				req.Header.Set("X-Max-Bot-Api-Secret", tc.header)
			}
			rec := httptest.NewRecorder()
			handler(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if called != tc.wantCall {
				t.Fatalf("next called = %v, want %v", called, tc.wantCall)
			}
		})
	}
}

func TestNewTrustedHTTPClient(t *testing.T) {
	t.Run("valid pem", func(t *testing.T) {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(rootCAPEM(t)) {
			t.Fatal("test CA pem is invalid")
		}
		caPath := filepath.Join(t.TempDir(), "root.pem")
		if err := os.WriteFile(caPath, rootCAPEM(t), 0o600); err != nil {
			t.Fatalf("write ca: %v", err)
		}
		client, err := newTrustedHTTPClient(caPath)
		if err != nil {
			t.Fatalf("newTrustedHTTPClient: %v", err)
		}
		transport, ok := client.Transport.(*http.Transport)
		if !ok || transport.TLSClientConfig == nil || transport.TLSClientConfig.RootCAs == nil {
			t.Fatal("client transport misses RootCAs pool")
		}
	})

	t.Run("missing file", func(t *testing.T) {
		if _, err := newTrustedHTTPClient(filepath.Join(t.TempDir(), "missing.pem")); err == nil {
			t.Fatal("expected error for missing CA file")
		}
	})

	t.Run("invalid pem", func(t *testing.T) {
		caPath := filepath.Join(t.TempDir(), "bad.pem")
		if err := os.WriteFile(caPath, []byte("not a certificate"), 0o600); err != nil {
			t.Fatalf("write ca: %v", err)
		}
		if _, err := newTrustedHTTPClient(caPath); err == nil {
			t.Fatal("expected error for invalid CA pem")
		}
	})
}

func rootCAPEM(t *testing.T) []byte {
	t.Helper()
	pemBytes, err := os.ReadFile(filepath.Join("..", "..", "configs", "certs", "russian_trusted_root_ca.pem"))
	if err != nil {
		t.Fatalf("read test CA: %v", err)
	}
	return pemBytes
}
