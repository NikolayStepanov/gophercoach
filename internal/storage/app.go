package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gophercoach/internal/runner"
)

// Attempt — одна попытка отправки решения студентом.
type Attempt struct {
	ID           int64                 `json:"id"`
	StudentCode  string                `json:"student_code"`
	TaskID       string                `json:"task_id"`
	Code         string                `json:"code"`
	Status       runner.Status         `json:"status"`
	PassedTests  int                   `json:"passed_tests"`
	TotalTests   int                   `json:"total_tests"`
	Output       string                `json:"output,omitempty"`
	LintWarnings []runner.LintWarning  `json:"lint_warnings,omitempty"`
	Details      runner.AttemptDetails `json:"details,omitzero"`
	CreatedAt    time.Time             `json:"created_at"`
}

// AttemptUpdate — финальные данные попытки после завершения проверки.
type AttemptUpdate struct {
	Status       runner.Status
	PassedTests  int
	TotalTests   int
	Output       string
	LintWarnings []runner.LintWarning
	Details      runner.AttemptDetails
}

// ChatMessage — сообщение студента или ответ агента в истории диалога.
type ChatMessage struct {
	ID          int64     `json:"id"`
	StudentCode string    `json:"student_code"`
	TaskID      string    `json:"task_id"`
	AttemptID   int64     `json:"attempt_id,omitempty"`
	Role        string    `json:"role"`
	AgentRole   string    `json:"agent_role"`
	Content     string    `json:"content"`
	CreatedAt   time.Time `json:"created_at"`
}

// ComprehensionRecord — один завершённый обмен «вопрос — ответ — оценка».
type ComprehensionRecord struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
	Feedback string `json:"feedback"`
}

// DialogState хранит прогресс подсказок и состояние контроля понимания.
type DialogState struct {
	StudentCode            string                `json:"student_code"`
	TaskID                 string                `json:"task_id"`
	HintLevel              int                   `json:"hint_level"`
	ConsecutiveFailures    int                   `json:"consecutive_failures"`
	PendingComprehension   bool                  `json:"pending_comprehension"`
	ComprehensionQuestion  string                `json:"comprehension_question,omitempty"`
	ComprehensionAnswer    string                `json:"comprehension_answer,omitempty"`
	ComprehensionFeedback  string                `json:"comprehension_feedback,omitempty"`
	ComprehensionQuestions []string              `json:"comprehension_questions,omitempty"`
	ComprehensionHistory   []ComprehensionRecord `json:"comprehension_history,omitempty"`
}

// StudentSummary — сводка прогресса студента по лабораторной работе.
type StudentSummary struct {
	StudentCode string    `json:"student_code"`
	TaskID      string    `json:"task_id"`
	Status      string    `json:"status"`
	Attempts    int       `json:"attempts"`
	PassedTests int       `json:"passed_tests"`
	TotalTests  int       `json:"total_tests"`
	Grade       string    `json:"grade,omitempty"`
	Comment     string    `json:"comment,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Store — репозиторий основной SQLite-базы приложения.
type Store struct {
	db *sql.DB
}

// OpenApp открывает (или создаёт) основную базу данных и применяет миграции.
func OpenApp(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("open app db: %w", err)
	}
	if err := migrateApp(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func migrateApp(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS students (
			student_code TEXT PRIMARY KEY,
			created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS attempts (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			student_code  TEXT NOT NULL REFERENCES students(student_code),
			lab_id        TEXT NOT NULL,
			code          TEXT NOT NULL,
			status        TEXT NOT NULL,
			passed_tests  INTEGER NOT NULL DEFAULT 0,
			total_tests   INTEGER NOT NULL DEFAULT 0,
			output        TEXT NOT NULL DEFAULT '',
			lint_warnings TEXT NOT NULL DEFAULT '[]',
			created_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_attempts_student_lab ON attempts(student_code, lab_id, id)`,
		`CREATE TABLE IF NOT EXISTS messages (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			student_code TEXT NOT NULL REFERENCES students(student_code),
			lab_id       TEXT NOT NULL,
			attempt_id   INTEGER NOT NULL DEFAULT 0,
			role         TEXT NOT NULL,
			agent_role   TEXT NOT NULL DEFAULT '',
			content      TEXT NOT NULL,
			created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_student_lab ON messages(student_code, lab_id, id)`,
		`CREATE TABLE IF NOT EXISTS dialog_states (
			student_code           TEXT NOT NULL REFERENCES students(student_code),
			lab_id                 TEXT NOT NULL,
			hint_level             INTEGER NOT NULL DEFAULT 1,
			consecutive_failures   INTEGER NOT NULL DEFAULT 0,
			pending_comprehension  INTEGER NOT NULL DEFAULT 0,
			comprehension_question TEXT NOT NULL DEFAULT '',
			comprehension_answer   TEXT NOT NULL DEFAULT '',
			comprehension_feedback TEXT NOT NULL DEFAULT '',
			grade                  TEXT NOT NULL DEFAULT '',
			teacher_comment        TEXT NOT NULL DEFAULT '',
			graded_at              TIMESTAMP,
			updated_at             TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (student_code, lab_id)
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate app db: %w", err)
		}
	}
	if err := addColumnIfMissing(db, "attempts", "details", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("migrate app db: %w", err)
	}
	for _, column := range []struct {
		name string
		ddl  string
	}{
		{name: "comprehension_questions", ddl: "TEXT NOT NULL DEFAULT '[]'"},
		{name: "comprehension_history", ddl: "TEXT NOT NULL DEFAULT '[]'"},
	} {
		if err := addColumnIfMissing(db, "dialog_states", column.name, column.ddl); err != nil {
			return fmt.Errorf("migrate app db: %w", err)
		}
	}
	return nil
}

// addColumnIfMissing добавляет колонку в таблицу, если её ещё нет.
func addColumnIfMissing(db *sql.DB, table, column, ddl string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return fmt.Errorf("inspect table %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fmt.Errorf("scan table %s columns: %w", table, err)
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate table %s columns: %w", table, err)
	}
	if _, err := db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, ddl)); err != nil {
		return fmt.Errorf("add column %s.%s: %w", table, column, err)
	}
	return nil
}

// Close закрывает соединение с базой данных.
func (s *Store) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("close app db: %w", err)
	}
	return nil
}

// EnsureStudent регистрирует студента в основной БД, если его ещё нет.
func (s *Store) EnsureStudent(ctx context.Context, code string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO students (student_code) VALUES (?)`, code)
	if err != nil {
		return fmt.Errorf("ensure student: %w", err)
	}
	return nil
}

// StudentExists проверяет наличие студента в основной БД.
func (s *Store) StudentExists(ctx context.Context, code string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM students WHERE student_code = ?`, code).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check student: %w", err)
	}
	return true, nil
}

// CreateAttempt сохраняет попытку и возвращает её идентификатор.
func (s *Store) CreateAttempt(ctx context.Context, a *Attempt) (int64, error) {
	lintJSON, err := json.Marshal(a.LintWarnings)
	if err != nil {
		return 0, fmt.Errorf("marshal lint warnings: %w", err)
	}
	if string(lintJSON) == "null" {
		lintJSON = []byte("[]")
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO attempts (student_code, lab_id, code, status, passed_tests, total_tests, output, lint_warnings)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		a.StudentCode, a.TaskID, a.Code, string(a.Status), a.PassedTests, a.TotalTests, a.Output, string(lintJSON))
	if err != nil {
		return 0, fmt.Errorf("insert attempt: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("attempt last insert id: %w", err)
	}
	return id, nil
}

// UpdateAttempt записывает финальный результат проверки попытки.
func (s *Store) UpdateAttempt(ctx context.Context, id int64, u *AttemptUpdate) error {
	lintJSON, err := json.Marshal(u.LintWarnings)
	if err != nil {
		return fmt.Errorf("marshal lint warnings: %w", err)
	}
	if string(lintJSON) == "null" {
		lintJSON = []byte("[]")
	}
	detailsJSON, err := json.Marshal(u.Details)
	if err != nil {
		return fmt.Errorf("marshal attempt details: %w", err)
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE attempts
		SET status = ?, passed_tests = ?, total_tests = ?, output = ?, lint_warnings = ?, details = ?
		WHERE id = ?`,
		string(u.Status), u.PassedTests, u.TotalTests, u.Output, string(lintJSON), string(detailsJSON), id)
	if err != nil {
		return fmt.Errorf("update attempt: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LatestAttempt возвращает последнюю попытку студента по лабораторной.
func (s *Store) LatestAttempt(ctx context.Context, studentCode, taskID string) (*Attempt, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, student_code, lab_id, code, status, passed_tests, total_tests, output, lint_warnings, details, created_at
		FROM attempts WHERE student_code = ? AND lab_id = ? ORDER BY id DESC LIMIT 1`, studentCode, taskID)
	a, err := scanAttempt(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// GetAttempt возвращает попытку по идентификатору.
func (s *Store) GetAttempt(ctx context.Context, id int64) (*Attempt, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, student_code, lab_id, code, status, passed_tests, total_tests, output, lint_warnings, details, created_at
		FROM attempts WHERE id = ?`, id)
	a, err := scanAttempt(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// ListAttempts возвращает все попытки студента в хронологическом порядке.
func (s *Store) ListAttempts(ctx context.Context, studentCode, taskID string) ([]*Attempt, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, student_code, lab_id, code, status, passed_tests, total_tests, output, lint_warnings, details, created_at
		FROM attempts WHERE student_code = ? AND lab_id = ? ORDER BY id ASC`, studentCode, taskID)
	if err != nil {
		return nil, fmt.Errorf("list attempts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []*Attempt
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attempts: %w", err)
	}
	return out, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAttempt(row rowScanner) (*Attempt, error) {
	var a Attempt
	var lintJSON, detailsJSON string
	err := row.Scan(&a.ID, &a.StudentCode, &a.TaskID, &a.Code, &a.Status, &a.PassedTests, &a.TotalTests, &a.Output, &lintJSON, &detailsJSON, &a.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("scan attempt: %w", err)
	}
	if lintJSON != "" && lintJSON != "null" {
		if err := json.Unmarshal([]byte(lintJSON), &a.LintWarnings); err != nil {
			return nil, fmt.Errorf("unmarshal lint warnings: %w", err)
		}
	}
	if detailsJSON != "" && detailsJSON != "null" {
		if err := json.Unmarshal([]byte(detailsJSON), &a.Details); err != nil {
			return nil, fmt.Errorf("unmarshal attempt details: %w", err)
		}
	}
	return &a, nil
}

// SaveMessage добавляет сообщение в историю диалога.
func (s *Store) SaveMessage(ctx context.Context, m *ChatMessage) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO messages (student_code, lab_id, attempt_id, role, agent_role, content)
		VALUES (?, ?, ?, ?, ?, ?)`,
		m.StudentCode, m.TaskID, m.AttemptID, m.Role, m.AgentRole, m.Content)
	if err != nil {
		return fmt.Errorf("save message: %w", err)
	}
	return nil
}

// ListMessages возвращает последние limit сообщений диалога в хронологическом порядке.
func (s *Store) ListMessages(ctx context.Context, studentCode, taskID string, limit int) ([]*ChatMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, student_code, lab_id, attempt_id, role, agent_role, content, created_at
		FROM (
			SELECT * FROM messages WHERE student_code = ? AND lab_id = ? ORDER BY id DESC LIMIT ?
		) ORDER BY id ASC`, studentCode, taskID, limit)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []*ChatMessage
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.StudentCode, &m.TaskID, &m.AttemptID, &m.Role, &m.AgentRole, &m.Content, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		out = append(out, &m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return out, nil
}

// GetDialogState возвращает состояние диалога или начальное состояние с уровнем подсказки 1.
func (s *Store) GetDialogState(ctx context.Context, studentCode, taskID string) (*DialogState, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT student_code, lab_id, hint_level, consecutive_failures, pending_comprehension,
		       comprehension_question, comprehension_answer, comprehension_feedback,
		       comprehension_questions, comprehension_history
		FROM dialog_states WHERE student_code = ? AND lab_id = ?`, studentCode, taskID)

	var st DialogState
	var pending int
	var questionsJSON, historyJSON string
	err := row.Scan(&st.StudentCode, &st.TaskID, &st.HintLevel, &st.ConsecutiveFailures, &pending,
		&st.ComprehensionQuestion, &st.ComprehensionAnswer, &st.ComprehensionFeedback,
		&questionsJSON, &historyJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return &DialogState{StudentCode: studentCode, TaskID: taskID, HintLevel: 1}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get dialog state: %w", err)
	}
	st.PendingComprehension = pending != 0
	if st.HintLevel < 1 {
		st.HintLevel = 1
	}
	if questionsJSON != "" && questionsJSON != "null" {
		if err := json.Unmarshal([]byte(questionsJSON), &st.ComprehensionQuestions); err != nil {
			return nil, fmt.Errorf("unmarshal comprehension questions: %w", err)
		}
	}
	if historyJSON != "" && historyJSON != "null" {
		if err := json.Unmarshal([]byte(historyJSON), &st.ComprehensionHistory); err != nil {
			return nil, fmt.Errorf("unmarshal comprehension history: %w", err)
		}
	}
	normalizeDialogState(&st)
	return &st, nil
}

// normalizeDialogState приводит состояния, сохранённые до появления истории контроля,
// к общему виду и сохраняет уже отвеченный контрольный вопрос.
func normalizeDialogState(st *DialogState) {
	if st.ComprehensionQuestions == nil {
		st.ComprehensionQuestions = []string{}
	}
	if st.ComprehensionHistory == nil {
		st.ComprehensionHistory = []ComprehensionRecord{}
	}
	legacyComplete := len(st.ComprehensionHistory) == 0 && st.ComprehensionQuestion != "" && st.ComprehensionAnswer != "" && st.ComprehensionFeedback != ""
	if legacyComplete && !hasComprehensionRecord(st.ComprehensionHistory, st.ComprehensionQuestion) {
		st.ComprehensionHistory = append(st.ComprehensionHistory, ComprehensionRecord{
			Question: st.ComprehensionQuestion,
			Answer:   st.ComprehensionAnswer,
			Feedback: st.ComprehensionFeedback,
		})
	}
	if st.PendingComprehension && st.ComprehensionQuestion != "" && !containsString(st.ComprehensionQuestions, st.ComprehensionQuestion) {
		st.ComprehensionQuestions = append([]string{st.ComprehensionQuestion}, st.ComprehensionQuestions...)
	}
}

func hasComprehensionRecord(records []ComprehensionRecord, question string) bool {
	for _, record := range records {
		if record.Question == question {
			return true
		}
	}
	return false
}

func containsString(items []string, want string) bool {
	return slices.Contains(items, want)
}

// SaveDialogState сохраняет состояние диалога.
func (s *Store) SaveDialogState(ctx context.Context, st *DialogState) error {
	pending := 0
	if st.PendingComprehension {
		pending = 1
	}
	questionsJSON, err := json.Marshal(st.ComprehensionQuestions)
	if err != nil {
		return fmt.Errorf("marshal comprehension questions: %w", err)
	}
	if string(questionsJSON) == "null" {
		questionsJSON = []byte("[]")
	}
	historyJSON, err := json.Marshal(st.ComprehensionHistory)
	if err != nil {
		return fmt.Errorf("marshal comprehension history: %w", err)
	}
	if string(historyJSON) == "null" {
		historyJSON = []byte("[]")
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO dialog_states (
			student_code, lab_id, hint_level, consecutive_failures, pending_comprehension,
			comprehension_question, comprehension_answer, comprehension_feedback,
			comprehension_questions, comprehension_history, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(student_code, lab_id) DO UPDATE SET
			hint_level = excluded.hint_level,
			consecutive_failures = excluded.consecutive_failures,
			pending_comprehension = excluded.pending_comprehension,
			comprehension_question = excluded.comprehension_question,
			comprehension_answer = excluded.comprehension_answer,
			comprehension_feedback = excluded.comprehension_feedback,
			comprehension_questions = excluded.comprehension_questions,
			comprehension_history = excluded.comprehension_history,
			updated_at = CURRENT_TIMESTAMP`,
		st.StudentCode, st.TaskID, st.HintLevel, st.ConsecutiveFailures, pending,
		st.ComprehensionQuestion, st.ComprehensionAnswer, st.ComprehensionFeedback,
		string(questionsJSON), string(historyJSON))
	if err != nil {
		return fmt.Errorf("save dialog state: %w", err)
	}
	return nil
}

// SaveGrade сохраняет оценку и комментарий преподавателя.
func (s *Store) SaveGrade(ctx context.Context, studentCode, taskID, grade, comment string) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO dialog_states (student_code, lab_id, grade, teacher_comment, graded_at, updated_at)
		VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(student_code, lab_id) DO UPDATE SET
			grade = excluded.grade,
			teacher_comment = excluded.teacher_comment,
			graded_at = CURRENT_TIMESTAMP,
			updated_at = CURRENT_TIMESTAMP`,
		studentCode, taskID, grade, comment)
	if err != nil {
		return fmt.Errorf("save grade: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetStudentSummary возвращает сводку по одному студенту.
func (s *Store) GetStudentSummary(ctx context.Context, studentCode, taskID string) (*StudentSummary, error) {
	var sum StudentSummary
	var lastStatus sql.NullString
	var lastPassed, lastTotal sql.NullInt64
	var updatedRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT s.student_code, ?,
		       (SELECT COUNT(*) FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ?),
		       (SELECT status FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ? ORDER BY a.id DESC LIMIT 1),
		       (SELECT passed_tests FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ? ORDER BY a.id DESC LIMIT 1),
		       (SELECT total_tests FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ? ORDER BY a.id DESC LIMIT 1),
		       COALESCE(d.grade, ''), COALESCE(d.teacher_comment, ''),
		       COALESCE(d.updated_at, s.created_at)
		FROM students s
		LEFT JOIN dialog_states d ON d.student_code = s.student_code AND d.lab_id = ?
		WHERE s.student_code = ?`,
		taskID, taskID, taskID, taskID, taskID, taskID, studentCode).Scan(
		&sum.StudentCode, &sum.TaskID, &sum.Attempts, &lastStatus, &lastPassed, &lastTotal,
		&sum.Grade, &sum.Comment, &updatedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get student summary: %w", err)
	}
	sum.UpdatedAt = parseSQLiteTime(updatedRaw)
	sum.Status = "not_started"
	if lastStatus.Valid {
		sum.Status = lastStatus.String
		sum.PassedTests = int(lastPassed.Int64)
		sum.TotalTests = int(lastTotal.Int64)
	}
	return &sum, nil
}

func parseSQLiteTime(raw string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339Nano, time.RFC3339} {
		if t, err := time.ParseInLocation(layout, raw, time.UTC); err == nil {
			return t
		}
	}
	return time.Now().UTC()
}

// ListStudentProgress возвращает сводки по всем зарегистрированным студентам для страницы преподавателя.
func (s *Store) ListStudentProgress(ctx context.Context, taskID string) ([]*StudentSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.student_code, ?,
		       (SELECT COUNT(*) FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ?),
		       (SELECT status FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ? ORDER BY a.id DESC LIMIT 1),
		       (SELECT passed_tests FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ? ORDER BY a.id DESC LIMIT 1),
		       (SELECT total_tests FROM attempts a WHERE a.student_code = s.student_code AND a.lab_id = ? ORDER BY a.id DESC LIMIT 1),
		       COALESCE(d.grade, ''), COALESCE(d.teacher_comment, ''),
		       COALESCE(d.updated_at, s.created_at)
		FROM students s
		LEFT JOIN dialog_states d ON d.student_code = s.student_code AND d.lab_id = ?
		ORDER BY s.student_code ASC`,
		taskID, taskID, taskID, taskID, taskID, taskID, taskID)
	if err != nil {
		return nil, fmt.Errorf("list student progress: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []*StudentSummary
	for rows.Next() {
		var sum StudentSummary
		var lastStatus sql.NullString
		var lastPassed, lastTotal sql.NullInt64
		var updatedRaw string
		if err := rows.Scan(&sum.StudentCode, &sum.TaskID, &sum.Attempts, &lastStatus, &lastPassed, &lastTotal,
			&sum.Grade, &sum.Comment, &updatedRaw); err != nil {
			return nil, fmt.Errorf("scan student progress: %w", err)
		}
		sum.UpdatedAt = parseSQLiteTime(updatedRaw)
		sum.Status = "not_started"
		if lastStatus.Valid {
			sum.Status = lastStatus.String
			sum.PassedTests = int(lastPassed.Int64)
			sum.TotalTests = int(lastTotal.Int64)
		}
		out = append(out, &sum)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate student progress: %w", err)
	}
	return out, nil
}
