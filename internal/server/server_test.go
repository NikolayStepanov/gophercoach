package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gophercoach/internal/agent"
	"gophercoach/internal/config"
	"gophercoach/internal/llm"
	"gophercoach/internal/maxbot"
	"gophercoach/internal/report"
	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

type e2eEnv struct {
	ctx        context.Context
	maxStore   *storage.MaxBotStore
	appStore   *storage.Store
	appURL     string
	dbPath     string
	resultsDir string
	client     *http.Client
}

func setupE2E(t *testing.T) *e2eEnv {
	t.Helper()
	return setupE2EWithConfig(t, nil)
}

func setupE2EWithConfig(t *testing.T, cfg *config.Config) *e2eEnv {
	t.Helper()
	tmp := t.TempDir()
	ctx := context.Background()

	maxStore, err := storage.OpenMaxBot(filepath.Join(tmp, "maxbot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = maxStore.Close() })

	botSrv := httptest.NewServer(maxbot.NewInternalHandler(maxStore, "internal-secret"))
	t.Cleanup(botSrv.Close)

	dbPath := filepath.Join(tmp, "app.db")
	appStore, err := storage.OpenApp(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = appStore.Close() })

	r, err := runner.New("local", runner.Options{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := tasks.New(tasks.Options{Dir: filepath.Join("..", "..", "testdata", "tasks")})
	if err != nil {
		t.Fatal(err)
	}
	resultsDir := filepath.Join(tmp, "results")
	reports := report.NewGenerator(appStore, registry, resultsDir)
	orch := agent.NewOrchestrator(appStore, r, registry, func(ctx context.Context, studentCode, taskID string) {
		if repErr := reports.Generate(ctx, studentCode, taskID); repErr != nil {
			t.Errorf("generate report: %v", repErr)
		}
	})

	if cfg == nil {
		cfg = &config.Config{
			SessionSecret:    "test-session-secret",
			TeacherToken:     "test-teacher-token",
			InternalAPIToken: "internal-secret",
			LLMProvider:      "mock",
		}
	}
	llmFactory := llm.NewSessionFactory(cfg)
	verifier, err := NewCodeVerifier(botSrv.URL, "internal-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, appStore, orch, registry, llmFactory, reports, verifier)
	if err != nil {
		t.Fatal(err)
	}
	appSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(appSrv.Close)

	return &e2eEnv{
		ctx:        ctx,
		maxStore:   maxStore,
		appStore:   appStore,
		appURL:     appSrv.URL,
		dbPath:     dbPath,
		resultsDir: resultsDir,
		client:     newCookieClient(),
	}
}

func newCookieClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	noRedirect := func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return &http.Client{Jar: jar, CheckRedirect: noRedirect}
}

func (e *e2eEnv) issueAndLogin(t *testing.T) string {
	t.Helper()
	resp, err := e.client.PostForm(e.appURL+"/login", url.Values{"student_code": {"SL-XXXXXX"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unissued code got %d, want 403", resp.StatusCode)
	}

	binding, err := e.maxStore.GetOrCreate(e.ctx, 1001, "ivan", "Иван Тестовый")
	if err != nil {
		t.Fatal(err)
	}
	resp, err = e.client.PostForm(e.appURL+"/login", url.Values{"student_code": {binding.StudentCode}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("valid login got %d, want 303", resp.StatusCode)
	}
	return binding.StudentCode
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "gradient_descent", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func submitAndWait(t *testing.T, env *e2eEnv, code string, wantStatus runner.Status) {
	t.Helper()
	resp := postJSON(t, env.client, env.appURL+"/api/v1/tasks/gradient_descent/submit", map[string]string{"code": code})
	var subResp agent.SubmitResponse
	decodeBody(t, resp, &subResp)
	if subResp.Status != runner.StatusChecking {
		t.Fatalf("expected checking status, got %+v", subResp)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		stateResp, err := env.client.Get(env.appURL + "/api/v1/tasks/gradient_descent/state")
		if err != nil {
			t.Fatal(err)
		}
		var st struct {
			Attempts []storage.Attempt `json:"attempts"`
		}
		raw, err := io.ReadAll(stateResp.Body)
		_ = stateResp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &st); err != nil {
			t.Fatal(err)
		}
		for _, a := range st.Attempts {
			if a.ID != subResp.AttemptID || a.Status == runner.StatusChecking {
				continue
			}
			if a.Status != wantStatus {
				t.Fatalf("attempt %d: expected status %s, got %+v", a.ID, wantStatus, a)
			}
			return
		}
	}
	t.Fatalf("attempt %d did not finish in time", subResp.AttemptID)
}

func waitPendingComprehension(t *testing.T, env *e2eEnv, want bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		stateResp, err := env.client.Get(env.appURL + "/api/v1/tasks/gradient_descent/state")
		if err != nil {
			t.Fatal(err)
		}
		var state struct {
			State storage.DialogState `json:"state"`
		}
		raw, err := io.ReadAll(stateResp.Body)
		_ = stateResp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		if state.State.PendingComprehension == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("pending_comprehension did not become %v", want)
}

func passLab(t *testing.T, env *e2eEnv) {
	t.Helper()
	submitAndWait(t, env, readFixture(t, "wrong_sign.go"), runner.StatusFailed)
	submitAndWait(t, env, readFixture(t, "correct.go"), runner.StatusPassed)
	waitPendingComprehension(t, env, true)

	answers := []string{
		"Градиент вычитают, потому что он показывает направление роста ошибки.",
		"Не знаю.",
		"Усреднение по примерам делает шаг независимым от размера датасета.",
	}
	for i, answer := range answers {
		resp := postJSON(t, env.client, env.appURL+"/api/v1/tasks/gradient_descent/chat", map[string]string{"message": answer})
		var chatResp agent.ChatResponse
		decodeBody(t, resp, &chatResp)
		wantPending := i < agent.MaxComprehensionQuestions-1
		if chatResp.AgentRole != "comprehension" || chatResp.State.PendingComprehension != wantPending {
			t.Fatalf("comprehension answer %d: got %+v", i+1, chatResp)
		}
	}
}

func TestStudentWorkspaceNavigation(t *testing.T) {
	env := setupE2E(t)
	env.issueAndLogin(t)

	get := func(t *testing.T, url string) string {
		t.Helper()
		resp, err := env.client.Get(env.appURL + url)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status %d", url, resp.StatusCode)
		}
		return string(body)
	}

	page := get(t, "/")
	for _, want := range []string{`id="section-nav"`, `id="task-nav"`, "Лабораторные", "Обучение", "Контест", "Мои посылки"} {
		if !strings.Contains(page, want) {
			t.Fatalf("workspace page missing %q", want)
		}
	}
	if strings.Contains(page, `class="sections"`) {
		t.Fatal("old flat .sections nav must be gone")
	}

	// Раздел по умолчанию — первый (lab): открыта его задача по умолчанию.
	if !strings.Contains(page, `<option value="lab" selected>`) {
		t.Fatal("default section lab must be selected")
	}

	// ?section=contest: открывается первая задача контеста, активен раздел contest.
	page = get(t, "/?section=contest")
	if !strings.Contains(page, `<option value="contest" selected>`) {
		t.Fatal("section=contest must select the contest tab")
	}
	if !strings.Contains(page, `<option value="two_sum" selected>`) {
		t.Fatal("section=contest must open its default task")
	}

	// ?task=reverse_slice: активен раздел training и подсвечена задача.
	page = get(t, "/?task=reverse_slice")
	if !strings.Contains(page, `<option value="training" selected>`) {
		t.Fatal("task=reverse_slice must activate the training tab")
	}
	if !strings.Contains(page, `<option value="reverse_slice" selected>`) {
		t.Fatal("task=reverse_slice must be the selected task")
	}
}

func TestStudentLabFlow(t *testing.T) {
	env := setupE2E(t)

	resp, err := env.client.Get(env.appURL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: %v", err)
	}
	_ = resp.Body.Close()

	code := env.issueAndLogin(t)

	resp, err = env.client.Get(env.appURL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "code-editor") {
		t.Fatalf("lab page failed: status=%d", resp.StatusCode)
	}

	passLab(t, env)

	reportPath := filepath.Join(env.resultsDir, code, "gradient_descent", "report.md")
	reportRaw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("report not generated: %v", err)
	}
	if !strings.Contains(string(reportRaw), "OK — Зачтено") || !strings.Contains(string(reportRaw), "func TrainLinearRegression") {
		t.Fatalf("unexpected report content:\n%s", string(reportRaw))
	}
}

func TestTeacherGradingAndInternalSummary(t *testing.T) {
	env := setupE2E(t)
	code := env.issueAndLogin(t)
	passLab(t, env)

	resp, err := env.client.PostForm(env.appURL+"/teacher/login", url.Values{"token": {"test-teacher-token"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("teacher login got %d", resp.StatusCode)
	}

	resp, err = env.client.PostForm(env.appURL+"/teacher/grade", url.Values{
		"student_code": {code},
		"task_id":      {"gradient_descent"},
		"grade":        {"5"},
		"comment":      {"Отличная работа"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save grade got %d", resp.StatusCode)
	}

	req, err := http.NewRequestWithContext(env.ctx, http.MethodGet, env.appURL+"/api/v1/internal/students/"+code+"/summary", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Internal-Token", "internal-secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var sum storage.StudentSummary
	decodeBody(t, resp, &sum)
	if sum.Grade != "5" || sum.Status != "passed" || sum.Attempts != 2 {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	reportPath := filepath.Join(env.resultsDir, code, "gradient_descent", "report.md")
	reportRaw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reportRaw), "**Оценка:** 5") || !strings.Contains(string(reportRaw), "Отличная работа") {
		t.Fatalf("grade not written to report:\n%s", string(reportRaw))
	}

	cardResp, err := env.client.Get(env.appURL + "/teacher?student=" + code)
	if err != nil {
		t.Fatal(err)
	}
	cardRaw, _ := io.ReadAll(cardResp.Body)
	_ = cardResp.Body.Close()
	if !strings.Contains(string(cardRaw), "WA · Неверный ответ") || !strings.Contains(string(cardRaw), "OK · Зачтено") {
		t.Fatalf("teacher student card missing attempt verdicts:\n%s", string(cardRaw))
	}
}

func TestHelpPage(t *testing.T) {
	env := setupE2E(t)

	resp, err := env.client.Get(env.appURL + "/help")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("help page got %d", resp.StatusCode)
	}
	page := string(body)
	for _, want := range []string{"О сервисе", "Как работать с платформой", "Панель преподавателя", "Лицензия", "MIT"} {
		if !strings.Contains(page, want) {
			t.Errorf("expected %q in help page", want)
		}
	}
}

func TestLabPageAndChatRendering(t *testing.T) {
	env := setupE2E(t)

	resp, err := env.client.Get(env.appURL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	loginRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(loginRaw), `name="api_key"`) || !strings.Contains(string(loginRaw), "симулятор ИИ") {
		t.Fatalf("mock login page should not ask for API key: %s", loginRaw)
	}

	env.issueAndLogin(t)

	resp, err = env.client.Get(env.appURL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	page := string(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("lab page got %d", resp.StatusCode)
	}
	for _, want := range []string{
		`data-tab="task"`, `data-tab="history"`, `data-tab="solution"`, `data-tab="chat"`,
		`id="panel-materials"`, `id="panel-solution"`, `id="panel-chat"`,
		`vendor/katex/katex.min.css`, `vendor/katex/katex.min.js`, `class="math-display"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("expected %q in lab page", want)
		}
	}
	if strings.Contains(page, `data-tab="theory"`) {
		t.Error("theory tab should be removed from lab page")
	}

	for _, asset := range []string{"/static/vendor/katex/katex.min.js", "/static/vendor/katex/katex.min.css"} {
		resp, err = env.client.Get(env.appURL + asset)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("asset %s got %d, want 200", asset, resp.StatusCode)
		}
	}

	resp = postJSON(t, env.client, env.appURL+"/api/v1/tasks/gradient_descent/chat", map[string]string{
		"message": "<script>alert(1)</script> Объясни скорость обучения lr",
	})
	var chatResp struct {
		Reply     string `json:"reply"`
		ReplyHTML string `json:"reply_html"`
	}
	decodeBody(t, resp, &chatResp)
	if !strings.Contains(chatResp.Reply, "`lr`") || !strings.Contains(chatResp.ReplyHTML, "<code>lr</code>") {
		t.Fatalf("unexpected chat reply_html: %+v", chatResp)
	}

	resp, err = env.client.Get(env.appURL + "/api/v1/tasks/gradient_descent/state")
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Messages []struct {
			Role        string `json:"role"`
			Content     string `json:"content"`
			ContentHTML string `json:"content_html"`
		} `json:"messages"`
	}
	decodeBody(t, resp, &state)
	if len(state.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(state.Messages))
	}
	if state.Messages[0].Role != "user" || state.Messages[0].ContentHTML != "" {
		t.Errorf("user message must not have rendered html: %+v", state.Messages[0])
	}
	if state.Messages[1].Role != "assistant" || !strings.Contains(state.Messages[1].ContentHTML, "<code>lr</code>") {
		t.Errorf("assistant message missing rendered html: %+v", state.Messages[1])
	}
}

func newFakeOpenAIServer(t *testing.T, keys ...string) (*httptest.Server, *[]string, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var chatAuths []string
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed["Bearer "+k] = true
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/models":
			if !allowed[auth] {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
		case "/chat/completions":
			mu.Lock()
			chatAuths = append(chatAuths, auth)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]string{"role": "assistant", "content": "Проверь знак перед градиентом."}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &chatAuths, &mu
}

func postLogin(t *testing.T, client *http.Client, appURL string, form url.Values) *http.Response {
	t.Helper()
	resp, err := client.PostForm(appURL+"/login", form)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func assertNoSecretsOnDisk(t *testing.T, env *e2eEnv, secrets ...string) {
	t.Helper()
	for _, path := range []string{env.dbPath, env.dbPath + "-wal"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		for _, secret := range secrets {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("API key %q persisted in %s", secret, path)
			}
		}
	}
}

func TestProviderModelsEndpoint(t *testing.T) {
	upstream, _, _ := newFakeOpenAIServer(t, "sk-good-key")
	env := setupE2EWithConfig(t, &config.Config{
		SessionSecret:    "test-session-secret",
		TeacherToken:     "test-teacher-token",
		InternalAPIToken: "internal-secret",
		LLMProvider:      "openai",
		OpenAIBaseURL:    upstream.URL,
		OpenAIModel:      "test-model",
	})

	post := func(t *testing.T, body string) *http.Response {
		t.Helper()
		resp, err := http.Post(env.appURL+"/api/v1/providers/models", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	t.Run("catalog with default prepended", func(t *testing.T) {
		resp := post(t, `{"provider":"openai","api_key":"sk-good-key"}`)
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("got %d", resp.StatusCode)
		}
		var out struct {
			Models []struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"models"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if len(out.Models) == 0 || out.Models[0].ID != "test-model" {
			t.Fatalf("default model must be first: %+v", out.Models)
		}
	})

	t.Run("rejected key", func(t *testing.T) {
		resp := post(t, `{"provider":"openai","api_key":"sk-bad-key"}`)
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", resp.StatusCode)
		}
	})

	t.Run("invalid provider", func(t *testing.T) {
		resp := post(t, `{"provider":"nope","api_key":"sk-good-key"}`)
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("got %d, want 400", resp.StatusCode)
		}
	})
}

func TestStudentAPIKeySessions(t *testing.T) {
	const (
		key1 = "sk-student-one-secret-key-1111111111"
		key2 = "sk-student-two-secret-key-2222222222"
	)
	upstream, chatAuths, mu := newFakeOpenAIServer(t, key1, key2)
	env := setupE2EWithConfig(t, &config.Config{
		SessionSecret:    "test-session-secret",
		TeacherToken:     "test-teacher-token",
		InternalAPIToken: "internal-secret",
		LLMProvider:      "openai",
		OpenAIBaseURL:    upstream.URL,
		OpenAIModel:      "test-model",
	})

	b1, err := env.maxStore.GetOrCreate(env.ctx, 2001, "s1", "Студент Один")
	if err != nil {
		t.Fatal(err)
	}
	b2, err := env.maxStore.GetOrCreate(env.ctx, 2002, "s2", "Студент Два")
	if err != nil {
		t.Fatal(err)
	}
	client1 := newCookieClient()
	client2 := newCookieClient()

	resp, err := client1.Get(env.appURL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	loginPage, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(loginPage), `name="api_key"`) || !strings.Contains(string(loginPage), `value="gigachat"`) {
		t.Fatalf("login page missing provider/key fields: %s", loginPage)
	}

	resp = postLogin(t, client1, env.appURL, url.Values{"student_code": {b1.StudentCode}, "provider": {"openai"}})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("login without key got %d, want 400", resp.StatusCode)
	}

	resp = postLogin(t, client1, env.appURL, url.Values{
		"student_code": {b1.StudentCode}, "provider": {"openai"}, "api_key": {"sk-wrong-key-000000000000"},
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("login with rejected key got %d, want 401", resp.StatusCode)
	}

	for _, tc := range []struct {
		client *http.Client
		code   string
		key    string
	}{{client1, b1.StudentCode, key1}, {client2, b2.StudentCode, key2}} {
		resp = postLogin(t, tc.client, env.appURL, url.Values{
			"student_code": {tc.code}, "provider": {"openai"}, "api_key": {tc.key},
		})
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("valid login got %d, want 303", resp.StatusCode)
		}
		var found bool
		for _, c := range resp.Cookies() {
			if c.Name == llmCookie {
				found = true
				if !c.HttpOnly || strings.Contains(c.Value, tc.key) {
					t.Fatalf("llm cookie must be HttpOnly and encrypted: %+v", c)
				}
			}
		}
		if !found {
			t.Fatal("llm cookie not set")
		}
	}

	resp = postJSON(t, client1, env.appURL+"/api/v1/tasks/gradient_descent/chat", map[string]string{"message": "Объясни знак градиента"})
	_ = resp.Body.Close()
	resp = postJSON(t, client2, env.appURL+"/api/v1/tasks/gradient_descent/chat", map[string]string{"message": "Объясни скорость обучения"})
	_ = resp.Body.Close()

	mu.Lock()
	wantAuths := []string{"Bearer " + key1, "Bearer " + key1, "Bearer " + key2, "Bearer " + key2}
	if len(*chatAuths) != len(wantAuths) {
		t.Fatalf("got %d upstream chat calls, want %d", len(*chatAuths), len(wantAuths))
	}
	for i, want := range wantAuths {
		if (*chatAuths)[i] != want {
			t.Fatalf("call %d used %q, want %q", i, (*chatAuths)[i], want)
		}
	}
	mu.Unlock()

	u1, _ := url.Parse(env.appURL)
	cookies := client1.Jar.Cookies(u1)
	for i := range cookies {
		if cookies[i].Name == llmCookie {
			cookies[i].Value = cookies[i].Value[:len(cookies[i].Value)-2] + "AA"
		}
	}
	client1.Jar.SetCookies(u1, cookies)
	resp, err = client1.Post(env.appURL+"/api/v1/tasks/gradient_descent/chat", "application/json", strings.NewReader(`{"message":"привет"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tampered llm cookie got %d, want 401", resp.StatusCode)
	}

	resp, err = client2.PostForm(env.appURL+"/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	u2, _ := url.Parse(env.appURL)
	for _, c := range client2.Jar.Cookies(u2) {
		if c.Name == llmCookie && c.Value != "" {
			t.Fatalf("logout did not clear llm cookie: %+v", c)
		}
	}

	assertNoSecretsOnDisk(t, env, key1, key2)
}

func TestFailedTestPartDownload(t *testing.T) {
	env := setupE2E(t)
	code := env.issueAndLogin(t)

	wrong := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"NO\") }\n"
	resp := postJSON(t, env.client, env.appURL+"/api/v1/tasks/two_sum/submit", map[string]string{"code": wrong})
	var subResp agent.SubmitResponse
	decodeBody(t, resp, &subResp)

	var attemptID int64
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		att, err := env.appStore.GetAttempt(env.ctx, subResp.AttemptID)
		if err != nil {
			t.Fatal(err)
		}
		if att.Status == runner.StatusChecking {
			continue
		}
		if att.Status != runner.StatusFailed {
			t.Fatalf("attempt %d: expected %s, got %+v", subResp.AttemptID, runner.StatusFailed, att)
		}
		attemptID = att.ID
		break
	}
	if attemptID == 0 {
		t.Fatalf("attempt %d did not finish in time", subResp.AttemptID)
	}
	att, err := env.appStore.GetAttempt(env.ctx, attemptID)
	if err != nil {
		t.Fatal(err)
	}
	if len(att.Details.FailedCases) != 1 {
		t.Fatalf("expected 1 failed case, got %+v", att.Details)
	}
	testName := att.Details.FailedCases[0].Name
	inputWant, err := os.ReadFile(filepath.Join("..", "..", "testdata", "tasks", "two_sum", "tests", testName))
	if err != nil {
		t.Fatal(err)
	}
	ansWant, err := os.ReadFile(filepath.Join("..", "..", "testdata", "tasks", "two_sum", "tests", testName+".a"))
	if err != nil {
		t.Fatal(err)
	}

	dl := func(t *testing.T, client *http.Client, id int64, part string) (int, string, string) {
		t.Helper()
		resp, rerr := client.Get(fmt.Sprintf("%s/api/v1/attempts/%d/failed-test/%s", env.appURL, id, part))
		if rerr != nil {
			t.Fatal(rerr)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Disposition"), string(body)
	}

	// Владелец посылки скачивает вход и выход целиком, без маркеров обрезки.
	for part, want := range map[string]string{"input": string(inputWant), "expected": string(ansWant)} {
		status, cd, body := dl(t, env.client, attemptID, part)
		if status != http.StatusOK {
			t.Fatalf("owner download %s: status %d", part, status)
		}
		if !strings.Contains(cd, "attachment") {
			t.Fatalf("owner download %s: Content-Disposition %q", part, cd)
		}
		if body != want {
			t.Fatalf("owner download %s: body does not match test file %q", part, testName)
		}
		if strings.Contains(body, "вывод обрезан") {
			t.Fatalf("owner download %s: truncation marker in full file", part)
		}
	}

	// Неизвестная часть, аноним и чужая сессия файла не получают.
	if status, _, _ := dl(t, env.client, attemptID, "actual"); status != http.StatusNotFound {
		t.Fatalf("invalid part: status %d, want 404", status)
	}
	if status, _, _ := dl(t, newCookieClient(), attemptID, "input"); status != http.StatusUnauthorized {
		t.Fatalf("anonymous download: status %d, want 401", status)
	}

	// Другой студент не имеет доступа к чужой попытке.
	other, err := env.maxStore.GetOrCreate(env.ctx, 1002, "petr", "Пётр Тестовый")
	if err != nil {
		t.Fatal(err)
	}
	otherClient := newCookieClient()
	loginResp := postLogin(t, otherClient, env.appURL, url.Values{"student_code": {other.StudentCode}})
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("second student login got %d, want 303", loginResp.StatusCode)
	}
	if status, _, _ := dl(t, otherClient, attemptID, "input"); status != http.StatusUnauthorized {
		t.Fatalf("other student download: status %d, want 401", status)
	}

	// Преподаватель скачивает файл посылки любого студента.
	teacherClient := newCookieClient()
	tResp, err := teacherClient.PostForm(env.appURL+"/teacher/login", url.Values{"token": {"test-teacher-token"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = tResp.Body.Close()
	if tResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("teacher login got %d, want 303", tResp.StatusCode)
	}
	if status, _, body := dl(t, teacherClient, attemptID, "input"); status != http.StatusOK || body != string(inputWant) {
		t.Fatalf("teacher download: status %d", status)
	}

	// Попытка без упавшего stdio-теста и несуществующая попытка → 404.
	plainID, err := env.appStore.CreateAttempt(env.ctx, &storage.Attempt{
		StudentCode: code,
		TaskID:      "two_sum",
		Code:        wrong,
		Status:      runner.StatusChecking,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.appStore.UpdateAttempt(env.ctx, plainID, &storage.AttemptUpdate{
		Status: runner.StatusPassed, PassedTests: 3, TotalTests: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := dl(t, env.client, plainID, "input"); status != http.StatusNotFound {
		t.Fatalf("attempt without failed case: status %d, want 404", status)
	}
	if status, _, _ := dl(t, env.client, 999999, "input"); status != http.StatusNotFound {
		t.Fatalf("missing attempt: status %d, want 404", status)
	}
}

func postJSON(t *testing.T, client *http.Client, endpoint string, payload any) *http.Response {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Post(endpoint, "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func decodeBody(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decode response: %v\n%s", err, string(raw))
	}
}
