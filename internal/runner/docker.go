package runner

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gophercoach/internal/labs"
)

// DockerRunner запускает проверку в одноразовом контейнере без сети.
type DockerRunner struct {
	opts Options
	sem  chan struct{}
}

// Check проверяет решение в изолированном Docker-контейнере.
func (r *DockerRunner) Check(ctx context.Context, lab *labs.Lab, code string) (*TestResult, error) {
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

	mount := filepath.ToSlash(dir) + ":/work"
	checkCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()

	args := []string{
		"run", "--rm",
		"--network", "none",
		"--memory=256m",
		"--cpus=1",
		"--pids-limit=128",
		"-v", mount,
		"-w", "/work",
		r.opts.DockerImage,
		"go", "test", "-json", "-timeout=5s", "./...",
	}
	cmd := exec.CommandContext(checkCtx, "docker", args...) // #nosec G204 -- аргументы формируются из внутренних проверенных параметров.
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
	if !compiled && strings.Contains(logOut, "Cannot connect to the Docker daemon") {
		return nil, fmt.Errorf("docker daemon unavailable: %s", logOut)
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
		res.LintWarnings = r.runLint(ctx, mount)
	}

	return res, nil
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
