package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/yuin/goldmark"

	"socratlab/internal/agent"
	"socratlab/internal/config"
	"socratlab/internal/report"
	"socratlab/internal/storage"
	"socratlab/internal/web"
)

// Server связывает HTTP-маршруты, хранилище, оркестратор агентов и генератор отчётов.
type Server struct {
	cfg          *config.Config
	store        *storage.Store
	orch         *agent.Orchestrator
	reports      *report.Generator
	verifier     CodeVerifier
	tmpl         *template.Template
	md           goldmark.Markdown
	loginLimiter *rateLimiter
	apiLimiter   *rateLimiter
	mux          *http.ServeMux
}

// New создаёт HTTP-сервер приложения и регистрирует маршруты.
func New(cfg *config.Config, store *storage.Store, orch *agent.Orchestrator, reports *report.Generator, verifier CodeVerifier) (*Server, error) {
	tmpl, err := template.ParseFS(web.FS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	s := &Server{
		cfg:          cfg,
		store:        store,
		orch:         orch,
		reports:      reports,
		verifier:     verifier,
		tmpl:         tmpl,
		md:           goldmark.New(),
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
	s.mux.Handle("POST /login", s.limit(s.loginLimiter, http.HandlerFunc(s.handleLogin)))
	s.mux.HandleFunc("POST /logout", s.handleLogout)
	s.mux.HandleFunc("GET /{$}", s.handleLabPage)

	s.mux.Handle("GET /api/v1/labs/{id}/state", s.limit(s.apiLimiter, http.HandlerFunc(s.handleState)))
	s.mux.Handle("POST /api/v1/labs/{id}/submit", s.limit(s.apiLimiter, http.HandlerFunc(s.handleSubmit)))
	s.mux.Handle("POST /api/v1/labs/{id}/chat", s.limit(s.apiLimiter, http.HandlerFunc(s.handleChat)))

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

func (s *Server) renderMarkdown(md string) template.HTML {
	var buf bytes.Buffer
	if err := s.md.Convert([]byte(md), &buf); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(md) + "</pre>") // #nosec G203 -- escaped fallback
	}
	return template.HTML(buf.String()) // #nosec G203 -- goldmark escapes raw HTML by default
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
