package runner

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gophercoach/internal/tasks"
)

// DockerRunner запускает проверку в одноразовом контейнере без сети.
type DockerRunner struct {
	opts Options
	sem  chan struct{}
}

// Check проверяет решение в изолированном Docker-контейнере.
func (r *DockerRunner) Check(ctx context.Context, task *tasks.Task, code string) (*TestResult, error) {
	start := time.Now()
	res, err := dispatchCheck(ctx, r.sem, task, code, r.checkFunctions, r.checkStdio)
	if err != nil {
		return nil, err
	}
	res.Duration = time.Since(start)
	return res, nil
}

// checkFunctions проверяет решение через go test внутри контейнера.
// Пайплайн: линтер → компиляция → тесты; при падении этапа следующие не запускаются.
func (r *DockerRunner) checkFunctions(ctx context.Context, task *tasks.Task, code string) (*TestResult, error) {
	dir, cleanup, err := prepareFunctionsWorkspace(task, code, r.opts.StudentLintPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	mount := filepath.ToSlash(dir) + ":/work"
	checkCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()

	var lintWarnings []LintWarning
	if r.opts.StudentLintPath != "" {
		lintWarnings = r.runLint(ctx, mount)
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

	if err := writeFile(dir, "check.sh", functionsCheckScript()); err != nil {
		return nil, err
	}
	args := []string{
		"run", "--rm",
		"--network", "none",
		"--memory=256m",
		"--cpus=1",
		"--pids-limit=128",
		"-v", mount,
		"-w", "/work",
		r.opts.DockerImage,
		"sh", "check.sh",
	}
	cmd := exec.CommandContext(checkCtx, "docker", args...) // #nosec G204 -- аргументы формируются из внутренних проверенных параметров.
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	testJSON, buildFailed, buildLog := parseFunctionsScriptOutput(stdout.String())
	if buildFailed {
		if buildLog == "" {
			buildLog = stderr.String()
		}
		stages = append(stages, StageResult{Name: "compile", Status: StageFailed})
		return &TestResult{
			Status:       StatusCompileError,
			Output:       truncateOutput(buildLog, 8192),
			LintWarnings: lintWarnings,
			Stages:       stages,
		}, nil
	}
	stages = append(stages, StageResult{Name: "compile", Status: StageOK})

	raw := append([]byte(testJSON), stderr.Bytes()...)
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
	if !compiled && strings.Contains(logOut, "Cannot connect to the Docker daemon") {
		return nil, fmt.Errorf("docker daemon unavailable: %s", logOut)
	}

	testStage := StageResult{Name: "test", Status: StageOK, Detail: fmt.Sprintf("%d/%d тестов", passed, total)}
	if status != StatusPassed {
		testStage.Status = StageFailed
	}
	stages = append(stages, testStage)

	return &TestResult{
		Status:            status,
		Passed:            passed,
		Total:             total,
		FailedTests:       failed,
		Output:            truncateOutput(logOut, 8192),
		LintWarnings:      lintWarnings,
		Stages:            stages,
		FailedTestSources: extractTestSources(task.TestFile, failed),
	}, nil
}

// functionsCheckScript собирает решение и запускает go test, печатая
// машиночитаемый маркер при ошибке компиляции.
func functionsCheckScript() string {
	return `#!/bin/sh
set -u
if ! go build ./... 2> build.err; then
  echo __BUILD_FAILED__
  cat build.err
  exit 0
fi
go test -json -failfast -timeout=5s ./...
`
}

// parseFunctionsScriptOutput отделяет маркер ошибки компиляции от JSON-потока go test.
func parseFunctionsScriptOutput(scriptOut string) (testJSON string, buildFailed bool, buildLog string) {
	lines := strings.Split(scriptOut, "\n")
	var testBuf strings.Builder
	buildLines := false
	for _, line := range lines {
		switch {
		case line == "__BUILD_FAILED__":
			buildFailed = true
			buildLines = true
		case buildLines:
			buildLog += line + "\n"
		default:
			testBuf.WriteString(line)
			testBuf.WriteByte('\n')
		}
	}
	return testBuf.String(), buildFailed, buildLog
}

// checkStdio собирает программу студента в контейнере и прогоняет её
// по тестам «вход/вывод» с помощью сгенерированного shell-скрипта.
// Пайплайн: линтер → компиляция → прогон по тестам.
func (r *DockerRunner) checkStdio(ctx context.Context, task *tasks.Task, code string) (*TestResult, error) {
	dir, cleanup, err := prepareStdioWorkspace(task, code, r.opts.StudentLintPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	mount := filepath.ToSlash(dir) + ":/work"
	checkCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()

	var lintWarnings []LintWarning
	if r.opts.StudentLintPath != "" {
		lintWarnings = r.runLint(ctx, mount)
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

	if err := writeFile(dir, "check.sh", stdioCheckScript(testTimeLimitMs(task))); err != nil {
		return nil, err
	}

	args := []string{
		"run", "--rm",
		"--network", "none",
		"--memory=256m",
		"--cpus=1",
		"--pids-limit=128",
		"-v", mount,
		"-w", "/work",
		r.opts.DockerImage,
		"sh", "check.sh",
	}
	cmd := exec.CommandContext(checkCtx, "docker", args...) // #nosec G204 -- аргументы формируются из внутренних проверенных параметров.
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	outcomes, buildFailed, buildLog := parseStdioScriptOutput(dir, task, stdout.String())
	if buildFailed {
		if buildLog == "" {
			buildLog = stderr.String()
		}
		stages = append(stages, StageResult{Name: "compile", Status: StageFailed})
		return &TestResult{
			Status:       StatusCompileError,
			Output:       truncateOutput(buildLog, 8192),
			LintWarnings: lintWarnings,
			Stages:       stages,
		}, nil
	}
	stages = append(stages, StageResult{Name: "compile", Status: StageOK})
	if runErr != nil && checkCtx.Err() == nil {
		return nil, fmt.Errorf("docker stdio check failed: %s", truncateOutput(stderr.String(), 512))
	}
	res := summarizeStdio(checkCtx, task, outcomes)
	res.LintWarnings = lintWarnings
	stages = append(stages, stdioTestStage(res))
	res.Stages = stages
	return res, nil
}

// stdioCheckScript собирает программу и прогоняет тесты, печатая машиночитаемые
// маркеры и сохраняя вывод каждого теста в файлы got_<N> / err_<N>. Прогон
// останавливается после первого ненулевого кода (RE/TL); WA (код 0 с неверным
// выводом) в shell не отличить — сравнение с эталоном выполняется в Go, а
// вердикт формируется строго по первому упавшему тесту.
func stdioCheckScript(timeoutMs int) string {
	secs := max((timeoutMs+999)/1000, 1)
	return fmt.Sprintf(`#!/bin/sh
set -u
if ! go build -o bin . 2> build.err; then
  echo __BUILD_FAILED__
  cat build.err
  exit 0
fi
for input in tests/*; do
  case "$input" in
    *.a) continue ;;
  esac
  name="${input#tests/}"
  timeout %d ./bin < "$input" > "got_${name}" 2> "err_${name}"
  code=$?
  echo "__RESULT__${name} $code"
  if [ "$code" -ne 0 ]; then
    break
  fi
done
`, secs)
}

// parseStdioScriptOutput разбирает маркеры скрипта и читает файлы вывода тестов.
func parseStdioScriptOutput(dir string, task *tasks.Task, scriptOut string) (outcomes []stdioOutcome, buildFailed bool, buildLog string) {
	outcomes = make([]stdioOutcome, len(task.StdioTests))
	exits := make(map[string]int)
	scanner := bufio.NewScanner(strings.NewReader(scriptOut))
	buildLines := false
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "__BUILD_FAILED__":
			buildFailed = true
			buildLines = true
		case buildLines:
			buildLog += line + "\n"
		case strings.HasPrefix(line, "__RESULT__"):
			name, codeStr, _ := strings.Cut(strings.TrimPrefix(line, "__RESULT__"), " ")
			code, _ := strconv.Atoi(strings.TrimSpace(codeStr))
			exits[name] = code
		}
	}
	for i, test := range task.StdioTests {
		code, ok := exits[test.Name]
		if !ok {
			outcomes[i].exitCode = -1
			continue
		}
		if code == 124 {
			outcomes[i].timedOut = true
			continue
		}
		outcomes[i].exitCode = code
		outcomes[i].stdout = readWorkspaceFile(dir, "got_"+test.Name)
		outcomes[i].stderr = readWorkspaceFile(dir, "err_"+test.Name)
	}
	return outcomes, buildFailed, buildLog
}

// workspaceFileLimit ограничивает объём читаемого вывода теста — страховка от
// программ, печатающих без ограничения. Маркер обрезки в строку не добавляется:
// stdout сравнивается с эталоном, лишний текст сломал бы вердикт.
const workspaceFileLimit = 64 * 1024 * 1024

func readWorkspaceFile(dir, name string) string {
	return readWorkspaceFileLimit(dir, name, workspaceFileLimit)
}

func readWorkspaceFileLimit(dir, name string, limit int64) string {
	f, err := os.Open(filepath.Join(dir, name)) // #nosec G304 -- имя формируется из проверенных данных задания.
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return string(b)
}

func (r *DockerRunner) runLint(ctx context.Context, mount string) []LintWarning {
	lintCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	args := []string{
		"run", "--rm",
		"--network", "none",
		"--memory=256m",
		"--cpus=1",
		"-v", mount,
		"-w", "/work",
		r.opts.DockerImage,
		"golangci-lint", "run", "--output.json.path", "stdout", "./...",
	}
	cmd := exec.CommandContext(lintCtx, "docker", args...) // #nosec G204 -- аргументы формируются из внутренних проверенных параметров.
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		return nil
	}
	return parseLintJSON(stdout.Bytes())
}
