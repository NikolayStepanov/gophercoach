package agent

import (
	"context"
	"fmt"
	"strings"

	"gophercoach/internal/labs"
	"gophercoach/internal/llm"
	"gophercoach/internal/privacy"
	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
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
func (a *TutorAgent) Answer(ctx context.Context, lab *labs.Lab, history []*storage.ChatMessage, question string) (string, error) {
	var sb strings.Builder
	sb.WriteString("Условие текущей лабораторной работы:\n")
	sb.WriteString(privacy.Sanitize(lab.Task))
	sb.WriteString("\n\nКраткая теория:\n")
	sb.WriteString(privacy.Sanitize(lab.Theory))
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
	return a.guard.Enforce(ctx, a.llm, lab, msgs, reply)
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
func (a *HintAgent) Hint(ctx context.Context, lab *labs.Lab, code string, res *runner.TestResult, level int) (string, error) {
	if level < 1 {
		level = 1
	}
	if level > 3 {
		level = 3
	}

	var sb strings.Builder
	sb.WriteString("Условие задания:\n")
	sb.WriteString(privacy.Sanitize(lab.Task))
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
	return a.guard.Enforce(ctx, a.llm, lab, msgs, reply)
}

// ComprehensionAgent проверяет понимание алгоритма после прохождения всех тестов.
type ComprehensionAgent struct {
	llm   llm.Client
	guard *Guardrail
}

// NewComprehensionAgent создаёт агента контроля понимания.
func NewComprehensionAgent(client llm.Client, guard *Guardrail) *ComprehensionAgent {
	return &ComprehensionAgent{llm: client, guard: guard}
}

// AskQuestion задаёт студенту один контрольный вопрос по его решению.
func (a *ComprehensionAgent) AskQuestion(ctx context.Context, lab *labs.Lab, code string) (string, error) {
	userMsg := fmt.Sprintf(
		"Студент успешно прошёл все тесты лабораторной «%s».\nЕго код:\n```go\n%s\n```\nЗадай один контрольный вопрос по принципу работы алгоритма.",
		lab.Meta.ShortTitle, privacy.SanitizeCode(code),
	)
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: comprehensionPrompt},
		{Role: llm.RoleUser, Content: userMsg},
	}
	reply, err := a.llm.Chat(ctx, msgs)
	if err != nil {
		return "", fmt.Errorf("comprehension ask: %w", err)
	}
	return a.guard.Enforce(ctx, a.llm, lab, msgs, reply)
}

// EvaluateAnswer даёт справочную оценку ответа студента для преподавателя.
func (a *ComprehensionAgent) EvaluateAnswer(ctx context.Context, lab *labs.Lab, question, answer string) (string, error) {
	userMsg := fmt.Sprintf(
		"Лабораторная работа: %s.\nВопрос агента: %s\nОтвет студента: %s\n\nОцени ответ студента (справочно для преподавателя), не выдавая готовый код.",
		lab.Meta.ShortTitle, privacy.Sanitize(question), privacy.Sanitize(answer),
	)
	msgs := []llm.Message{
		{Role: llm.RoleSystem, Content: comprehensionPrompt},
		{Role: llm.RoleUser, Content: userMsg},
	}
	reply, err := a.llm.Chat(ctx, msgs)
	if err != nil {
		return "", fmt.Errorf("comprehension evaluate: %w", err)
	}
	return a.guard.Enforce(ctx, a.llm, lab, msgs, reply)
}
