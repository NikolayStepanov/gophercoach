package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gophercoach/internal/llm"
	"gophercoach/internal/privacy"
	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

// TutorAgent объясняет теорию и отвечает на вопросы по условию задания, не выдавая готовый код.
type TutorAgent struct {
	llm   llm.Client
	guard *Guardrail
}

// NewTutorAgent создаёт обучающего агента.
func NewTutorAgent(client llm.Client, guard *Guardrail) *TutorAgent {
	return &TutorAgent{llm: client, guard: guard}
}

// Answer формирует объяснение с учётом истории диалога и пропускает его через фильтр утечек.
func (a *TutorAgent) Answer(ctx context.Context, task *tasks.Task, history []*storage.ChatMessage, question string) (string, error) {
	var sb strings.Builder
	sb.WriteString("Условие текущего задания:\n")
	sb.WriteString(privacy.Sanitize(task.Statement))
	if strings.TrimSpace(task.Theory) != "" {
		sb.WriteString("\n\nКраткая теория:\n")
		sb.WriteString(privacy.Sanitize(task.Theory))
	}
	sb.WriteString("\n\nВопрос студента:\n")
	sb.WriteString(privacy.Sanitize(question))

	msgs := []llm.Message{{Role: llm.RoleSystem, Content: tutorPrompt}}
	for _, h := range history {
		switch h.Role {
		case "user":
			msgs = append(msgs, llm.Message{Role: llm.RoleUser, Content: privacy.Sanitize(h.Content)})
		case "assistant":
			msgs = append(msgs, llm.Message{Role: llm.RoleAssistant, Content: privacy.Sanitize(h.Content)})
		}
	}
	msgs = append(msgs, llm.Message{Role: llm.RoleUser, Content: sb.String()})

	reply, err := a.llm.Chat(ctx, msgs)
	if err != nil {
		return "", fmt.Errorf("tutor chat: %w", err)
	}
	return a.guard.Enforce(ctx, a.llm, task, msgs, reply)
}

// HintAgent даёт поэтапные наводящие подсказки по результатам автоматической проверки.
type HintAgent struct {
	llm   llm.Client
	guard *Guardrail
}

// NewHintAgent создаёт агента подсказок.
func NewHintAgent(client llm.Client, guard *Guardrail) *HintAgent {
	return &HintAgent{llm: client, guard: guard}
}

// Hint строит подсказку уровня 1–3 по очищенному коду и результатам тестов.
func (a *HintAgent) Hint(ctx context.Context, task *tasks.Task, code string, res *runner.TestResult, level int) (string, error) {
	if level < 1 {
		level = 1
	}
	if level > 3 {
		level = 3
	}

	var sb strings.Builder
	sb.WriteString("Условие задания:\n")
	sb.WriteString(privacy.Sanitize(task.Statement))
	sb.WriteString("\n\nКод студента (комментарии и персональные данные удалены):\n```go\n")
	sb.WriteString(privacy.SanitizeCode(code))
	sb.WriteString("\n```\n\n")
	fmt.Fprintf(&sb, "Статус проверки: %s\n", res.Status)
	fmt.Fprintf(&sb, "Пройдено тестов: %d из %d\n", res.Passed, res.Total)
	if len(res.FailedTests) > 0 {
		sb.WriteString("Упавшие тесты: " + strings.Join(res.FailedTests, ", ") + "\n")
	}
	if res.Output != "" {
		sb.WriteString("Вывод проверки:\n")
		sb.WriteString(privacy.Sanitize(res.Output))
		sb.WriteString("\n")
	}
	if len(res.LintWarnings) > 0 {
		sb.WriteString("Замечания линтера (рекомендательные):\n")
		for i, w := range res.LintWarnings {
			if i >= 5 {
				break
			}
			fmt.Fprintf(&sb, "- строка %d (%s): %s\n", w.Line, w.Linter, privacy.Sanitize(w.Message))
		}
	}
	fmt.Fprintf(&sb, "\nУровень подсказки: %d\n", level)
	sb.WriteString("Объясни результат и дай подсказку строго соответствующего уровня, без готового кода функций.")

	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: hintPrompt},
		{Role: llm.RoleUser, Content: sb.String()},
	}
	reply, err := a.llm.Chat(ctx, msgs)
	if err != nil {
		return "", fmt.Errorf("hint chat: %w", err)
	}
	return a.guard.Enforce(ctx, a.llm, task, msgs, reply)
}

// MaxComprehensionQuestions ограничивает контроль понимания одной задачей.
const MaxComprehensionQuestions = 3

var (
	numberedQuestionRe = regexp.MustCompile(`^\s*(?:\d{1,2}[.)]|[-*•])\s*(?:вопрос\s*\d+\s*:)?\s*(.+?)\s*$`)
	serviceFeedbackRe  = regexp.MustCompile(`(?i)(?:\bстудент\b.{0,60}(?:не\s+ответил|не\s+ответила)|стоит\s+попросить|следует\s+(?:задать|спросить|попросить)|рекомендуется\s+(?:задать|спросить|попросить)|нужно\s+(?:задать|спросить|попросить))`)
)

// ComprehensionAgent проверяет понимание алгоритма после прохождения всех тестов.
type ComprehensionAgent struct {
	llm   llm.Client
	guard *Guardrail
}

// NewComprehensionAgent создаёт агента контроля понимания.
func NewComprehensionAgent(client llm.Client, guard *Guardrail) *ComprehensionAgent {
	return &ComprehensionAgent{llm: client, guard: guard}
}

// AskQuestions готовит до MaxComprehensionQuestions разных контрольных вопросов по решению.
func (a *ComprehensionAgent) AskQuestions(ctx context.Context, task *tasks.Task, code string, count int) ([]string, error) {
	if count < 1 {
		return nil, errors.New("number of comprehension questions must be positive")
	}
	if count > MaxComprehensionQuestions {
		count = MaxComprehensionQuestions
	}

	userMsg := fmt.Sprintf(
		"%s\nКод студента (комментарии и персональные данные удалены):\n```go\n%s\n```\nПодготовь ровно %d разных коротких контрольных вопроса. Нумеруй вопросы с 1. Каждый вопрос должен проверять отдельную сторону понимания: принцип алгоритма, роль параметров или структур данных, поведение на ограничениях задачи.",
		taskLearningContext(task), privacy.SanitizeCode(code), count,
	)
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: comprehensionPrompt},
		{Role: llm.RoleUser, Content: userMsg},
	}
	reply, err := a.llm.Chat(ctx, msgs)
	if err != nil {
		return nil, fmt.Errorf("comprehension ask questions: %w", err)
	}
	reply, err = a.guard.Enforce(ctx, a.llm, task, msgs, reply)
	if err != nil {
		return nil, fmt.Errorf("comprehension questions guardrail: %w", err)
	}

	questions := parseNumberedQuestions(reply, count)
	for attempts := 0; len(questions) < count && attempts < count*2; attempts++ {
		question, askErr := a.askQuestion(ctx, task, code)
		if askErr != nil {
			return nil, askErr
		}
		if !containsQuestion(questions, question) {
			questions = append(questions, question)
		}
	}
	if len(questions) == 0 {
		return nil, errors.New("comprehension model returned no questions")
	}
	return questions, nil
}

// AskQuestion задаёт один контрольный вопрос по его решению.
func (a *ComprehensionAgent) AskQuestion(ctx context.Context, task *tasks.Task, code string) (string, error) {
	return a.askQuestion(ctx, task, code)
}

func (a *ComprehensionAgent) askQuestion(ctx context.Context, task *tasks.Task, code string) (string, error) {
	userMsg := fmt.Sprintf(
		"%s\nКод студента (комментарии и персональные данные удалены):\n```go\n%s\n```\nЗадай один короткий контрольный вопрос по принципу работы алгоритма.",
		taskLearningContext(task), privacy.SanitizeCode(code),
	)
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: comprehensionPrompt},
		{Role: llm.RoleUser, Content: userMsg},
	}
	reply, err := a.llm.Chat(ctx, msgs)
	if err != nil {
		return "", fmt.Errorf("comprehension ask: %w", err)
	}
	return a.guard.Enforce(ctx, a.llm, task, msgs, reply)
}

func taskLearningContext(task *tasks.Task) string {
	var sb strings.Builder
	sb.WriteString("Условие задания:\n")
	sb.WriteString(privacy.Sanitize(task.Statement))
	if strings.TrimSpace(task.Theory) != "" {
		sb.WriteString("\n\nКраткая теория:\n")
		sb.WriteString(privacy.Sanitize(task.Theory))
	}
	return sb.String()
}

func parseNumberedQuestions(text string, limit int) []string {
	if limit > MaxComprehensionQuestions {
		limit = MaxComprehensionQuestions
	}
	questions := make([]string, 0, limit)
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		match := numberedQuestionRe.FindStringSubmatch(line)
		if len(match) != 2 {
			continue
		}
		question := strings.TrimSpace(strings.Trim(match[1], "*_`"))
		if question == "" || containsQuestion(questions, question) {
			continue
		}
		questions = append(questions, question)
		if len(questions) == limit {
			break
		}
	}
	return questions
}

func containsQuestion(questions []string, want string) bool {
	for _, question := range questions {
		if strings.EqualFold(strings.TrimSpace(question), strings.TrimSpace(want)) {
			return true
		}
	}
	return false
}

// EvaluateAnswer даёт студенту прямой разбор ответа с указанием верной идеи.
func (a *ComprehensionAgent) EvaluateAnswer(ctx context.Context, task *tasks.Task, question, answer string) (string, error) {
	userMsg := fmt.Sprintf(
		"%s\n\nКонтрольный вопрос: %s\nОтвет студента: %s\n\nРазбери ответ и дай краткий правильный теоретический ответ на вопрос, не выдавая готовый код.",
		taskLearningContext(task), privacy.Sanitize(question), privacy.Sanitize(answer),
	)
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: comprehensionPrompt},
		{Role: llm.RoleUser, Content: userMsg},
	}
	reply, err := a.llm.Chat(ctx, msgs)
	if err != nil {
		return "", fmt.Errorf("comprehension evaluate: %w", err)
	}
	reply, err = a.guard.Enforce(ctx, a.llm, task, msgs, reply)
	if err != nil {
		return "", fmt.Errorf("comprehension evaluate guardrail: %w", err)
	}
	return a.enforceDirectFeedback(ctx, task, msgs, reply), nil
}

// enforceDirectFeedback заменяет служебные рекомендации, предназначенные агенту или
// преподавателю, на безопасный ответ, обращённый к студенту.
func (a *ComprehensionAgent) enforceDirectFeedback(ctx context.Context, task *tasks.Task, messages []llm.Message, feedback string) string {
	if !serviceFeedbackRe.MatchString(feedback) {
		return feedback
	}

	retryMsgs := append(append([]llm.Message(nil), messages...),
		llm.Message{Role: llm.RoleAssistant, Content: feedback},
		llm.Message{Role: llm.RoleUser, Content: "Перепиши ответ так, чтобы он был обращён непосредственно к студенту на «ты»: отметь верное, объясни ошибку или пробел и дай правильный концептуальный ответ. Не пиши о студенте в третьем лице, не давай рекомендаций агенту и не задавай новый вопрос."},
	)
	retry, err := a.llm.Chat(ctx, retryMsgs)
	if err == nil {
		retry, err = a.guard.Enforce(ctx, a.llm, task, retryMsgs, retry)
	}
	if err == nil && retry != "" && !serviceFeedbackRe.MatchString(retry) {
		return retry
	}
	return "Я получил твой ответ и сохранил его. Сейчас не удалось корректно сформулировать разбор; давай продолжим контроль понимания."
}
