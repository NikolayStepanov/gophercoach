package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"socratlab/internal/agent"
	"socratlab/internal/config"
	"socratlab/internal/llm"
	"socratlab/internal/maxbot"
	"socratlab/internal/report"
	"socratlab/internal/runner"
	"socratlab/internal/storage"
)

type e2eEnv struct {
	ctx        context.Context
	maxStore   *storage.MaxBotStore
	appStore   *storage.Store
	appURL     string
	resultsDir string
	client     *http.Client
}

func setupE2E(t *testing.T) *e2eEnv {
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

	appStore, err := storage.OpenApp(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = appStore.Close() })

	r, err := runner.New("local", runner.Options{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	resultsDir := filepath.Join(tmp, "results")
	reports := report.NewGenerator(appStore, resultsDir)
	orch := agent.NewOrchestrator(appStore, &llm.MockClient{}, r, func(ctx context.Context, studentCode, labID string) {
		if repErr := reports.Generate(ctx, studentCode, labID); repErr != nil {
			t.Errorf("generate report: %v", repErr)
		}
	})

	cfg := &config.Config{
		SessionSecret:    "test-session-secret",
		TeacherToken:     "test-teacher-token",
		InternalAPIToken: "internal-secret",
	}
	verifier, err := NewCodeVerifier(botSrv.URL, "internal-secret", "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg, appStore, orch, reports, verifier)
	if err != nil {
		t.Fatal(err)
	}
	appSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(appSrv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	noRedirect := func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }

	return &e2eEnv{
		ctx:        ctx,
		maxStore:   maxStore,
		appStore:   appStore,
		appURL:     appSrv.URL,
		resultsDir: resultsDir,
		client:     &http.Client{Jar: jar, CheckRedirect: noRedirect},
	}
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

func passLab(t *testing.T, env *e2eEnv) {
	t.Helper()
	resp := postJSON(t, env.client, env.appURL+"/api/v1/labs/gradient_descent/submit", map[string]string{"code": readFixture(t, "wrong_sign.go")})
	var subResp agent.SubmitResponse
	decodeBody(t, resp, &subResp)
	if subResp.Result.Status != runner.StatusFailed {
		t.Fatalf("expected failed, got %+v", subResp.Result)
	}

	resp = postJSON(t, env.client, env.appURL+"/api/v1/labs/gradient_descent/submit", map[string]string{"code": readFixture(t, "correct.go")})
	decodeBody(t, resp, &subResp)
	if subResp.Result.Status != runner.StatusPassed || !subResp.State.PendingComprehension {
		t.Fatalf("expected passed, got %+v", subResp)
	}

	resp = postJSON(t, env.client, env.appURL+"/api/v1/labs/gradient_descent/chat", map[string]string{"message": "Градиент вычитают, чтобы уменьшить ошибку."})
	var chatResp agent.ChatResponse
	decodeBody(t, resp, &chatResp)
	if chatResp.AgentRole != "comprehension" || chatResp.State.PendingComprehension {
		t.Fatalf("expected comprehension feedback, got %+v", chatResp)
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
	if !strings.Contains(string(reportRaw), "Пройдена (`passed`)") || !strings.Contains(string(reportRaw), "func TrainLinearRegression") {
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
		"lab_id":       {"gradient_descent"},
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
}

func TestLabPageAndChatRendering(t *testing.T) {
	env := setupE2E(t)
	env.issueAndLogin(t)

	resp, err := env.client.Get(env.appURL + "/")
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

	resp = postJSON(t, env.client, env.appURL+"/api/v1/labs/gradient_descent/chat", map[string]string{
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

	resp, err = env.client.Get(env.appURL + "/api/v1/labs/gradient_descent/state")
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
