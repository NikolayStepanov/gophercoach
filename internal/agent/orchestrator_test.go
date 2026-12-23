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

	eval, err := orch.HandleChat(ctx, spy, code, "gradient_descent", "Градиент вычитают, потому что он показывает направление роста ошибки.")
	if err != nil {
		t.Fatal(err)
	}
	if eval.AgentRole != "comprehension" || eval.State.PendingComprehension {
		t.Fatalf("expected comprehension evaluation, got %+v", eval)
	}

	payload := spy.allPayloads()
	for _, forbidden := range []string{"Иванов", "ivan@example.com", "SL-7K9P2M", "IvanIvanov", "+7 (912)"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("PII %q leaked to LLM payload:\n%s", forbidden, payload)
		}
	}

	msgs, err := store.ListMessages(ctx, code, "gradient_descent", 20)
	if err != nil || len(msgs) != 9 {
		t.Fatalf("expected 9 stored messages, got %d (err=%v)", len(msgs), err)
	}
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
