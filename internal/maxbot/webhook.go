package maxbot

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	maxraw "github.com/max-messenger/max-bot-api-client-go/v2"
)

// newTrustedHTTPClient добавляет корневой сертификат Минцифры к системному пулу,
// чтобы исходящие вызовы platform-api2.max.ru проходили TLS-проверку.
func newTrustedHTTPClient(caPath string) (*http.Client, error) {
	pemBytes, err := os.ReadFile(caPath) // #nosec G304 -- путь к CA задаётся оператором через MAX_ROOT_CA_PATH, не пользовательским вводом.
	if err != nil {
		return nil, fmt.Errorf("read root CA: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if ok := pool.AppendCertsFromPEM(pemBytes); !ok {
		return nil, fmt.Errorf("no valid certificates found in %s", caPath)
	}
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		},
	}, nil
}

// secureWebhook проверяет секрет вебхука в постоянном времени: встроенная проверка
// клиента использует обычное сравнение строк (bot.go GetHandler), что даёт утечку по таймингам.
func secureWebhook(secret string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get(maxraw.SecretHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// runWebhookServer принимает обновления MAX по вебхуку, пока ctx не отменён.
func runWebhookServer(ctx context.Context, addr, secret string, handler http.HandlerFunc) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/webhook", secureWebhook(secret, handler))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("maxbot webhook server: %w", err)
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown maxbot webhook server: %w", err)
		}
		return nil
	case err := <-errCh:
		return err
	}
}
