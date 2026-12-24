package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"gophercoach/internal/llm"
	"gophercoach/internal/privacy"
	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

// MaxChatMessageLen ограничивает длину одного сообщения студента в чате.
const MaxChatMessageLen = 8000

// defaultSubmitTimeout ограничивает общее время фоновой проверки посылки с ответом агента.
const defaultSubmitTimeout = 5 * time.Minute

// Orchestrator маршрутизирует запросы студента между проверкой кода и учебными агентами.
type Orchestrator struct {
	store          *storage.Store
	runner         runner.Runner
	registry       *tasks.Registry
	guard          *Guardrail
	onReportUpdate func(ctx context.Context, studentCode, taskID string)
	submitMu       sync.Map // map[string]*sync.Mutex — сериализация посылок одного студента по одной задаче
}

// ChatResponse — ответ оркестратора на сообщение в чате.
type ChatResponse struct {
	Reply     string               `json:"reply"`
	AgentRole string               `json:"agent_role"`
	State     *storage.DialogState `json:"state"`
}

// SubmitResponse — подтверждение приёма посылки; проверка завершается в фоновом режиме.
type SubmitResponse struct {
	AttemptID int64         `json:"attempt_id"`
	Status    runner.Status `json:"status"`
}

// NewOrchestrator собирает оркестратор с общим фильтром утечек и колбэком обновления отчёта.
func NewOrchestrator(
	store *storage.Store, r runner.Runner, registry *tasks.Registry,
	onReportUpdate func(ctx context.Context, studentCode, taskID string),
) *Orchestrator {
	return &Orchestrator{
		store:          store,
		runner:         r,
		registry:       registry,
		guard:          NewGuardrail(registry),
		onReportUpdate: onReportUpdate,
	}
}

// HandleChat обрабатывает сообщение студента через LLM-клиент его сессии.
func (o *Orchestrator) HandleChat(ctx context.Context, client llm.Client, studentCode, taskID, text string) (*ChatResponse, error) {
	if client == nil {
		return nil, errors.New("LLM client is required")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("сообщение не должно быть пустым")
	}
	if len(text) > MaxChatMessageLen {
		return nil, fmt.Errorf("сообщение слишком длинное (максимум %d символов)", MaxChatMessageLen)
	}
	task, err := o.registry.Get(taskID)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	if err = o.store.EnsureStudent(ctx, studentCode); err != nil {
		return nil, fmt.Errorf("ensure student: %w", err)
	}
	if err = o.store.SaveMessage(ctx, &storage.ChatMessage{
		StudentCode: studentCode,
		TaskID:      taskID,
		Role:        "user",
		AgentRole:   "user",
		Content:     text,
	}); err != nil {
		return nil, fmt.Errorf("save user message: %w", err)
	}

	state, err := o.store.GetDialogState(ctx, studentCode, taskID)
	if err != nil {
		return nil, fmt.Errorf("get dialog state: %w", err)
	}

	if state.PendingComprehension {
		return o.handleComprehensionAnswer(ctx, client, studentCode, taskID, task, state, text)
	}

	reply, agentRole, err := o.routeChat(ctx, client, studentCode, taskID, task, state, text)
	if err != nil {
		return nil, err
	}

	if err := o.saveAssistant(ctx, studentCode, taskID, 0, agentRole, reply); err != nil {
		return nil, err
	}
	o.notifyReport(ctx, studentCode, taskID)
	return &ChatResponse{Reply: reply, AgentRole: agentRole, State: state}, nil
}

func (o *Orchestrator) handleComprehensionAnswer(
	ctx context.Context, client llm.Client, studentCode, taskID string, task *tasks.Task, state *storage.DialogState, text string,
) (*ChatResponse, error) {
	comp := NewComprehensionAgent(client, o.guard)
	question := state.ComprehensionQuestion
	if question == "" {
		question = nextComprehensionQuestion(state)
	}
	feedback, err := comp.EvaluateAnswer(ctx, task, question, text)
	if err != nil {
		return nil, fmt.Errorf("evaluate comprehension: %w", err)
	}

	state.PendingComprehension = false
	state.ComprehensionAnswer = text
	state.ComprehensionFeedback = feedback
	if question != "" {
		state.ComprehensionHistory = append(state.ComprehensionHistory, storage.ComprehensionRecord{
			Question: question,
			Answer:   text,
			Feedback: feedback,
		})
	}
	code := ""
	if attempt, attemptErr := o.store.LatestAttempt(ctx, studentCode, taskID); attemptErr == nil {
		code = attempt.Code
	}
	if err := o.ensureComprehensionQuestions(ctx, comp, task, code, state); err != nil {
		return nil, fmt.Errorf("prepare next comprehension question: %w", err)
	}

	reply := feedback
	if len(state.ComprehensionHistory) >= MaxComprehensionQuestions {
		reply += fmt.Sprintf("\n\nКонтроль понимания завершён: отвечено на %d из %d вопросов.", MaxComprehensionQuestions, MaxComprehensionQuestions)
	} else if next := nextComprehensionQuestion(state); next != "" {
		state.PendingComprehension = true
		state.ComprehensionQuestion = next
		reply += fmt.Sprintf("\n\n**Вопрос %d из %d:**\n%s", len(state.ComprehensionHistory)+1, MaxComprehensionQuestions, next)
	}
	if err := o.store.SaveDialogState(ctx, state); err != nil {
		return nil, fmt.Errorf("save dialog state: %w", err)
	}
	if err := o.saveAssistant(ctx, studentCode, taskID, 0, "comprehension", reply); err != nil {
		return nil, err
	}
	o.notifyReport(ctx, studentCode, taskID)
	return &ChatResponse{Reply: reply, AgentRole: "comprehension", State: state}, nil
}

func nextComprehensionQuestion(state *storage.DialogState) string {
	index := len(state.ComprehensionHistory)
	if index >= len(state.ComprehensionQuestions) {
		return ""
	}
	return state.ComprehensionQuestions[index]
}

func (o *Orchestrator) ensureComprehensionQuestions(
	ctx context.Context, comp *ComprehensionAgent, task *tasks.Task, code string, state *storage.DialogState,
) error {
	if len(state.ComprehensionHistory) >= MaxComprehensionQuestions || len(state.ComprehensionQuestions) >= MaxComprehensionQuestions {
		return nil
	}
	questions, err := comp.AskQuestions(ctx, task, code, MaxComprehensionQuestions-len(state.ComprehensionQuestions))
	if err != nil {
		return err
	}
	for _, question := range questions {
		if len(state.ComprehensionQuestions) >= MaxComprehensionQuestions {
			break
		}
		if containsQuestion(state.ComprehensionQuestions, question) || hasAnsweredQuestion(state.ComprehensionHistory, question) {
			continue
		}
		state.ComprehensionQuestions = append(state.ComprehensionQuestions, question)
	}
	if len(state.ComprehensionQuestions) == 0 {
		return errors.New("comprehension model returned no questions")
	}
	return nil
}

func hasAnsweredQuestion(records []storage.ComprehensionRecord, question string) bool {
	for _, record := range records {
		if strings.EqualFold(strings.TrimSpace(record.Question), strings.TrimSpace(question)) {
			return true
		}
	}
	return false
}

func (o *Orchestrator) routeChat(
	ctx context.Context, client llm.Client, studentCode, taskID string, task *tasks.Task, state *storage.DialogState, text string,
) (reply, agentRole string, err error) {
	tutor := NewTutorAgent(client, o.guard)
	switch o.classify(ctx, client, text) {
	case "code_request":
		reply, err = tutor.Answer(ctx, task, nil, "Студент просит дать готовый код решения («"+text+"»). Вежливо откажись выдавать код и задай один наводящий вопрос по сути задания.")
		if err != nil {
			return "", "", fmt.Errorf("tutor refuse code: %w", err)
		}
		return reply, "tutor", nil
	case "hint":
		return o.routeHint(ctx, client, studentCode, taskID, task, state)
	default:
		var history []*storage.ChatMessage
		history, err = o.store.ListMessages(ctx, studentCode, taskID, 11)
		if err != nil {
			return "", "", fmt.Errorf("list messages: %w", err)
		}
		if len(history) > 0 && history[len(history)-1].Role == "user" {
			history = history[:len(history)-1]
		}
		reply, err = tutor.Answer(ctx, task, history, text)
		if err != nil {
			return "", "", fmt.Errorf("tutor answer: %w", err)
		}
		return reply, "tutor", nil
	}
}

func (o *Orchestrator) routeHint(
	ctx context.Context, client llm.Client, studentCode, taskID string, task *tasks.Task, state *storage.DialogState,
) (reply, agentRole string, err error) {
	var attempt *storage.Attempt
	attempt, err = o.store.LatestAttempt(ctx, studentCode, taskID)
	if errors.Is(err, storage.ErrNotFound) {
		return "Ты пока не отправлял решение на проверку. Вставь свой код в редактор и нажми «Проверить» — после проверки я смогу дать предметную подсказку по результатам тестов.", "orchestrator", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("latest attempt: %w", err)
	}
	if state.ConsecutiveFailures > 0 && state.HintLevel < 3 {
		state.HintLevel++
	}
	hint := NewHintAgent(client, o.guard)
	reply, err = hint.Hint(ctx, task, attempt.Code, attemptToResult(attempt), state.HintLevel)
	if err != nil {
		return "", "", fmt.Errorf("hint: %w", err)
	}
	if err = o.store.SaveDialogState(ctx, state); err != nil {
		return "", "", fmt.Errorf("save dialog state: %w", err)
	}
	return reply, "hint", nil
}

// HandleSubmit принимает посылку, создаёт попытку со статусом checking и запускает
// проверку в фоне: пайплайн раннера, затем подсказку или контрольный вопрос.
// Результат появляется в истории попыток и чате; фронтенд забирает его поллингом /state.
func (o *Orchestrator) HandleSubmit(ctx context.Context, client llm.Client, studentCode, taskID, code string) (*SubmitResponse, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("код решения не должен быть пустым")
	}
	task, err := o.registry.Get(taskID)
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	if !task.Ready() {
		return nil, errors.New("тесты задания не настроены — сообщите преподавателю")
	}
	if err = o.store.EnsureStudent(ctx, studentCode); err != nil {
		return nil, fmt.Errorf("ensure student: %w", err)
	}

	attemptID, err := o.store.CreateAttempt(ctx, &storage.Attempt{
		StudentCode: studentCode,
		TaskID:      taskID,
		Code:        code,
		Status:      runner.StatusChecking,
	})
	if err != nil {
		return nil, fmt.Errorf("create attempt: %w", err)
	}

	go o.finishSubmit(client, studentCode, taskID, code, attemptID)

	return &SubmitResponse{AttemptID: attemptID, Status: runner.StatusChecking}, nil
}

// finishSubmit догоняет посылку: пайплайн проверки, обновление попытки и ответ агента.
// Посылки одного студента по одной задаче сериализуются, чтобы не разъезжалось состояние диалога.
func (o *Orchestrator) finishSubmit(client llm.Client, studentCode, taskID, code string, attemptID int64) {
	key := studentCode + "\x00" + taskID
	mu, _ := o.submitMu.LoadOrStore(key, &sync.Mutex{})
	lock := mu.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), defaultSubmitTimeout)
	defer cancel()

	task, err := o.registry.Get(taskID)
	if err != nil {
		slog.Error("submit: task disappeared", "task_id", taskID, "error", err)
		return
	}

	res, err := o.runner.Check(ctx, task, code)
	if err != nil {
		slog.Error("submit: check failed", "task_id", taskID, "attempt_id", attemptID, "error", err)
		res = &runner.TestResult{
			Status: runner.StatusInternalError,
			Output: "Внутренняя ошибка проверки. Отправьте решение ещё раз; если повторится — сообщите преподавателю.",
		}
	}

	if updErr := o.store.UpdateAttempt(ctx, attemptID, &storage.AttemptUpdate{
		Status:       res.Status,
		PassedTests:  res.Passed,
		TotalTests:   res.Total,
		Output:       res.Output,
		LintWarnings: res.LintWarnings,
		Details:      res.Details(),
	}); updErr != nil {
		slog.Error("submit: update attempt failed", "attempt_id", attemptID, "error", updErr)
		return
	}

	state, err := o.store.GetDialogState(ctx, studentCode, taskID)
	if err != nil {
		slog.Error("submit: get dialog state failed", "student_code", studentCode, "task_id", taskID, "error", err)
		return
	}
	state.PendingComprehension = false

	var reply, agentRole string
	if client == nil {
		err = errors.New("LLM client is required")
	} else if res.Status == runner.StatusPassed {
		reply, agentRole, err = o.buildPassedReply(ctx, client, task, code, res, state)
	} else {
		reply, agentRole, err = o.buildFailedReply(ctx, client, task, code, res, state)
	}
	if err != nil {
		slog.Warn("llm feedback failed after code check", "task_id", taskID, "status", res.Status, "error", err)
		agentRole = "orchestrator"
		reply = fmt.Sprintf(
			"Проверка кода завершена: вердикт **%s — %s**, пройдено %d из %d тестов. Результат сохранён в истории.\n\nНе удалось получить ответ ИИ-агента: сервис модели недоступен или отклонил API-ключ. Попробуйте написать в чат позже или войти заново с другим ключом.",
			runner.VerdictCode(res.Status), runner.VerdictLabel(res.Status), res.Passed, res.Total,
		)
	}

	if err := o.store.SaveDialogState(ctx, state); err != nil {
		slog.Error("submit: save dialog state failed", "student_code", studentCode, "task_id", taskID, "error", err)
		return
	}
	if err := o.saveAssistant(ctx, studentCode, taskID, attemptID, agentRole, reply); err != nil {
		slog.Error("submit: save assistant message failed", "student_code", studentCode, "task_id", taskID, "error", err)
		return
	}
	o.notifyReport(ctx, studentCode, taskID)
}

func (o *Orchestrator) buildPassedReply(
	ctx context.Context, client llm.Client, task *tasks.Task, code string, res *runner.TestResult, state *storage.DialogState,
) (reply, agentRole string, err error) {
	state.ConsecutiveFailures = 0
	state.HintLevel = 1
	if len(state.ComprehensionHistory) >= MaxComprehensionQuestions {
		state.PendingComprehension = false
		reply = fmt.Sprintf(
			"Отлично! Пройдено %d из %d тестов — задание технически зачтено.\n\nКонтроль понимания уже завершён: отвечено на %d из %d вопросов.",
			res.Passed, res.Total, MaxComprehensionQuestions, MaxComprehensionQuestions,
		)
		return reply, "comprehension", nil
	}

	comp := NewComprehensionAgent(client, o.guard)
	if !state.PendingComprehension || state.ComprehensionQuestion == "" {
		if err = o.ensureComprehensionQuestions(ctx, comp, task, code, state); err != nil {
			return "", "", fmt.Errorf("ask comprehension: %w", err)
		}
	}
	question := state.ComprehensionQuestion
	if !state.PendingComprehension || question == "" {
		question = nextComprehensionQuestion(state)
	}
	if question == "" {
		return "", "", errors.New("comprehension question is empty")
	}
	state.PendingComprehension = true
	state.ComprehensionQuestion = question
	reply = fmt.Sprintf(
		"Отлично! Пройдено %d из %d тестов — задание технически зачтено.\n\n**Вопрос %d из %d:**\n%s",
		res.Passed, res.Total, len(state.ComprehensionHistory)+1, MaxComprehensionQuestions, question,
	)
	return reply, "comprehension", nil
}

func (o *Orchestrator) buildFailedReply(
	ctx context.Context, client llm.Client, task *tasks.Task, code string, res *runner.TestResult, state *storage.DialogState,
) (reply, agentRole string, err error) {
	state.ConsecutiveFailures++
	if state.ConsecutiveFailures > 1 && state.HintLevel < 3 {
		state.HintLevel++
	}
	hint := NewHintAgent(client, o.guard)
	reply, err = hint.Hint(ctx, task, code, res, state.HintLevel)
	if err != nil {
		return "", "", fmt.Errorf("hint: %w", err)
	}
	if state.ConsecutiveFailures >= 5 {
		reply += "\n\nПохоже, проблема не решается уже несколько попыток подряд. Рекомендую обратиться к преподавателю за очной консультацией."
	}
	return reply, "hint", nil
}

func (o *Orchestrator) classify(ctx context.Context, client llm.Client, text string) string {
	if fast := classifyFast(text); fast != "" {
		return fast
	}
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: classifyPrompt},
		{Role: llm.RoleUser, Content: privacy.Sanitize(text)},
	}
	out, err := client.Chat(ctx, msgs)
	if err != nil {
		return "theory"
	}
	out = strings.ToLower(strings.TrimSpace(out))
	switch {
	case strings.Contains(out, "code_request"):
		return "code_request"
	case strings.Contains(out, "hint"):
		return "hint"
	default:
		return "theory"
	}
}

func classifyFast(text string) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if containsAnyText(lower,
		"напиши код", "напиши функц", "напиши решение", "дай код", "дай готовый код",
		"готовое решение", "реши за меня", "сделай за меня", "покажи решение",
		"покажи код", "скинь код", "исправь мой код", "сдай за меня",
	) {
		return "code_request"
	}
	if containsAnyText(lower,
		"дай подсказку", "нужна подсказка", "подскажи ошибку", "что не так с кодом",
		"не проходит тест", "не проходят тесты", "падает тест", "падают тесты",
		"ошибка компиляции", "не компилируется", "не работает код", "почему не работает",
	) {
		return "hint"
	}
	return ""
}

func containsAnyText(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func (o *Orchestrator) saveAssistant(ctx context.Context, studentCode, taskID string, attemptID int64, role, content string) error {
	if err := o.store.SaveMessage(ctx, &storage.ChatMessage{
		StudentCode: studentCode,
		TaskID:      taskID,
		AttemptID:   attemptID,
		Role:        "assistant",
		AgentRole:   role,
		Content:     content,
	}); err != nil {
		return fmt.Errorf("save assistant message: %w", err)
	}
	return nil
}

func (o *Orchestrator) notifyReport(ctx context.Context, studentCode, taskID string) {
	if o.onReportUpdate != nil {
		o.onReportUpdate(ctx, studentCode, taskID)
	}
}

func attemptToResult(a *storage.Attempt) *runner.TestResult {
	return &runner.TestResult{
		Status:       a.Status,
		Passed:       a.PassedTests,
		Total:        a.TotalTests,
		Output:       a.Output,
		LintWarnings: a.LintWarnings,
	}
}
