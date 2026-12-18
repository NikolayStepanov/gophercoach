package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"socratlab/internal/labs"
	"socratlab/internal/llm"
	"socratlab/internal/privacy"
	"socratlab/internal/runner"
	"socratlab/internal/storage"
)

// MaxChatMessageLen ограничивает длину одного сообщения студента в чате.
const MaxChatMessageLen = 8000

// Orchestrator маршрутизирует запросы студента между проверкой кода и учебными агентами.
type Orchestrator struct {
	store          *storage.Store
	llm            llm.Client
	runner         runner.Runner
	tutor          *TutorAgent
	hint           *HintAgent
	comp           *ComprehensionAgent
	onReportUpdate func(ctx context.Context, studentCode, labID string)
}

// ChatResponse — ответ оркестратора на сообщение в чате.
type ChatResponse struct {
	Reply     string               `json:"reply"`
	AgentRole string               `json:"agent_role"`
	State     *storage.DialogState `json:"state"`
}

// SubmitResponse — результат проверки кода и сопровождающий ответ агента.
type SubmitResponse struct {
	AttemptID int64                `json:"attempt_id"`
	Result    *runner.TestResult   `json:"result"`
	Reply     string               `json:"reply"`
	AgentRole string               `json:"agent_role"`
	State     *storage.DialogState `json:"state"`
}

// NewOrchestrator собирает оркестратор с агентами, фильтром утечек и колбэком обновления отчёта.
func NewOrchestrator(store *storage.Store, client llm.Client, r runner.Runner, onReportUpdate func(ctx context.Context, studentCode, labID string)) *Orchestrator {
	guard := NewGuardrail()
	return &Orchestrator{
		store:          store,
		llm:            client,
		runner:         r,
		tutor:          NewTutorAgent(client, guard),
		hint:           NewHintAgent(client, guard),
		comp:           NewComprehensionAgent(client, guard),
		onReportUpdate: onReportUpdate,
	}
}

// HandleChat обрабатывает сообщение студента: ответ на контрольный вопрос, запрос подсказки или теоретический вопрос.
func (o *Orchestrator) HandleChat(ctx context.Context, studentCode, labID, text string) (*ChatResponse, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("сообщение не должно быть пустым")
	}
	if len(text) > MaxChatMessageLen {
		return nil, fmt.Errorf("сообщение слишком длинное (максимум %d символов)", MaxChatMessageLen)
	}
	lab, err := labs.Get(labID)
	if err != nil {
		return nil, fmt.Errorf("get lab: %w", err)
	}
	if err = o.store.EnsureStudent(ctx, studentCode); err != nil {
		return nil, fmt.Errorf("ensure student: %w", err)
	}
	if err = o.store.SaveMessage(ctx, &storage.ChatMessage{
		StudentCode: studentCode,
		LabID:       labID,
		Role:        "user",
		AgentRole:   "user",
		Content:     text,
	}); err != nil {
		return nil, fmt.Errorf("save user message: %w", err)
	}

	state, err := o.store.GetDialogState(ctx, studentCode, labID)
	if err != nil {
		return nil, fmt.Errorf("get dialog state: %w", err)
	}

	if state.PendingComprehension {
		return o.handleComprehensionAnswer(ctx, studentCode, labID, lab, state, text)
	}

	reply, agentRole, err := o.routeChat(ctx, studentCode, labID, lab, state, text)
	if err != nil {
		return nil, err
	}

	if err := o.saveAssistant(ctx, studentCode, labID, 0, agentRole, reply); err != nil {
		return nil, err
	}
	o.notifyReport(ctx, studentCode, labID)
	return &ChatResponse{Reply: reply, AgentRole: agentRole, State: state}, nil
}

func (o *Orchestrator) handleComprehensionAnswer(
	ctx context.Context, studentCode, labID string, lab *labs.Lab, state *storage.DialogState, text string,
) (*ChatResponse, error) {
	reply, err := o.comp.EvaluateAnswer(ctx, lab, state.ComprehensionQuestion, text)
	if err != nil {
		return nil, fmt.Errorf("evaluate comprehension: %w", err)
	}
	state.PendingComprehension = false
	state.ComprehensionAnswer = text
	state.ComprehensionFeedback = reply
	if err := o.store.SaveDialogState(ctx, state); err != nil {
		return nil, fmt.Errorf("save dialog state: %w", err)
	}
	if err := o.saveAssistant(ctx, studentCode, labID, 0, "comprehension", reply); err != nil {
		return nil, err
	}
	o.notifyReport(ctx, studentCode, labID)
	return &ChatResponse{Reply: reply, AgentRole: "comprehension", State: state}, nil
}

func (o *Orchestrator) routeChat(
	ctx context.Context, studentCode, labID string, lab *labs.Lab, state *storage.DialogState, text string,
) (reply, agentRole string, err error) {
	switch o.classify(ctx, text) {
	case "code_request":
		reply, err = o.tutor.Answer(ctx, lab, nil, "Студент просит дать готовый код решения («"+text+"»). Вежливо откажись выдавать код и задай один наводящий вопрос по сути задания.")
		if err != nil {
			return "", "", fmt.Errorf("tutor refuse code: %w", err)
		}
		return reply, "tutor", nil
	case "hint":
		return o.routeHint(ctx, studentCode, labID, lab, state)
	default:
		var history []*storage.ChatMessage
		history, err = o.store.ListMessages(ctx, studentCode, labID, 11)
		if err != nil {
			return "", "", fmt.Errorf("list messages: %w", err)
		}
		if len(history) > 0 && history[len(history)-1].Role == "user" {
			history = history[:len(history)-1]
		}
		reply, err = o.tutor.Answer(ctx, lab, history, text)
		if err != nil {
			return "", "", fmt.Errorf("tutor answer: %w", err)
		}
		return reply, "tutor", nil
	}
}

func (o *Orchestrator) routeHint(
	ctx context.Context, studentCode, labID string, lab *labs.Lab, state *storage.DialogState,
) (reply, agentRole string, err error) {
	var attempt *storage.Attempt
	attempt, err = o.store.LatestAttempt(ctx, studentCode, labID)
	if errors.Is(err, storage.ErrNotFound) {
		return "Ты пока не отправлял решение на проверку. Вставь свой Go-код в редактор и нажми «Проверить» — после проверки я смогу дать предметную подсказку по результатам тестов.", "orchestrator", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("latest attempt: %w", err)
	}
	if state.ConsecutiveFailures > 0 && state.HintLevel < 3 {
		state.HintLevel++
	}
	reply, err = o.hint.Hint(ctx, lab, attempt.Code, attemptToResult(attempt), state.HintLevel)
	if err != nil {
		return "", "", fmt.Errorf("hint: %w", err)
	}
	if err = o.store.SaveDialogState(ctx, state); err != nil {
		return "", "", fmt.Errorf("save dialog state: %w", err)
	}
	return reply, "hint", nil
}

// HandleSubmit проверяет код через runner, сохраняет попытку и возвращает подсказку или контрольный вопрос.
func (o *Orchestrator) HandleSubmit(ctx context.Context, studentCode, labID, code string) (*SubmitResponse, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("код решения не должен быть пустым")
	}
	lab, err := labs.Get(labID)
	if err != nil {
		return nil, fmt.Errorf("get lab: %w", err)
	}
	if err = o.store.EnsureStudent(ctx, studentCode); err != nil {
		return nil, fmt.Errorf("ensure student: %w", err)
	}

	res, err := o.runner.Check(ctx, lab, code)
	if err != nil {
		return nil, fmt.Errorf("run check: %w", err)
	}

	attemptID, err := o.store.CreateAttempt(ctx, &storage.Attempt{
		StudentCode:  studentCode,
		LabID:        labID,
		Code:         code,
		Status:       res.Status,
		PassedTests:  res.Passed,
		TotalTests:   res.Total,
		Output:       res.Output,
		LintWarnings: res.LintWarnings,
	})
	if err != nil {
		return nil, fmt.Errorf("create attempt: %w", err)
	}

	state, err := o.store.GetDialogState(ctx, studentCode, labID)
	if err != nil {
		return nil, fmt.Errorf("get dialog state: %w", err)
	}
	state.PendingComprehension = false

	var reply, agentRole string
	if res.Status == runner.StatusPassed {
		reply, agentRole, err = o.buildPassedReply(ctx, lab, code, res, state)
	} else {
		reply, agentRole, err = o.buildFailedReply(ctx, lab, code, res, state)
	}
	if err != nil {
		return nil, err
	}

	if err := o.store.SaveDialogState(ctx, state); err != nil {
		return nil, fmt.Errorf("save dialog state: %w", err)
	}
	if err := o.saveAssistant(ctx, studentCode, labID, attemptID, agentRole, reply); err != nil {
		return nil, err
	}
	o.notifyReport(ctx, studentCode, labID)

	return &SubmitResponse{
		AttemptID: attemptID,
		Result:    res,
		Reply:     reply,
		AgentRole: agentRole,
		State:     state,
	}, nil
}

func (o *Orchestrator) buildPassedReply(
	ctx context.Context, lab *labs.Lab, code string, res *runner.TestResult, state *storage.DialogState,
) (reply, agentRole string, err error) {
	state.ConsecutiveFailures = 0
	state.HintLevel = 1
	var question string
	question, err = o.comp.AskQuestion(ctx, lab, code)
	if err != nil {
		return "", "", fmt.Errorf("ask comprehension: %w", err)
	}
	state.PendingComprehension = true
	state.ComprehensionQuestion = question
	reply = fmt.Sprintf(
		"Отлично! Пройдено %d из %d тестов — задание технически зачтено.\n\nТеперь короткий контрольный вопрос:\n%s",
		res.Passed, res.Total, question,
	)
	return reply, "comprehension", nil
}

func (o *Orchestrator) buildFailedReply(
	ctx context.Context, lab *labs.Lab, code string, res *runner.TestResult, state *storage.DialogState,
) (reply, agentRole string, err error) {
	state.ConsecutiveFailures++
	if state.ConsecutiveFailures > 1 && state.HintLevel < 3 {
		state.HintLevel++
	}
	reply, err = o.hint.Hint(ctx, lab, code, res, state.HintLevel)
	if err != nil {
		return "", "", fmt.Errorf("hint: %w", err)
	}
	if state.ConsecutiveFailures >= 5 {
		reply += "\n\nПохоже, проблема не решается уже несколько попыток подряд. Рекомендую обратиться к преподавателю за очной консультацией."
	}
	return reply, "hint", nil
}

func (o *Orchestrator) classify(ctx context.Context, text string) string {
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: classifyPrompt},
		{Role: llm.RoleUser, Content: privacy.Sanitize(text)},
	}
	out, err := o.llm.Chat(ctx, msgs)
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

func (o *Orchestrator) saveAssistant(ctx context.Context, studentCode, labID string, attemptID int64, role, content string) error {
	if err := o.store.SaveMessage(ctx, &storage.ChatMessage{
		StudentCode: studentCode,
		LabID:       labID,
		AttemptID:   attemptID,
		Role:        "assistant",
		AgentRole:   role,
		Content:     content,
	}); err != nil {
		return fmt.Errorf("save assistant message: %w", err)
	}
	return nil
}

func (o *Orchestrator) notifyReport(ctx context.Context, studentCode, labID string) {
	if o.onReportUpdate != nil {
		o.onReportUpdate(ctx, studentCode, labID)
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
