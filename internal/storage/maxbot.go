package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite" // регистрирует драйвер SQLite
)

var (
	// ErrNotFound возвращается, когда запись не найдена.
	ErrNotFound = errors.New("record not found")
	// CodeRegexp проверяет формат идентификатора студента SL-XXXXXX.
	CodeRegexp = regexp.MustCompile(`^SL-[A-Z0-9]{6}$`)
)

// StudentBinding связывает псевдонимный идентификатор студента с аккаунтом MAX.
type StudentBinding struct {
	StudentCode string    `json:"student_code"`
	MaxUserID   int64     `json:"max_user_id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

// MaxBotStore — репозиторий SQLite-базы MAX-бота.
type MaxBotStore struct {
	db *sql.DB
}

// OpenMaxBot открывает базу бота и создаёт таблицу идентификаторов.
func OpenMaxBot(dbPath string) (*MaxBotStore, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open maxbot db: %w", err)
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS student_codes (
			student_code TEXT PRIMARY KEY,
			max_user_id  INTEGER NOT NULL UNIQUE,
			username     TEXT NOT NULL DEFAULT '',
			display_name TEXT NOT NULL DEFAULT '',
			created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate maxbot db: %w", err)
	}
	return &MaxBotStore{db: db}, nil
}

// Close закрывает соединение с базой бота.
func (s *MaxBotStore) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("close maxbot db: %w", err)
	}
	return nil
}

// GetOrCreate возвращает существующую привязку пользователя MAX или генерирует новый код.
func (s *MaxBotStore) GetOrCreate(ctx context.Context, userID int64, username, displayName string) (*StudentBinding, error) {
	existing, err := s.GetByUserID(ctx, userID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	for range 5 {
		code, err := generateCode()
		if err != nil {
			return nil, err
		}
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO student_codes (student_code, max_user_id, username, display_name) VALUES (?, ?, ?, ?)`,
			code, userID, username, displayName)
		if err == nil {
			return s.GetByCode(ctx, code)
		}
		if isUniqueViolation(err) {
			if b, lookupErr := s.GetByUserID(ctx, userID); lookupErr == nil {
				return b, nil
			}
			continue
		}
		return nil, fmt.Errorf("insert student code: %w", err)
	}
	return nil, fmt.Errorf("could not allocate unique student code")
}

// GetByUserID ищет привязку по идентификатору пользователя MAX.
func (s *MaxBotStore) GetByUserID(ctx context.Context, userID int64) (*StudentBinding, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT student_code, max_user_id, username, display_name, created_at FROM student_codes WHERE max_user_id = ?`, userID)
	return scanBinding(row)
}

// GetByCode ищет привязку по студенческому коду.
func (s *MaxBotStore) GetByCode(ctx context.Context, code string) (*StudentBinding, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT student_code, max_user_id, username, display_name, created_at FROM student_codes WHERE student_code = ?`, code)
	return scanBinding(row)
}

// Exists проверяет, выдавался ли данный код ботом.
func (s *MaxBotStore) Exists(ctx context.Context, code string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM student_codes WHERE student_code = ?`, code).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check student code: %w", err)
	}
	return true, nil
}

func scanBinding(row *sql.Row) (*StudentBinding, error) {
	var b StudentBinding
	err := row.Scan(&b.StudentCode, &b.MaxUserID, &b.Username, &b.DisplayName, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan student binding: %w", err)
	}
	return &b, nil
}

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func generateCode() (string, error) {
	buf := make([]byte, 6)
	for i := range buf {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		if err != nil {
			return "", fmt.Errorf("generate random code: %w", err)
		}
		buf[i] = codeAlphabet[n.Int64()]
	}
	return "SL-" + string(buf), nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "constraint failed")
}
