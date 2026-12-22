package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gophercoach/internal/tasks"
)

func newWorkspace() (dir string, cleanup func(), err error) {
	dir, err = os.MkdirTemp("", "gophercoach-check-*")
	if err != nil {
		return "", nil, fmt.Errorf("create temp dir: %w", err)
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

func writeFile(dir, name, content string) error {
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil { // #nosec G703 -- dir создан через os.MkdirTemp.
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// prepareFunctionsWorkspace собирает модуль для режима functions: решение студента,
// автотесты задания, go.mod и конфиг студенческого линтера.
func prepareFunctionsWorkspace(task *tasks.Task, code, studentLintPath string) (dir string, cleanup func(), err error) {
	dir, cleanup, err = newWorkspace()
	if err != nil {
		return "", nil, err
	}
	files := map[string]string{
		"solution.go":      code,
		"solution_test.go": task.TestFile,
		"go.mod":           "module student\n\ngo 1.27.5\n",
	}
	for name, content := range files {
		if err := writeFile(dir, name, content); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	if studentLintPath != "" {
		lintCfg, err := os.ReadFile(studentLintPath) // #nosec G304 -- путь задаётся конфигурацией сервера, а не студентом.
		if err != nil {
			cleanup()
			return "", nil, fmt.Errorf("read student linter config: %w", err)
		}
		if err := writeFile(dir, ".golangci.yml", string(lintCfg)); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	return dir, cleanup, nil
}

// prepareStdioWorkspace собирает модуль для режима stdio: программа студента,
// go.mod, конфиг студенческого линтера и файлы тестов «вход/вывод».
func prepareStdioWorkspace(task *tasks.Task, code, studentLintPath string) (dir string, cleanup func(), err error) {
	dir, cleanup, err = newWorkspace()
	if err != nil {
		return "", nil, err
	}
	fail := func(err error) (string, func(), error) {
		cleanup()
		return "", nil, err
	}
	if err := writeFile(dir, "main.go", code); err != nil {
		return fail(err)
	}
	if err := writeFile(dir, "go.mod", "module student\n\ngo 1.27.5\n"); err != nil {
		return fail(err)
	}
	if studentLintPath != "" {
		lintCfg, err := os.ReadFile(studentLintPath) // #nosec G304 -- путь задаётся конфигурацией сервера, а не студентом.
		if err != nil {
			return fail(fmt.Errorf("read student linter config: %w", err))
		}
		if err := writeFile(dir, ".golangci.yml", string(lintCfg)); err != nil {
			return fail(err)
		}
	}
	testsDir := filepath.Join(dir, "tests")
	if err := os.MkdirAll(testsDir, 0o750); err != nil {
		return fail(fmt.Errorf("create tests dir: %w", err))
	}
	for _, test := range task.StdioTests {
		if err := writeFile(testsDir, test.Name, test.Input); err != nil {
			return fail(err)
		}
		if err := writeFile(testsDir, test.Name+".a", test.Output); err != nil {
			return fail(err)
		}
	}
	return dir, cleanup, nil
}

func acquire(ctx context.Context, sem chan struct{}) error {
	select {
	case sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for runner slot: %w", ctx.Err())
	}
}

func release(sem chan struct{}) {
	<-sem
}

func buildStatus(ctx context.Context, compiled, timedOut, crashed bool, failed []string) Status {
	switch {
	case ctx.Err() != nil || timedOut:
		return StatusTimeout
	case !compiled:
		return StatusCompileError
	case crashed:
		return StatusRuntimeError
	case len(failed) > 0:
		return StatusFailed
	default:
		return StatusPassed
	}
}

// lintStageResult решает, блокируют ли замечания линтера пайплайн.
// Ошибки typecheck (код не компилируется) не блокируют: их покажет этап компиляции.
func lintStageResult(warnings []LintWarning, blocking bool) (StageResult, bool) {
	for _, w := range warnings {
		if w.Linter == "typecheck" {
			return StageResult{Name: "lint", Status: StageOK, Detail: "код не компилируется — ошибки покажет этап компиляции"}, false
		}
	}
	switch {
	case len(warnings) == 0:
		return StageResult{Name: "lint", Status: StageOK}, false
	case !blocking:
		return StageResult{Name: "lint", Status: StageOK, Detail: fmt.Sprintf("%d замечаний (не блокируют проверку)", len(warnings))}, false
	default:
		return StageResult{Name: "lint", Status: StageFailed, Detail: fmt.Sprintf("%d замечаний", len(warnings))}, true
	}
}

// formatLintIssues формирует текстовый список замечаний для показа студенту.
func formatLintIssues(warnings []LintWarning, file string) string {
	lines := make([]string, 0, len(warnings))
	for _, w := range warnings {
		lines = append(lines, fmt.Sprintf("%s:%d:%d: %s (%s)", file, w.Line, w.Column, w.Message, w.Linter))
	}
	return truncateOutput(strings.Join(lines, "\n"), 8192)
}

// dispatchCheck выполняет общую часть проверки решения: ограничение
// параллелизма, валидацию кода и выбор режима проверки задания.
func dispatchCheck(
	ctx context.Context, sem chan struct{}, task *tasks.Task, code string,
	checkFunctions, checkStdio func(context.Context, *tasks.Task, string) (*TestResult, error),
) (*TestResult, error) {
	if err := acquire(ctx, sem); err != nil {
		return nil, err
	}
	defer release(sem)
	if err := Validate(code, task); err != nil {
		return &TestResult{Status: StatusRejected, Output: err.Error()}, nil
	}
	if task.Meta.Mode == tasks.ModeStdio {
		return checkStdio(ctx, task, code)
	}
	return checkFunctions(ctx, task, code)
}
