package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gophercoach/internal/agent"
	"gophercoach/internal/llm"
	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

const sessionTTL = 24 * time.Hour

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) mockMode() bool {
	return s.llmFactory.DefaultProvider() == llm.ProviderMock
}

func (s *Server) defaultRealProvider() string {
	p := s.llmFactory.DefaultProvider()
	if !llm.IsProvider(p) {
		return llm.ProviderGigaChat
	}
	return p
}

func (s *Server) renderLogin(w http.ResponseWriter, status int, studentCode, provider, errMsg string) {
	if !llm.IsProvider(provider) {
		provider = s.defaultRealProvider()
	}
	w.WriteHeader(status)
	_ = s.tmpl.ExecuteTemplate(w, "login.html", map[string]any{
		"Error":       errMsg,
		"StudentCode": studentCode,
		"Provider":    provider,
		"Providers":   s.llmFactory.Presets(),
		"MockMode":    s.mockMode(),
	})
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentStudent(r); ok && (s.mockMode() || s.hasValidLLMCookie(r)) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.renderLogin(w, http.StatusOK, "", "", "")
}

// handleHelp отдаёт публичную страницу справки; авторизация не требуется,
// чтобы на неё можно было ссылаться со страницы входа.
func (s *Server) handleHelp(w http.ResponseWriter, _ *http.Request) {
	_ = s.tmpl.ExecuteTemplate(w, "help.html", nil)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.FormValue("student_code")))
	provider := llm.NormalizeProvider(r.FormValue("provider"))
	if provider == llm.ProviderMock {
		provider = s.defaultRealProvider()
	}
	if !llm.IsProvider(provider) {
		s.renderLogin(w, http.StatusBadRequest, code, "", "Неизвестный провайдер ИИ. Выберите провайдера из списка.")
		return
	}
	if !storage.CodeRegexp.MatchString(code) {
		s.renderLogin(w, http.StatusBadRequest, code, provider, "Неверный формат идентификатора. Ожидается SL-XXXXXX.")
		return
	}
	ok, err := s.verifier.Verify(r.Context(), code)
	if err != nil {
		s.renderLogin(w, http.StatusServiceUnavailable, code, provider, "Сервис идентификации временно недоступен. Убедитесь, что MAX-бот запущен.")
		return
	}
	if !ok {
		s.renderLogin(w, http.StatusForbidden, code, provider, "Идентификатор не выдан ботом MAX. Получите его командой /start.")
		return
	}

	creds := llm.Credentials{Provider: llm.ProviderMock}
	if !s.mockMode() {
		creds = llm.Credentials{
			Provider: provider,
			APIKey:   strings.TrimSpace(r.FormValue("api_key")),
			Model:    strings.TrimSpace(r.FormValue("model")),
		}
		if status, msg := s.validateStudentKey(r.Context(), creds); msg != "" {
			s.renderLogin(w, status, code, provider, msg)
			return
		}
	}

	if err := s.store.EnsureStudent(r.Context(), code); err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка сохранения студента")
		return
	}
	exp := time.Now().Add(sessionTTL)
	setCookie(w, r, sessionCookie, signValue(s.cfg.SessionSecret, code, exp), int(sessionTTL.Seconds()))
	if s.mockMode() {
		clearCookie(w, r, llmCookie)
	} else {
		sealed, sealErr := sealLLMCredentials(s.cfg.SessionSecret, creds.Provider, creds.APIKey, creds.Model, exp)
		if sealErr != nil {
			slog.Error("seal llm credentials failed", "error", sealErr)
			writeError(w, http.StatusInternalServerError, "Ошибка создания сессии")
			return
		}
		setCookie(w, r, llmCookie, sealed, int(sessionTTL.Seconds()))
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) validateStudentKey(ctx context.Context, creds llm.Credentials) (status int, msg string) {
	if err := creds.Validate(); err != nil {
		if errors.Is(err, llm.ErrMissingAPIKey) {
			return http.StatusBadRequest, "Введите ваш API-ключ для работы с ИИ-агентом."
		}
		if errors.Is(err, llm.ErrInvalidModel) {
			return http.StatusBadRequest, "Некорректное имя модели. Выберите модель из списка."
		}
		return http.StatusBadRequest, "Некорректный формат API-ключа: без пробелов и переносов строк, до 512 символов."
	}
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.llmFactory.Validate(checkCtx, creds); err != nil {
		slog.Warn("student api key validation failed", "provider", creds.Provider, "error", err)
		if errors.Is(err, llm.ErrInvalidAPIKey) {
			return http.StatusUnauthorized, "Провайдер отклонил API-ключ. Проверьте ключ и попробуйте снова."
		}
		return http.StatusBadGateway, "Не удалось проверить API-ключ у провайдера. Попробуйте ещё раз через минуту."
	}
	return http.StatusOK, ""
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	clearCookie(w, r, sessionCookie)
	clearCookie(w, r, llmCookie)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// handleProviderModels возвращает каталог моделей провайдера, доступных ключу студента.
// Эндпоинт неавторизованный (вызывается формой входа до создания сессии), ограничен
// тем же лимитом, что и вход; ключ провайдера в логи не пишется.
func (s *Server) handleProviderModels(w http.ResponseWriter, r *http.Request) {
	if s.mockMode() {
		writeError(w, http.StatusNotFound, "Каталог моделей недоступен в демонстрационном режиме")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	var req struct {
		Provider string `json:"provider"`
		APIKey   string `json:"api_key"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Некорректный запрос")
		return
	}
	creds := llm.Credentials{Provider: req.Provider, APIKey: strings.TrimSpace(req.APIKey)}
	if err := creds.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, "Некорректные данные провайдера или ключа")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	models, err := s.llmFactory.Models(ctx, creds)
	if err != nil {
		slog.Warn("provider models request failed", "provider", creds.Provider, "error", err)
		if errors.Is(err, llm.ErrInvalidAPIKey) {
			writeError(w, http.StatusUnauthorized, "Провайдер отклонил API-ключ")
			return
		}
		writeError(w, http.StatusBadGateway, "Не удалось получить каталог моделей провайдера")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

// navSection — раздел с задачами для навигации (панель преподавателя).
type navSection struct {
	Section tasks.Section
	Label   string
	Tasks   []*tasks.Task
}

func (s *Server) navSections() []navSection {
	sections := s.registry.Sections()
	out := make([]navSection, 0, len(sections))
	for _, section := range sections {
		out = append(out, navSection{
			Section: section,
			Label:   section.Label(),
			Tasks:   s.registry.ListBySection(section),
		})
	}
	return out
}

// navSectionTab — раздел верхнего уровня навигации студента (селектор в шапке).
type navSectionTab struct {
	ID     string
	Label  string
	Active bool
	Count  int
}

func (s *Server) navTabs(active tasks.Section) []navSectionTab {
	sections := s.registry.Sections()
	out := make([]navSectionTab, 0, len(sections))
	for _, section := range sections {
		out = append(out, navSectionTab{
			ID:     string(section),
			Label:  section.Label(),
			Active: section == active,
			Count:  len(s.registry.ListBySection(section)),
		})
	}
	return out
}

// resolveSection выбирает раздел по параметру запроса; без валидного ?section=
// возвращает первый раздел реестра.
func (s *Server) resolveSection(r *http.Request) tasks.Section {
	sections := s.registry.Sections()
	if len(sections) == 0 {
		return tasks.SectionLab
	}
	want := r.URL.Query().Get("section")
	for _, section := range sections {
		if string(section) == want {
			return section
		}
	}
	return sections[0]
}

// resolveTask выбирает задание по параметру запроса; без ?task= открывает
// задание по умолчанию выбранного раздела (?section=, иначе первого).
func (s *Server) resolveTask(r *http.Request) (*tasks.Task, error) {
	if taskID := r.URL.Query().Get("task"); taskID != "" {
		task, err := s.registry.Get(taskID)
		if err != nil {
			return nil, fmt.Errorf("get task: %w", err)
		}
		return task, nil
	}
	section := s.resolveSection(r)
	if def := s.registry.Default(section); def != nil {
		return def, nil
	}
	if list := s.registry.ListBySection(section); len(list) > 0 {
		return list[0], nil
	}
	if all := s.registry.List(); len(all) > 0 {
		return all[0], nil
	}
	return nil, errors.New("задания не настроены")
}

func (s *Server) handleWorkspacePage(w http.ResponseWriter, r *http.Request) {
	student, ok := s.currentStudent(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	task, err := s.resolveTask(r)
	if err != nil {
		_ = s.tmpl.ExecuteTemplate(w, "workspace.html", map[string]any{
			"StudentCode": student,
		})
		return
	}
	_ = s.tmpl.ExecuteTemplate(w, "workspace.html", map[string]any{
		"StudentCode": student,
		"Task":        task,
		"TaskHTML":    s.renderMarkdown(task.Statement),
		"NavSections": s.navTabs(task.Meta.Section),
		"NavTasks":    s.registry.ListBySection(task.Meta.Section),
	})
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	student, ok := s.requireStudentAPI(w, r)
	if !ok {
		return
	}
	taskID := r.PathValue("id")
	if _, err := s.registry.Get(taskID); err != nil {
		writeError(w, http.StatusNotFound, "Задание не найдено")
		return
	}
	attempts, err := s.store.ListAttempts(r.Context(), student, taskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка загрузки попыток")
		return
	}
	msgs, err := s.store.ListMessages(r.Context(), student, taskID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка загрузки сообщений")
		return
	}
	st, err := s.store.GetDialogState(r.Context(), student, taskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка загрузки состояния")
		return
	}
	if attempts == nil {
		attempts = []*storage.Attempt{}
	}
	messages := make([]chatMessageView, 0, len(msgs))
	for _, m := range msgs {
		view := chatMessageView{ChatMessage: m}
		if m.Role == "assistant" {
			view.ContentHTML = string(s.renderMarkdown(m.Content))
		}
		messages = append(messages, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"attempts": attempts,
		"messages": messages,
		"state":    st,
	})
}

type chatMessageView struct {
	*storage.ChatMessage
	ContentHTML string `json:"content_html,omitempty"`
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	student, client, ok := s.requireStudentLLM(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, runner.MaxCodeSize+8192)
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Некорректный запрос или превышен лимит размера")
		return
	}
	resp, err := s.orch.HandleSubmit(r.Context(), client, student, r.PathValue("id"), req.Code)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"attempt_id": resp.AttemptID,
		"status":     string(resp.Status),
	})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	student, client, ok := s.requireStudentLLM(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req struct {
		Message string `json:"message"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Некорректный запрос")
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeError(w, http.StatusBadRequest, "Сообщение не должно быть пустым")
		return
	}
	if len(req.Message) > agent.MaxChatMessageLen {
		writeError(w, http.StatusBadRequest, "Сообщение слишком длинное")
		return
	}
	resp, err := s.orch.HandleChat(r.Context(), client, student, r.PathValue("id"), req.Message)
	if err != nil {
		slog.Warn("handle chat failed", "task_id", r.PathValue("id"), "error", err)
		writeError(w, http.StatusBadGateway, "Не удалось получить ответ ИИ-агента. Попробуйте позже или войдите заново с другим ключом.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reply":      resp.Reply,
		"reply_html": s.renderMarkdown(resp.Reply),
		"agent_role": resp.AgentRole,
		"state":      resp.State,
	})
}

func (s *Server) handleTeacher(w http.ResponseWriter, r *http.Request) {
	if !s.isTeacher(r) {
		_ = s.tmpl.ExecuteTemplate(w, "teacher.html", map[string]any{"Authenticated": false})
		return
	}
	task, err := s.resolveTask(r)
	if err != nil {
		_ = s.tmpl.ExecuteTemplate(w, "teacher.html", map[string]any{
			"Authenticated": true,
			"Nav":           s.navSections(),
		})
		return
	}
	students, err := s.store.ListStudentProgress(r.Context(), task.Meta.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка загрузки студентов")
		return
	}
	data := map[string]any{
		"Authenticated": true,
		"Task":          task,
		"Nav":           s.navSections(),
		"Students":      students,
	}
	selectedCode := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("student")))
	if storage.CodeRegexp.MatchString(selectedCode) {
		attempts, err := s.store.ListAttempts(r.Context(), selectedCode, task.Meta.ID)
		if err == nil {
			sum, sumErr := s.store.GetStudentSummary(r.Context(), selectedCode, task.Meta.ID)
			if sumErr == nil {
				data["Selected"] = sum
				data["GradeInfo"] = sum
				data["Attempts"] = attempts
			}
		}
	}
	_ = s.tmpl.ExecuteTemplate(w, "teacher.html", data)
}

func (s *Server) handleTeacherLogin(w http.ResponseWriter, r *http.Request) {
	token := r.FormValue("token")
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.TeacherToken)) != 1 {
		w.WriteHeader(http.StatusForbidden)
		_ = s.tmpl.ExecuteTemplate(w, "teacher.html", map[string]any{
			"Authenticated": false,
			"Error":         "Неверный токен преподавателя.",
		})
		return
	}
	signed := signValue(s.cfg.SessionSecret, "teacher", time.Now().Add(12*time.Hour))
	setCookie(w, r, teacherCookie, signed, 43200)
	http.Redirect(w, r, "/teacher", http.StatusSeeOther)
}

func (s *Server) handleTeacherGrade(w http.ResponseWriter, r *http.Request) {
	if !s.isTeacher(r) {
		writeError(w, http.StatusForbidden, "Доступ запрещён")
		return
	}
	code := strings.ToUpper(strings.TrimSpace(r.FormValue("student_code")))
	taskID := r.FormValue("task_id")
	if !storage.CodeRegexp.MatchString(code) {
		writeError(w, http.StatusBadRequest, "Некорректный идентификатор")
		return
	}
	if err := s.store.SaveGrade(r.Context(), code, taskID, r.FormValue("grade"), r.FormValue("comment")); err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка сохранения оценки")
		return
	}
	if err := s.reports.Generate(r.Context(), code, taskID); err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка обновления отчёта")
		return
	}
	http.Redirect(w, r, "/teacher?task="+taskID+"&student="+code, http.StatusSeeOther) // #nosec G710 -- code validated by CodeRegexp
}

func (s *Server) handleInternalSummary(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Internal-Token")
	if s.cfg.InternalAPIToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.InternalAPIToken)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	code := r.PathValue("code")
	if !storage.CodeRegexp.MatchString(code) {
		writeError(w, http.StatusBadRequest, "invalid code")
		return
	}
	task, err := s.resolveTask(r)
	if err != nil {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	sum, err := s.store.GetStudentSummary(r.Context(), code, task.Meta.ID)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "student not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) currentStudent(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}
	code, ok := verifyValue(s.cfg.SessionSecret, cookie.Value)
	if !ok || !storage.CodeRegexp.MatchString(code) {
		return "", false
	}
	return code, true
}

func (s *Server) requireStudentAPI(w http.ResponseWriter, r *http.Request) (string, bool) {
	student, ok := s.currentStudent(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "Требуется вход по идентификатору студента")
		return "", false
	}
	return student, true
}

func (s *Server) hasValidLLMCookie(r *http.Request) bool {
	cookie, err := r.Cookie(llmCookie)
	if err != nil {
		return false
	}
	provider, apiKey, _, err := openLLMCredentials(s.cfg.SessionSecret, cookie.Value)
	if err != nil {
		return false
	}
	return (llm.Credentials{Provider: provider, APIKey: apiKey}).Validate() == nil
}

func (s *Server) requireStudentLLM(w http.ResponseWriter, r *http.Request) (string, llm.Client, bool) {
	student, ok := s.requireStudentAPI(w, r)
	if !ok {
		return "", nil, false
	}
	if s.mockMode() {
		client, err := s.llmFactory.Client(llm.Credentials{Provider: llm.ProviderMock})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Ошибка инициализации ИИ")
			return "", nil, false
		}
		return student, client, true
	}
	cookie, err := r.Cookie(llmCookie)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Сессия API-ключа не задана. Войдите заново.")
		return "", nil, false
	}
	provider, apiKey, model, err := openLLMCredentials(s.cfg.SessionSecret, cookie.Value)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Сессия API-ключа истекла. Войдите заново.")
		return "", nil, false
	}
	client, err := s.llmFactory.Client(llm.Credentials{Provider: provider, APIKey: apiKey, Model: model})
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Сессия API-ключа недействительна. Войдите заново.")
		return "", nil, false
	}
	return student, client, true
}

func (s *Server) isTeacher(r *http.Request) bool {
	if cookie, err := r.Cookie(teacherCookie); err == nil {
		if val, ok := verifyValue(s.cfg.SessionSecret, cookie.Value); ok && val == "teacher" {
			return true
		}
	}
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.TeacherToken)) == 1
	}
	return false
}

// handleFailedTestPart отдаёт для скачивания сырое содержимое упавшего stdio-теста:
// part = input (файл tests/N) или part = expected (файл tests/N.a). Данные берутся
// из реестра заданий, а не из урезанной записи попытки, поэтому файл полный.
func (s *Server) handleFailedTestPart(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Некорректный идентификатор попытки")
		return
	}
	attempt, err := s.store.GetAttempt(r.Context(), id)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Попытка не найдена")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Ошибка загрузки попытки")
		return
	}
	student, ok := s.currentStudent(r)
	if (!ok || student != attempt.StudentCode) && !s.isTeacher(r) {
		writeError(w, http.StatusUnauthorized, "Нет доступа к этой попытке")
		return
	}
	part := r.PathValue("part")
	if part != "input" && part != "expected" {
		writeError(w, http.StatusNotFound, "Неизвестная часть теста")
		return
	}
	if len(attempt.Details.FailedCases) == 0 {
		writeError(w, http.StatusNotFound, "У попытки нет сохранённого упавшего теста")
		return
	}
	task, err := s.registry.Get(attempt.TaskID)
	if err != nil {
		writeError(w, http.StatusNotFound, "Задание не найдено")
		return
	}
	name := attempt.Details.FailedCases[0].Name
	for _, test := range task.StdioTests {
		if test.Name != name {
			continue
		}
		body, filename := test.Input, sanitizeFilename(name)+".txt"
		if part == "expected" {
			body, filename = test.Output, sanitizeFilename(name)+".a.txt"
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		_, _ = io.WriteString(w, body)
		return
	}
	writeError(w, http.StatusNotFound, "Тест не найден в задании")
}

// sanitizeFilename оставляет в имени файла только безопасные символы.
func sanitizeFilename(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, name)
}
