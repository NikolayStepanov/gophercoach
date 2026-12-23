package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gophercoach/internal/tasks"
)

// LocalRunner запускает проверку решения локальным процессом с ограничением времени и параллелизма.
type LocalRunner struct {
	opts Options
	sem  chan struct{}
}

// Check проверяет решение локальным процессом с ограничением времени и параллелизма.
func (r *LocalRunner) Check(ctx context.Context, task *tasks.Task, code string) (*TestResult, error) {
	start := time.Now()
	res, err := dispatchCheck(ctx, r.sem, task, code, r.checkFunctions, r.checkStdio)
	if err != nil {
		return nil, err
	}
	res.Duration = time.Since(start)
	return res, nil
}

// checkFunctions проверяет решение через go test с автотестами задания.
// Пайплайн: линтер → компиляция → тесты; при падении этапа следующие не запускаются.
func (r *LocalRunner) checkFunctions(ctx context.Context, task *tasks.Task, code string) (*TestResult, error) {
	dir, cleanup, err := prepareFunctionsWorkspace(task, code, r.opts.StudentLintPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	checkCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()

	var lintWarnings []LintWarning
	if r.opts.StudentLintPath != "" {
		lintWarnings = r.runLint(checkCtx, dir)
	}
	lintStage, blocked := lintStageResult(lintWarnings, r.opts.StudentLintBlocking)
	stages := []StageResult{lintStage}
	if blocked {
		return &TestResult{
			Status:       StatusLintFailed,
			Output:       formatLintIssues(lintWarnings, "solution.go"),
			LintWarnings: lintWarnings,
			Stages:       stages,
		}, nil
	}

	compile := exec.CommandContext(checkCtx, "go", "build", "./...")
	compile.Dir = dir
	compile.Env = sanitizedEnv()
	var compileErr bytes.Buffer
	compile.Stderr = &compileErr
	if err := compile.Run(); err != nil {
		stages = append(stages, StageResult{Name: "compile", Status: StageFailed})
		return &TestResult{
			Status:       StatusCompileError,
			Output:       truncateOutput(compileErr.String(), 8192),
			LintWarnings: lintWarnings,
			Stages:       stages,
		}, nil
	}
	stages = append(stages, StageResult{Name: "compile", Status: StageOK})

	cmd := exec.CommandContext(checkCtx, "go", "test", "-json", "-failfast", "-timeout=5s", "./...")
	cmd.Dir = dir
	cmd.Env = sanitizedEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	raw := append(stdout.Bytes(), stderr.Bytes()...)
	passed, failed, logOut, compiled, crashed := parseGoTestJSON(raw)
	failed = firstFailedTest(failed)
	total := countTestFunctions(task.TestFile)
	if total == 0 {
		total = passed + len(failed)
	}
	timedOut := checkCtx.Err() != nil || strings.Contains(logOut, "test timed out")
	status := buildStatus(checkCtx, compiled, timedOut, crashed, failed)

	if runErr != nil && status == StatusPassed {
		status = StatusFailed
		if logOut == "" {
			logOut = runErr.Error()
		}
	}

	testStage := StageResult{Name: "test", Status: StageOK}
	if !compiled {
		testStage = StageResult{Name: "test", Status: StageFailed, Detail: "не удалось собрать тесты"}
	} else if status == StatusPassed {
		testStage.Detail = fmt.Sprintf("%d/%d тестов", passed, total)
	} else {
		testStage.Status = StageFailed
		testStage.Detail = fmt.Sprintf("%d/%d тестов", passed, total)
	}
	stages = append(stages, testStage)

	res := &TestResult{
		Status:            status,
		Passed:            passed,
		Total:             total,
		FailedTests:       failed,
		Output:            truncateOutput(logOut, 8192),
		LintWarnings:      lintWarnings,
		Stages:            stages,
		FailedTestSources: extractTestSources(task.TestFile, failed),
	}
	return res, nil
}

// checkStdio собирает программу студента и прогоняет её по тестам «вход/вывод».
// Пайплайн: линтер → компиляция → прогон по тестам.
func (r *LocalRunner) checkStdio(ctx context.Context, task *tasks.Task, code string) (*TestResult, error) {
	dir, cleanup, err := prepareStdioWorkspace(task, code, r.opts.StudentLintPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	checkCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()

	var lintWarnings []LintWarning
	if r.opts.StudentLintPath != "" {
		lintWarnings = r.runLint(checkCtx, dir)
	}
	lintStage, blocked := lintStageResult(lintWarnings, r.opts.StudentLintBlocking)
	stages := []StageResult{lintStage}
	if blocked {
		return &TestResult{
			Status:       StatusLintFailed,
			Output:       formatLintIssues(lintWarnings, "main.go"),
			LintWarnings: lintWarnings,
			Stages:       stages,
		}, nil
	}

	binName := "bin"
	if runtime.GOOS == "windows" {
		binName = "bin.exe"
	}
	build := exec.CommandContext(checkCtx, "go", "build", "-o", binName, ".")
	build.Dir = dir
	build.Env = sanitizedEnv()
	var buildErr bytes.Buffer
	build.Stderr = &buildErr
	if err := build.Run(); err != nil {
		stages = append(stages, StageResult{Name: "compile", Status: StageFailed})
		return &TestResult{
			Status:       StatusCompileError,
			Output:       truncateOutput(buildErr.String(), 8192),
			LintWarnings: lintWarnings,
			Stages:       stages,
		}, nil
	}
	stages = append(stages, StageResult{Name: "compile", Status: StageOK})

	// Прогон останавливается на первом упавшем тесте.
	outcomes := make([]stdioOutcome, 0, len(task.StdioTests))
	for _, test := range task.StdioTests {
		outcome := r.runStdioTest(checkCtx, dir, binName, task, test)
		outcomes = append(outcomes, outcome)
		if _, bad := stdioFailureReason(task, test, outcome); bad {
			break
		}
	}
	res := summarizeStdio(checkCtx, task, outcomes)
	res.LintWarnings = lintWarnings
	stages = append(stages, stdioTestStage(res))
	res.Stages = stages
	return res, nil
}

func (r *LocalRunner) runStdioTest(ctx context.Context, dir, binName string, task *tasks.Task, test tasks.StdioTest) stdioOutcome {
	testCtx, cancel := context.WithTimeout(ctx, time.Duration(testTimeLimitMs(task))*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(testCtx, "."+string(filepath.Separator)+binName) // #nosec G204 -- бинарник собран из проверенного кода студента.
	cmd.Dir = dir
	cmd.Env = sanitizedEnv()
	cmd.Stdin = strings.NewReader(test.Input)
	var stdout, stderr limitedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	outcome := stdioOutcome{stdout: stdout.String(), stderr: stderr.String()}
	if testCtx.Err() == context.DeadlineExceeded {
		outcome.timedOut = true
		return outcome
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		outcome.exitCode = exitErr.ExitCode()
	} else if err != nil {
		outcome.exitCode = -1
	}
	return outcome
}

func (r *LocalRunner) runLint(ctx context.Context, dir string) []LintWarning {
	lintCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(lintCtx, "golangci-lint", "run", "--output.json.path", "stdout", "--output.text.path", "stderr", "./...")
	cmd.Dir = dir
	cmd.Env = sanitizedEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		slog.Warn("student linter produced no JSON output", "error", err, "stderr", truncateOutput(stderr.String(), 512))
		return nil
	}
	return parseLintJSON(stdout.Bytes())
}

func sanitizedEnv() []string {
	keep := []string{
		"HOME", "USERPROFILE", "LocalAppData", "SystemRoot", "SYSTEMROOT",
		"TEMP", "TMP", "GOCACHE", "GOPATH", "GOMODCACHE", "GOLANGCI_LINT_CACHE",
	}
	var env []string
	hasCache := false
	hasLintCache := false
	hasGoPath := false
	for _, key := range keep {
		if val, ok := os.LookupEnv(key); ok && val != "" {
			switch key {
			case "GOCACHE":
				hasCache = true
			case "GOLANGCI_LINT_CACHE":
				hasLintCache = true
			case "GOPATH":
				hasGoPath = true
			}
			env = append(env, key+"="+val)
		}
	}
	cacheDir := fallbackCacheDir()
	if !hasCache {
		env = append(env, "GOCACHE="+filepath.Join(cacheDir, "go-build"))
	}
	if !hasLintCache {
		env = append(env, "GOLANGCI_LINT_CACHE="+filepath.Join(cacheDir, "golangci-lint"))
	}
	if !hasGoPath {
		env = append(env, "GOPATH="+filepath.Join(cacheDir, "gopath"))
	}
	env = append(env,
		"PATH="+toolPATH(),
		"GOPROXY=off",
		"GOFLAGS=-mod=mod",
		"CGO_ENABLED=0",
	)
	return env
}

func fallbackCacheDir() string {
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".cache")
	}
	return filepath.Join(os.TempDir(), "gophercoach-cache")
}

func toolPATH() string {
	var dirs []string
	for _, tool := range []string{"go", "golangci-lint"} {
		if p, err := exec.LookPath(tool); err == nil {
			dirs = append(dirs, filepath.Dir(p))
		}
	}
	if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
		dirs = append(dirs, filepath.Join(sysRoot, "System32"))
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

func truncateOutput(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	return s[:limit] + fmt.Sprintf("\n... (вывод обрезан, всего %d байт)", len(s))
}
