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
	if sub.Result.Status != runner.StatusFailed || sub.AgentRole != "hint" || sub.State.HintLevel != 1 {
		t.Fatalf("unexpected submit response: %+v", sub)
	}

	sub2, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "no_average.go"))
	if err != nil {
		t.Fatal(err)
	}
	if sub2.State.HintLevel != 2 {
		t.Fatalf("expected hint level 2 after second failure, got %d", sub2.State.HintLevel)
	}

	pass, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "pii_leak.go"))
	if err != nil {
		t.Fatal(err)
	}
	if pass.Result.Status != runner.StatusPassed || !pass.State.PendingComprehension {
		t.Fatalf("expected passed with pending comprehension, got %+v", pass)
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
	orch, spy, _ := setupOrchestrator(t)
	ctx := context.Background()
	code := "SL-5FAIL1"

	var last *SubmitResponse
	for range 5 {
		res, err := orch.HandleSubmit(ctx, spy, code, "gradient_descent", readCode(t, "compile_error.go"))
		if err != nil {
			t.Fatal(err)
		}
		last = res
	}
	if last.State.HintLevel != 3 {
		t.Fatalf("expected max hint level 3, got %d", last.State.HintLevel)
	}
	if !strings.Contains(last.Reply, "обратиться к преподавателю") {
		t.Fatalf("expected teacher recommendation after 5 failures, got: %s", last.Reply)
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
	if res.Result.Status != runner.StatusPassed || res.AgentRole != "orchestrator" || res.State.PendingComprehension {
		t.Fatalf("unexpected response on LLM failure: %+v", res)
	}
	if !strings.Contains(res.Reply, "зачтено") && !strings.Contains(res.Reply, "passed") {
		t.Fatalf("reply lost test verdict: %s", res.Reply)
	}
	attempt, err := store.LatestAttempt(ctx, code, "gradient_descent")
	if err != nil || attempt.Status != runner.StatusPassed {
		t.Fatalf("attempt not persisted: %+v, err=%v", attempt, err)
	}
}
