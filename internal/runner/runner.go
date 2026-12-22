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
	// StatusChecking означает, что посылка принята и проверка ещё идёт.
	StatusChecking Status = "checking"
	// StatusPassed означает, что все автотесты пройдены.
	StatusPassed Status = "passed"
	// StatusFailed означает, что часть автотестов не прошла.
	StatusFailed Status = "failed"
	// StatusCompileError означает ошибку компиляции решения.
	StatusCompileError Status = "compile_error"
	// StatusTimeout означает превышение лимита времени выполнения.
	StatusTimeout Status = "timeout"
	// StatusRuntimeError означает аварийное завершение (panic или ненулевой код возврата).
	StatusRuntimeError Status = "runtime_error"
	// StatusLintFailed означает, что линтер нашёл замечания и остановил проверку.
	StatusLintFailed Status = "lint_failed"
	// StatusRejected означает отклонение решения до запуска (валидация).
	StatusRejected Status = "rejected"
	// StatusInternalError означает сбой инфраструктуры проверки.
	StatusInternalError Status = "internal_error"
)

// StageStatus — исход одного этапа пайплайна проверки.
type StageStatus string

const (
	// StageOK означает, что этап пайплайна прошёл.
	StageOK StageStatus = "ok"
	// StageFailed означает, что этап упал и остановил проверку.
	StageFailed StageStatus = "failed"
	// StageSkipped означает, что этап не запускался из-за падения предыдущего.
	StageSkipped StageStatus = "skipped"
)

// StageResult — результат одного этапа пайплайна проверки.
type StageResult struct {
	Name   string      `json:"name"`
	Status StageStatus `json:"status"`
	Detail string      `json:"detail,omitempty"`
}

// FailedTestSource — исходник упавшей тест-функции для показа студенту.
type FailedTestSource struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// FailedCase — детали упавшего теста «вход/вывод» для показа студенту.
type FailedCase struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	Input    string `json:"input,omitempty"`
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
}

// AttemptDetails — дополнительные данные попытки: исходы этапов и детали упавших тестов.
type AttemptDetails struct {
	Stages            []StageResult      `json:"stages,omitempty"`
	FailedTestSources []FailedTestSource `json:"failed_test_sources,omitempty"`
	FailedCases       []FailedCase       `json:"failed_cases,omitempty"`
}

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
	Status            Status             `json:"status"`
	Passed            int                `json:"passed"`
	Total             int                `json:"total"`
	FailedTests       []string           `json:"failed_tests,omitempty"`
	Output            string             `json:"output,omitempty"`
	LintWarnings      []LintWarning      `json:"lint_warnings,omitempty"`
	Stages            []StageResult      `json:"stages,omitempty"`
	FailedTestSources []FailedTestSource `json:"failed_test_sources,omitempty"`
	FailedCases       []FailedCase       `json:"failed_cases,omitempty"`
	Duration          time.Duration      `json:"duration"`
}

// Details упаковвает этапы и детали упавших тестов для хранения вместе с попыткой.
func (r *TestResult) Details() AttemptDetails {
	return AttemptDetails{
		Stages:            r.Stages,
		FailedTestSources: r.FailedTestSources,
		FailedCases:       r.FailedCases,
	}
}

// VerdictCode возвращает короткий код вердикта в стиле контест-платформ (OK, WA, CE…).
func VerdictCode(status Status) string {
	switch status {
	case StatusChecking:
		return "CH"
	case StatusPassed:
		return "OK"
	case StatusFailed:
		return "WA"
	case StatusCompileError:
		return "CE"
	case StatusTimeout:
		return "TL"
	case StatusRuntimeError:
		return "RE"
	case StatusLintFailed:
		return "LF"
	case StatusRejected:
		return "RJ"
	case StatusInternalError:
		return "IE"
	default:
		return string(status)
	}
}

// VerdictLabel возвращает человекочитаемое название вердикта.
func VerdictLabel(status Status) string {
	switch status {
	case StatusChecking:
		return "Проверяется"
	case StatusPassed:
		return "Зачтено"
	case StatusFailed:
		return "Неверный ответ"
	case StatusCompileError:
		return "Ошибка компиляции"
	case StatusTimeout:
		return "Лимит времени"
	case StatusRuntimeError:
		return "Ошибка выполнения"
	case StatusLintFailed:
		return "Замечания линтера"
	case StatusRejected:
		return "Отклонено"
	case StatusInternalError:
		return "Внутренняя ошибка"
	default:
		return string(status)
	}
}

// Options настраивает таймауты, параллелизм и пути раннера.
type Options struct {
	Timeout             time.Duration
	MaxConcurrent       int
	StudentLintPath     string
	StudentLintBlocking bool
	DockerImage         string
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
