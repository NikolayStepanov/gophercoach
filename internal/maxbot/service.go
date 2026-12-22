package maxbot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gophercoach/internal/storage"
)

var codePattern = storage.CodeRegexp

// Service handles MAX bot commands without depending on the MAX SDK.
type Service struct {
	store         *storage.MaxBotStore
	teacherIDs    map[int64]bool
	serverURL     string
	internalToken string
	httpClient    *http.Client
}

// NewService creates a command handler for students and teachers.
func NewService(store *storage.MaxBotStore, teacherIDs map[int64]bool, serverURL, internalToken string) *Service {
	return &Service{
		store:         store,
		teacherIDs:    teacherIDs,
		serverURL:     strings.TrimRight(serverURL, "/"),
		internalToken: internalToken,
		httpClient:    &http.Client{Timeout: 10 * time.Second},
	}
}

// Handle processes a slash command and returns the reply text.
func (s *Service) Handle(ctx context.Context, userID int64, username, displayName, text string) string {
	text = strings.TrimSpace(text)
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return helpText()
	}
	cmd := strings.ToLower(fields[0])

	switch cmd {
	case "/start", "start":
		binding, err := s.store.GetOrCreate(ctx, userID, username, displayName)
		if err != nil {
			return "Не удалось создать идентификатор. Попробуйте позже."
		}
		return fmt.Sprintf(
			"Здравствуйте! Ваш идентификатор для входа в веб-приложение: %s\n\nВведите его на странице входа, чтобы приступить к лабораторной работе. Команда /id покажет идентификатор повторно.",
			binding.StudentCode,
		)
	case "/id", "id":
		binding, err := s.store.GetByUserID(ctx, userID)
		if err != nil {
			return "Идентификатор ещё не создан. Отправьте /start, чтобы получить его."
		}
		return fmt.Sprintf("Ваш идентификатор студента: %s", binding.StudentCode)
	case "/who", "who":
		if !s.teacherIDs[userID] {
			return "Команда /who доступна только преподавателю."
		}
		if len(fields) < 2 || !codePattern.MatchString(strings.ToUpper(fields[1])) {
			return "Использование: /who SL-XXXXXX"
		}
		code := strings.ToUpper(fields[1])
		binding, err := s.store.GetByCode(ctx, code)
		if err != nil {
			return fmt.Sprintf("Студент с идентификатором %s не найден.", code)
		}
		name := binding.DisplayName
		if name == "" {
			name = "не указано"
		}
		username := binding.Username
		if username != "" && !strings.HasPrefix(username, "@") {
			username = "@" + username
		}
		return fmt.Sprintf(
			"Студент %s:\n• ФИО в MAX: %s\n• Логин: %s\n• MAX user_id: %d\n• Зарегистрирован: %s",
			binding.StudentCode, name, username, binding.MaxUserID, binding.CreatedAt.Format("2006-01-02 15:04"),
		)
	case "/report", "report":
		if !s.teacherIDs[userID] {
			return "Команда /report доступна только преподавателю."
		}
		if len(fields) < 2 || !codePattern.MatchString(strings.ToUpper(fields[1])) {
			return "Использование: /report SL-XXXXXX"
		}
		return s.fetchReport(ctx, strings.ToUpper(fields[1]))
	case "/help", "help":
		return helpText()
	default:
		return "Неизвестная команда.\n\n" + helpText()
	}
}

type studentSummary struct {
	StudentCode string `json:"student_code"`
	TaskID      string `json:"task_id"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	PassedTests int    `json:"passed_tests"`
	TotalTests  int    `json:"total_tests"`
	Grade       string `json:"grade"`
	Comment     string `json:"comment"`
}

func (s *Service) fetchReport(ctx context.Context, code string) string {
	url := fmt.Sprintf("%s/api/v1/internal/students/%s/summary", s.serverURL, code)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return "Не удалось сформировать запрос отчёта."
	}
	req.Header.Set("X-Internal-Token", s.internalToken)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "Сервер проверки сейчас недоступен. Попробуйте позже."
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Sprintf("Не удалось получить отчёт для %s (код %d).", code, resp.StatusCode)
	}

	var sum studentSummary
	if err := json.NewDecoder(resp.Body).Decode(&sum); err != nil {
		return "Не удалось прочитать ответ сервера."
	}
	grade := sum.Grade
	if grade == "" {
		grade = "не выставлена"
	}
	return fmt.Sprintf(
		"Отчёт по %s (%s):\n• Статус: %s\n• Попыток: %d\n• Тестов пройдено: %d / %d\n• Оценка преподавателя: %s",
		sum.StudentCode, sum.TaskID, sum.Status, sum.Attempts, sum.PassedTests, sum.TotalTests, grade,
	)
}

func helpText() string {
	return "Доступные команды:\n/start — получить или показать свой идентификатор\n/id — показать идентификатор\n/who SL-XXXXXX — (преподаватель) узнать студента по ID\n/report SL-XXXXXX — (преподаватель) отчёт о прогрессе"
}
