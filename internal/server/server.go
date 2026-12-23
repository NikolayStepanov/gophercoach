package server

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/yuin/goldmark"

	"gophercoach/internal/agent"
	"gophercoach/internal/config"
	"gophercoach/internal/llm"
	"gophercoach/internal/report"
	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
	"gophercoach/internal/web"
)

// Server связывает HTTP-маршруты, хранилище, оркестратор агентов и генератор отчётов.
type Server struct {
	cfg          *config.Config
	store        *storage.Store
	orch         *agent.Orchestrator
	registry     *tasks.Registry
	llmFactory   *llm.SessionFactory
	reports      *report.Generator
	verifier     CodeVerifier
	tmpl         *template.Template
	md           goldmark.Markdown
	loginLimiter *rateLimiter
	apiLimiter   *rateLimiter
	mux          *http.ServeMux
}

// New создаёт HTTP-сервер приложения и регистрирует маршруты.
func New(
	cfg *config.Config, store *storage.Store, orch *agent.Orchestrator, registry *tasks.Registry,
	llmFactory *llm.SessionFactory, reports *report.Generator, verifier CodeVerifier,
) (*Server, error) {
	tmpl, err := template.New("gophercoach").Funcs(template.FuncMap{
		"verdictCode":  templateVerdictCode,
		"verdictLabel": templateVerdictLabel,
	}).ParseFS(web.FS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	if llmFactory == nil {
		llmFactory = llm.NewSessionFactory(cfg)
	}
	s := &Server{
		cfg:          cfg,
		store:        store,
		orch:         orch,
		registry:     registry,
		llmFactory:   llmFactory,
		reports:      reports,
		verifier:     verifier,
		tmpl:         tmpl,
		md:           newMarkdownRenderer(),
		loginLimiter: newRateLimiter(10, time.Minute),
		apiLimiter:   newRateLimiter(120, time.Minute),
		mux:          http.NewServeMux(),
	}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	s.mux.Handle("GET /static/", http.FileServer(http.FS(web.FS)))
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /login", s.handleLoginPage)
	s.mux.HandleFunc("GET /help", s.handleHelp)
	s.mux.Handle("POST /login", s.limit(s.loginLimiter, http.HandlerFunc(s.handleLogin)))
	s.mux.HandleFunc("POST /logout", s.handleLogout)
	s.mux.HandleFunc("GET /{$}", s.handleWorkspacePage)

	s.mux.Handle("GET /api/v1/tasks/{id}/state", s.limit(s.apiLimiter, http.HandlerFunc(s.handleState)))
	s.mux.Handle("POST /api/v1/tasks/{id}/submit", s.limit(s.apiLimiter, http.HandlerFunc(s.handleSubmit)))
	s.mux.Handle("POST /api/v1/tasks/{id}/chat", s.limit(s.apiLimiter, http.HandlerFunc(s.handleChat)))
	s.mux.Handle("GET /api/v1/attempts/{id}/failed-test/{part}", s.limit(s.apiLimiter, http.HandlerFunc(s.handleFailedTestPart)))
	s.mux.Handle("POST /api/v1/providers/models", s.limit(s.loginLimiter, http.HandlerFunc(s.handleProviderModels)))

	s.mux.HandleFunc("GET /teacher", s.handleTeacher)
	s.mux.Handle("POST /teacher/login", s.limit(s.loginLimiter, http.HandlerFunc(s.handleTeacherLogin)))
	s.mux.HandleFunc("POST /teacher/grade", s.handleTeacherGrade)

	s.mux.HandleFunc("GET /api/v1/internal/students/{code}/summary", s.handleInternalSummary)
}

// Handler возвращает корневой http.Handler с перехватом паник.
func (s *Server) Handler() http.Handler {
	return s.recoverPanic(s.mux)
}

func (s *Server) limit(rl *rateLimiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rl.allow(clientIP(r)) {
			writeError(w, http.StatusTooManyRequests, "Слишком много запросов. Попробуйте через минуту.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic in HTTP handler", "path", r.URL.Path, "panic", rec)
				writeError(w, http.StatusInternalServerError, "Внутренняя ошибка сервера")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return fmt.Errorf("decode request json: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// statusString приводит значение статуса из шаблона (string или runner.Status) к строке.
func statusString(v any) string {
	switch s := v.(type) {
	case runner.Status:
		return string(s)
	case string:
		return s
	default:
		return fmt.Sprint(v)
	}
}

// templateVerdictCode/Label — адаптеры вердиктов для шаблонов; not_started — состояние сводки, а не вердикт раннера.
func templateVerdictCode(v any) string {
	if statusString(v) == "not_started" {
		return "—"
	}
	return runner.VerdictCode(runner.Status(statusString(v)))
}

func templateVerdictLabel(v any) string {
	if statusString(v) == "not_started" {
		return "Не начата"
	}
	return runner.VerdictLabel(runner.Status(statusString(v)))
}
