package maxbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"gophercoach/internal/storage"
)

// NewInternalHandler exposes health and student code verification endpoints.
func NewInternalHandler(store *storage.MaxBotStore, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /internal/codes/{code}", func(w http.ResponseWriter, r *http.Request) {
		if token == "" || r.Header.Get("X-Internal-Token") != token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		code := r.PathValue("code")
		if !codePattern.MatchString(code) {
			http.Error(w, "invalid code format", http.StatusBadRequest)
			return
		}
		exists, err := store.Exists(r.Context(), code)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !exists {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"exists": true})
	})
	return mux
}

// RunInternalServer serves the internal API until ctx is canceled.
func RunInternalServer(ctx context.Context, addr string, store *storage.MaxBotStore, token string) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           NewInternalHandler(store, token),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("maxbot internal server: %w", err)
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown maxbot internal server: %w", err)
		}
		return nil
	case err := <-errCh:
		return err
	}
}
