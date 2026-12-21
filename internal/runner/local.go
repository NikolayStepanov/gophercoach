package runner

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gophercoach/internal/labs"
)

// LocalRunner запускает go test и линтер в локальной временной папке.
type LocalRunner struct {
	opts Options
	sem  chan struct{}
}

// Check проверяет решение локальным процессом с ограничением времени и параллелизма.
func (r *LocalRunner) Check(ctx context.Context, lab *labs.Lab, code string) (*TestResult, error) {
	if err := acquire(ctx, r.sem); err != nil {
		return nil, err
	}
	defer release(r.sem)

	start := time.Now()
	if err := Validate(code, lab); err != nil {
		return &TestResult{
			Status:   StatusRejected,
			Output:   err.Error(),
			Duration: time.Since(start),
		}, nil
	}

	dir, cleanup, err := prepareWorkspace(lab, code, r.opts.StudentLintPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	checkCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()

	cmd := exec.CommandContext(checkCtx, "go", "test", "-json", "-timeout=5s", "./...")
	cmd.Dir = dir
	cmd.Env = sanitizedEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	raw := append(stdout.Bytes(), stderr.Bytes()...)
	passed, failed, logOut, compiled := parseGoTestJSON(raw)
	timedOut := checkCtx.Err() != nil || strings.Contains(logOut, "test timed out")
	status := buildStatus(checkCtx, compiled, timedOut, failed)

	if runErr != nil && status == StatusPassed {
		status = StatusFailed
		if logOut == "" {
			logOut = runErr.Error()
		}
	}

	res := &TestResult{
		Status:      status,
		Passed:      passed,
		Total:       passed + len(failed),
		FailedTests: failed,
		Output:      truncateOutput(logOut, 8192),
		Duration:    time.Since(start),
	}

	if compiled && !timedOut && r.opts.StudentLintPath != "" {
		res.LintWarnings = r.runLint(ctx, dir)
	}

	return res, nil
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
