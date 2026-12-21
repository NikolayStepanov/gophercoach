package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"gophercoach/internal/labs"
)

func prepareWorkspace(lab *labs.Lab, code, studentLintPath string) (dir string, cleanup func(), err error) {
	dir, err = os.MkdirTemp("", "gophercoach-check-*")
	if err != nil {
		return "", nil, fmt.Errorf("create temp dir: %w", err)
	}
	cleanup = func() {
		_ = os.RemoveAll(dir)
	}

	files := map[string]string{
		"solution.go":      code,
		"solution_test.go": lab.TestFile,
		"go.mod":           "module student\n\ngo 1.27.5\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			cleanup()
			return "", nil, fmt.Errorf("write %s: %w", name, err)
		}
	}

	if studentLintPath != "" {
		lintCfg, err := os.ReadFile(studentLintPath) // #nosec G304 -- путь задаётся конфигурацией сервера, а не студентом.
		if err != nil {
			cleanup()
			return "", nil, fmt.Errorf("read student linter config: %w", err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".golangci.yml"), lintCfg, 0o600); err != nil { // #nosec G703 -- dir создан через os.MkdirTemp.
			cleanup()
			return "", nil, fmt.Errorf("write .golangci.yml: %w", err)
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

func buildStatus(ctx context.Context, compiled, timedOut bool, failed []string) Status {
	switch {
	case ctx.Err() != nil || timedOut:
		return StatusTimeout
	case !compiled:
		return StatusCompileError
	case len(failed) > 0:
		return StatusFailed
	default:
		return StatusPassed
	}
}
