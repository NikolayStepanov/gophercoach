package server

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	_ "modernc.org/sqlite" // регистрирует драйвер SQLite для локального чтения БД бота
)

// CodeVerifier проверяет, что идентификатор студента был выдан MAX-ботом.
type CodeVerifier interface {
	Verify(ctx context.Context, code string) (bool, error)
}

// NewCodeVerifier создаёт проверку через внутренний HTTP API бота или напрямую через его SQLite-базу (режим только для чтения).
func NewCodeVerifier(maxBotURL, internalToken, localDBPath string) (CodeVerifier, error) {
	if maxBotURL != "" {
		return &httpCodeVerifier{
			baseURL: strings.TrimRight(maxBotURL, "/"),
			token:   internalToken,
			client:  &http.Client{Timeout: 5 * time.Second},
		}, nil
	}
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(3000)", localDBPath))
	if err != nil {
		return nil, fmt.Errorf("open maxbot db read-only: %w", err)
	}
	return &sqliteCodeVerifier{db: db}, nil
}

type httpCodeVerifier struct {
	baseURL string
	token   string
	client  *http.Client
}

func (v *httpCodeVerifier) Verify(ctx context.Context, code string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.baseURL+"/internal/codes/"+code, http.NoBody)
	if err != nil {
		return false, fmt.Errorf("create verify request: %w", err)
	}
	req.Header.Set("X-Internal-Token", v.token)
	resp, err := v.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("verify code via maxbot: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("maxbot verify returned status %d", resp.StatusCode)
	}
	return true, nil
}

type sqliteCodeVerifier struct {
	db *sql.DB
}

func (v *sqliteCodeVerifier) Verify(ctx context.Context, code string) (bool, error) {
	var one int
	err := v.db.QueryRowContext(ctx, `SELECT 1 FROM student_codes WHERE student_code = ?`, code).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("verify code in sqlite: %w", err)
	}
	return true, nil
}
