package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gophercoach/internal/llm"
	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

type spyLLM struct {
	inner llm.Client
	mu    sync.Mutex
	calls [][]llm.Message
}

func (s *spyLLM) Chat(ctx context.Context, msgs []llm.Message) (string, error) {
	s.mu.Lock()
	cp := append([]llm.Message(nil), msgs...)
	s.calls = append(s.calls, cp)
	s.mu.Unlock()
	reply, err := s.inner.Chat(ctx, msgs)
	if err != nil {
		return "", fmt.Errorf("spy llm chat: %w", err)
	}
	return reply, nil
}

func (s *spyLLM) allPayloads() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(s.calls)
	return string(b)
}

type failingLLM struct{}

func (failingLLM) Chat(_ context.Context, _ []llm.Message) (string, error) {
	return "", errors.New("openai error (status 401): invalid API key")
}

type scriptedLLM struct {
	mu      sync.Mutex
	replies []string
	calls   int
}

func (s *scriptedLLM) Chat(_ context.Context, _ []llm.Message) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls >= len(s.replies) {
		s.calls++
		return s.replies[len(s.replies)-1], nil
	}
	reply := s.replies[s.calls]
	s.calls++
	return reply, nil
}

func (s *scriptedLLM) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type classifierProbe struct{ calls int }

func (c *classifierProbe) Chat(_ context.Context, _ []llm.Message) (string, error) {
	c.calls++
	return "", errors.New("classifier must not be called")
}

func testRegistry(t *testing.T) *tasks.Registry {
	t.Helper()
	reg, err := tasks.New(tasks.Options{Dir: filepath.Join("..", "..", "testdata", "tasks")})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func setupOrchestrator(t *testing.T) (*Orchestrator, *spyLLM, *storage.Store) {
	t.Helper()
	store, err := storage.OpenApp(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	r, err := runner.New("local", runner.Options{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	spy := &spyLLM{inner: &llm.MockClient{}}
	orch := NewOrchestrator(store, r, testRegistry(t), nil)
	return orch, spy, store
}

func readCode(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "gradient_descent", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// waitAttempt дожидается завершения всего пайплайна посылки: финального статуса
// попытки и сохранённого ответа агента на неё. Ответ агента сохраняется после
// обновления состояния диалога, поэтому его наличие гарантирует, что состояние
// диалога (HintLevel, ConsecutiveFailures и т.д.) уже персистентно.
func waitAttempt(t *testing.T, store *storage.Store, code string, attemptID int64) *storage.Attempt {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		attempts, err := store.ListAttempts(context.Background(), code, "gradient_descent")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range attempts {
			if a.ID == attemptID && a.Status != runner.StatusChecking {
				waitAssistantMessage(t, store, code, attemptID)
				return a
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("attempt %d did not finish in time", attemptID)
	return nil
}

// waitAssistantMessage дожидается сохранённого ответа агента на попытку.
func waitAssistantMessage(t *testing.T, store *storage.Store, code string, attemptID int64) storage.ChatMessage {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		msgs, err := store.ListMessages(context.Background(), code, "gradient_descent", 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			if m.AttemptID == attemptID && m.Role == "assistant" {
				return *m
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no assistant message for attempt %d", attemptID)
	return storage.ChatMessage{}
}

func TestOrchestratorRoutingAndNoPIIToLLM(t *testing.T) {
	orch, spy, store := setupOrchestrator(t)
	ctx := context.Background()
	code := "SL-7K9P2M"

	chat, err := orch.HandleChat(ctx, spy, code, "gradient_descent", "Здравствуйте! Меня зовут Иванов Иван Иванович, мой email ivan@example.com. Для чего нужен градиентный спуск?")
	if err != nil {
		t.Fatal(err)
	}
	if chat.AgentRole != "tutor" {
		t.Fatalf("expected tutor role, got %s", chat.AgentRole)
	}

	refusal, err := orch.HandleChat(ctx, spy, code, "gradient_descent", "Напиши код TrainLinearRegression за меня")
	if err != nil {
		t.Fatal(err)
	}
	if refusal.AgentRole != "tutor" || !strings.Contains(refusal.Reply, "не выдаю готовый код") {
		t.Fatalf("expected code refusal, got %+v", refusal)
	}
	if !NewGuardrail(testRegistry(t)).IsSafe("gradient_descent", refusal.Reply) {
		t.Fatalf("refusal leaked code: %s", refusal.Reply)
	}

	sub, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "wrong_sign.go"))
	if err != nil {
		t.Fatal(err)
	}
	if sub.Status != runner.StatusChecking {
		t.Fatalf("expected checking status, got %+v", sub)
	}
	attempt := waitAttempt(t, store, code, sub.AttemptID)
	if attempt.Status != runner.StatusFailed {
		t.Fatalf("expected failed attempt, got %+v", attempt)
	}
	state, err := store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if state.HintLevel != 1 {
		t.Fatalf("expected hint level 1 after first failure, got %d", state.HintLevel)
	}

	sub2, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "no_average.go"))
	if err != nil {
		t.Fatal(err)
	}
	waitAttempt(t, store, code, sub2.AttemptID)
	state, err = store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if state.HintLevel != 2 {
		t.Fatalf("expected hint level 2 after second failure, got %d", state.HintLevel)
	}

	pass, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "pii_leak.go"))
	if err != nil {
		t.Fatal(err)
	}
	attempt = waitAttempt(t, store, code, pass.AttemptID)
	if attempt.Status != runner.StatusPassed {
		t.Fatalf("expected passed attempt, got %+v", attempt)
	}
	state, err = store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if !state.PendingComprehension {
		t.Fatalf("expected pending comprehension after pass, got %+v", state)
	}

	_ = completeComprehensionAnswers(t, orch, spy, store, code)

	payload := spy.allPayloads()
	for _, forbidden := range []string{"Иванов", "ivan@example.com", "SL-7K9P2M", "IvanIvanov", "+7 (912)"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("PII %q leaked to LLM payload:\n%s", forbidden, payload)
		}
	}
	if !strings.Contains(payload, "Краткая теория") {
		t.Fatalf("comprehension prompt must include task theory:\n%s", payload)
	}

	msgs, err := store.ListMessages(ctx, code, "gradient_descent", 30)
	if err != nil || len(msgs) != 13 {
		t.Fatalf("expected 13 stored messages, got %d (err=%v)", len(msgs), err)
	}
}

func completeComprehensionAnswers(
	t *testing.T, orch *Orchestrator, client llm.Client, store *storage.Store, code string,
) *storage.DialogState {
	t.Helper()
	answers := []string{
		"Градиент вычитают, потому что он показывает направление роста ошибки.",
		"Не знаю.",
		"Усреднение делает шаг независимым от количества примеров.",
	}
	for i, answer := range answers {
		eval, evalErr := orch.HandleChat(context.Background(), client, code, "gradient_descent", answer)
		if evalErr != nil {
			t.Fatal(evalErr)
		}
		if eval.AgentRole != "comprehension" {
			t.Fatalf("expected comprehension evaluation %d, got %+v", i+1, eval)
		}
		wantPending := i < MaxComprehensionQuestions-1
		if eval.State.PendingComprehension != wantPending {
			t.Fatalf("answer %d: pending=%v, want %v, state=%+v", i+1, eval.State.PendingComprehension, wantPending, eval.State)
		}
		if wantPending && !strings.Contains(eval.Reply, fmt.Sprintf("Вопрос %d из 3", i+2)) {
			t.Fatalf("answer %d lost next question: %s", i+1, eval.Reply)
		}
		if i == 1 && !strings.Contains(eval.Reply, "В твоём ответе") {
			t.Fatalf("unknown answer must receive a direct explanation, got: %s", eval.Reply)
		}
	}
	state, err := store.GetDialogState(context.Background(), code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if len(state.ComprehensionHistory) != MaxComprehensionQuestions {
		t.Fatalf("expected %d comprehension records, got %+v", MaxComprehensionQuestions, state.ComprehensionHistory)
	}
	return state
}

func TestOrchestratorRecommendsTeacherAfterFiveFailures(t *testing.T) {
	orch, spy, store := setupOrchestrator(t)
	ctx := context.Background()
	code := "SL-5FAIL1"

	var lastAttemptID int64
	for range 5 {
		res, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "compile_error.go"))
		if err != nil {
			t.Fatal(err)
		}
		waitAttempt(t, store, code, res.AttemptID)
		lastAttemptID = res.AttemptID
	}
	state, err := store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if state.HintLevel != 3 {
		t.Fatalf("expected max hint level 3, got %d", state.HintLevel)
	}
	last := waitAssistantMessage(t, store, code, lastAttemptID)
	if last.AgentRole != "hint" || !strings.Contains(last.Content, "обратиться к преподавателю") {
		t.Fatalf("expected teacher recommendation after 5 failures, got: %+v", last)
	}
}

func TestTasksRegistry(t *testing.T) {
	reg := testRegistry(t)
	lab, err := reg.Get("gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if len(lab.Meta.RequiredFunctions) != 2 {
		t.Fatalf("unexpected required functions: %+v", lab.Meta.RequiredFunctions)
	}
	sections := reg.Sections()
	if len(sections) != 3 {
		t.Fatalf("expected 3 sections, got %v", sections)
	}
}

func TestOrchestratorSubmitKeepsResultWhenLLMFails(t *testing.T) {
	orch, _, store := setupOrchestrator(t)
	ctx := context.Background()
	code := "SL-LLMF41"

	res, err := orch.HandleSubmit(ctx, failingLLM{}, code, "gradient_descent", readCode(t, "correct.go"))
	if err != nil {
		t.Fatalf("HandleSubmit returned error despite completed check: %v", err)
	}
	attempt := waitAttempt(t, store, code, res.AttemptID)
	if attempt.Status != runner.StatusPassed {
		t.Fatalf("expected passed attempt, got %+v", attempt)
	}
	state, err := store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if state.PendingComprehension {
		t.Fatalf("comprehension must not pend on LLM failure, got %+v", state)
	}
	last := waitAssistantMessage(t, store, code, res.AttemptID)
	if last.AgentRole != "orchestrator" {
		t.Fatalf("expected orchestrator fallback role, got %s", last.AgentRole)
	}
	if !strings.Contains(last.Content, "OK") && !strings.Contains(last.Content, "Зачтено") {
		t.Fatalf("reply lost test verdict: %s", last.Content)
	}
}

func TestComprehensionLifecycleLimitsQuestionsAndSurvivesRepeatPass(t *testing.T) {
	orch, spy, store := setupOrchestrator(t)
	ctx := context.Background()
	code := "SL-3QTEST"

	pass, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "correct.go"))
	if err != nil {
		t.Fatal(err)
	}
	waitAttempt(t, store, code, pass.AttemptID)
	state, err := store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if !state.PendingComprehension || len(state.ComprehensionQuestions) != MaxComprehensionQuestions {
		t.Fatalf("expected %d prepared questions, got %+v", MaxComprehensionQuestions, state)
	}

	first, err := orch.HandleChat(ctx, spy, code, "gradient_descent", "Код реализует итеративное обновление параметров.")
	if err != nil {
		t.Fatal(err)
	}
	if !first.State.PendingComprehension || !strings.Contains(first.Reply, "Вопрос 2 из 3") {
		t.Fatalf("expected second question after first answer, got %+v", first)
	}

	repeat, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "correct.go"))
	if err != nil {
		t.Fatal(err)
	}
	repeatAttempt := waitAttempt(t, store, code, repeat.AttemptID)
	if repeatAttempt.Status != runner.StatusPassed {
		t.Fatalf("expected repeated pass, got %+v", repeatAttempt)
	}
	state, err = store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if len(state.ComprehensionHistory) != 1 || state.ComprehensionQuestion != state.ComprehensionQuestions[1] {
		t.Fatalf("repeat pass must continue the second question, got %+v", state)
	}

	second, err := orch.HandleChat(ctx, spy, code, "gradient_descent", "Не знаю.")
	if err != nil {
		t.Fatal(err)
	}
	if !second.State.PendingComprehension || !strings.Contains(second.Reply, "Вопрос 3 из 3") || !strings.Contains(second.Reply, "В твоём ответе") {
		t.Fatalf("expected direct explanation and third question, got %+v", second)
	}
	third, err := orch.HandleChat(ctx, spy, code, "gradient_descent", "Состояние сохраняется в переменной sum.")
	if err != nil {
		t.Fatal(err)
	}
	if third.State.PendingComprehension || !strings.Contains(third.Reply, "Контроль понимания завершён") {
		t.Fatalf("expected completed comprehension, got %+v", third)
	}

	finished, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "correct.go"))
	if err != nil {
		t.Fatal(err)
	}
	finishedAttempt := waitAttempt(t, store, code, finished.AttemptID)
	if finishedAttempt.Status != runner.StatusPassed {
		t.Fatalf("expected passed status to persist, got %+v", finishedAttempt)
	}
	state, err = store.GetDialogState(ctx, code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	if state.PendingComprehension || len(state.ComprehensionHistory) != MaxComprehensionQuestions {
		t.Fatalf("completed comprehension must not start again, got %+v", state)
	}
	last := waitAssistantMessage(t, store, code, finished.AttemptID)
	if strings.Contains(last.Content, "Вопрос 1 из 3") || strings.Contains(last.Content, "Вопрос 4 из 3") {
		t.Fatalf("completed comprehension generated a new question: %s", last.Content)
	}
	if !strings.Contains(last.Content, "3 из 3") {
		t.Fatalf("repeat pass must mention completed progress: %s", last.Content)
	}
}

func TestComprehensionRejectsServiceFeedback(t *testing.T) {
	reg := testRegistry(t)
	task, err := reg.Get("gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	service := "Студент не ответил на вопрос. Стоит попросить его ещё раз объяснить назначение массива pow."

	scripted := &scriptedLLM{replies: []string{service, "Ты пока не раскрыл главную идею. Правильный ответ: параметры обновляются в направлении уменьшения ошибки."}}
	comp := NewComprehensionAgent(scripted, NewGuardrail(reg))
	feedback, err := comp.EvaluateAnswer(context.Background(), task, "Зачем нужен градиент?", "Не знаю.")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(feedback, "Студент не ответил") || strings.Contains(feedback, "Стоит попросить") {
		t.Fatalf("service feedback leaked to student: %s", feedback)
	}
	if !strings.Contains(feedback, "Ты") {
		t.Fatalf("retry must address the student directly: %s", feedback)
	}
	if scripted.Calls() != 2 {
		t.Fatalf("expected initial call and one retry, got %d", scripted.Calls())
	}

	repeated := &scriptedLLM{replies: []string{service, service}}
	comp = NewComprehensionAgent(repeated, NewGuardrail(reg))
	feedback, err = comp.EvaluateAnswer(context.Background(), task, "Зачем нужен градиент?", "Не знаю.")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(feedback, "Я получил твой ответ") || strings.Contains(feedback, "Студент не ответил") {
		t.Fatalf("unsafe fallback expected, got: %s", feedback)
	}
}

func TestParseNumberedQuestionsCapsAndDeduplicates(t *testing.T) {
	text := "1. Как устроен алгоритм?\n2) Какая структура данных важна?\n- Как устроен алгоритм?\n3. Что происходит на границе?\n4. Лишний вопрос?"
	questions := parseNumberedQuestions(text, MaxComprehensionQuestions)
	if len(questions) != 3 {
		t.Fatalf("expected 3 unique questions, got %v", questions)
	}
	if questions[2] != "Что происходит на границе?" {
		t.Fatalf("unexpected question order: %v", questions)
	}
}

func TestClassifyFastHandlesOnlyExplicitMessages(t *testing.T) {
	orch := &Orchestrator{}
	probe := &classifierProbe{}
	ctx := context.Background()

	if got := orch.classify(ctx, probe, "Напиши код TrainLinearRegression за меня"); got != "code_request" {
		t.Fatalf("expected code_request, got %q", got)
	}
	if got := orch.classify(ctx, probe, "Ошибка компиляции: несовпадение типов"); got != "hint" {
		t.Fatalf("expected hint, got %q", got)
	}
	if probe.calls != 0 {
		t.Fatalf("fast path must not call LLM, got %d calls", probe.calls)
	}

	if got := orch.classify(ctx, probe, "Объясни, пожалуйста, роль learning rate"); got != "theory" {
		t.Fatalf("ambiguous theory message must use LLM fallback, got %q", got)
	}
	if probe.calls != 1 {
		t.Fatalf("ambiguous message must call LLM once, got %d calls", probe.calls)
	}
}
