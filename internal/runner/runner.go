package runner

import (
	"context"
	"fmt"
	"time"

	"gophercoach/internal/tasks"
)

// Status — итоговый статус автоматической проверки решения.
type Status string

const (
	// StatusPassed означает, что все автотесты пройдены.
	StatusPassed Status = "passed"
	// StatusFailed означает, что часть автотестов не прошла.
	StatusFailed Status = "failed"
	// StatusCompileError означает ошибку компиляции решения.
	StatusCompileError Status = "compile_error"
	// StatusTimeout означает превышение лимита времени выполнения.
	StatusTimeout Status = "timeout"
	// StatusRejected означает отклонение решения до запуска (валидация).
	StatusRejected Status = "rejected"
)

// MaxCodeSize — максимально допустимый размер файла решения в байтах.
const MaxCodeSize = 64 * 1024

// LintWarning — рекомендательное замечание линтера к коду студента.
type LintWarning struct {
	Linter  string `json:"linter"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}

// TestResult — структурированный результат проверки решения.
type TestResult struct {
	Status       Status        `json:"status"`
	Passed       int           `json:"passed"`
	Total        int           `json:"total"`
	FailedTests  []string      `json:"failed_tests,omitempty"`
	Output       string        `json:"output,omitempty"`
	LintWarnings []LintWarning `json:"lint_warnings,omitempty"`
	Duration     time.Duration `json:"duration"`
}

// Options настраивает таймауты, параллелизм и пути раннера.
type Options struct {
	Timeout         time.Duration
	MaxConcurrent   int
	StudentLintPath string
	DockerImage     string
}

// Runner проверяет решение студента и возвращает структурированный результат.
type Runner interface {
	Check(ctx context.Context, task *tasks.Task, code string) (*TestResult, error)
}

// New создаёт локальный или контейнерный раннер по значению mode.
func New(mode string, opts Options) (Runner, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = 2
	}
	switch mode {
	case "", "local":
		return &LocalRunner{opts: opts, sem: make(chan struct{}, opts.MaxConcurrent)}, nil
	case "docker":
		if opts.DockerImage == "" {
			opts.DockerImage = "golang:1.27.5-alpine"
		}
		return &DockerRunner{opts: opts, sem: make(chan struct{}, opts.MaxConcurrent)}, nil
	default:
		return nil, fmt.Errorf("unknown runner mode %q", mode)
	}
}
