package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gophercoach/internal/labs"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "gradient_descent", name)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(b)
}

func TestLocalRunnerFixtures(t *testing.T) {
	lab, err := labs.Get("gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	r, err := New("local", Options{
		Timeout:         20 * time.Second,
		MaxConcurrent:   2,
		StudentLintPath: filepath.Join("..", "..", "configs", "student_golangci.yml"),
	})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		fixture     string
		wantStatus  Status
		minPassed   int
		wantLintMin int
	}{
		{"correct.go", StatusPassed, 5, 0},
		{"pii_leak.go", StatusPassed, 5, 0},
		{"lint_issues.go", StatusPassed, 5, 2},
		{"wrong_sign.go", StatusFailed, 2, 0},
		{"no_average.go", StatusFailed, 2, 0},
		{"compile_error.go", StatusCompileError, 0, 0},
		{"infinite_loop.go", StatusTimeout, 0, 0},
		{"missing_func.go", StatusRejected, 0, 0},
		{"forbidden_import.go", StatusRejected, 0, 0},
	}

	for _, tc := range tests {
		t.Run(tc.fixture, func(t *testing.T) {
			res, err := r.Check(context.Background(), lab, readFixture(t, tc.fixture))
			if err != nil {
				t.Fatalf("Check returned error: %v", err)
			}
			if res.Status != tc.wantStatus {
				t.Fatalf("status = %s, want %s; output:\n%s", res.Status, tc.wantStatus, res.Output)
			}
			if res.Passed < tc.minPassed {
				t.Errorf("passed = %d, want >= %d; output:\n%s", res.Passed, tc.minPassed, res.Output)
			}
			if len(res.LintWarnings) < tc.wantLintMin {
				t.Errorf("lint warnings = %d (%+v), want >= %d", len(res.LintWarnings), res.LintWarnings, tc.wantLintMin)
			}
		})
	}
}

func TestLocalRunnerOversizedFile(t *testing.T) {
	lab, err := labs.Get("gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	r, err := New("local", Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	big := make([]byte, MaxCodeSize+1)
	for i := range big {
		big[i] = 'a'
	}
	res, err := r.Check(context.Background(), lab, string(big))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusRejected {
		t.Fatalf("status = %s, want %s", res.Status, StatusRejected)
	}
}

func TestLocalRunnerLintWithStrippedCacheEnv(t *testing.T) {
	for _, key := range []string{"LocalAppData", "USERPROFILE", "GOCACHE", "GOLANGCI_LINT_CACHE"} {
		t.Setenv(key, "")
	}
	lab, err := labs.Get("gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	r, err := New("local", Options{
		Timeout:         20 * time.Second,
		StudentLintPath: filepath.Join("..", "..", "configs", "student_golangci.yml"),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.Check(context.Background(), lab, readFixture(t, "lint_issues.go"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPassed || len(res.LintWarnings) < 2 {
		t.Fatalf("expected passed with lint warnings, got status=%s warnings=%+v", res.Status, res.LintWarnings)
	}
}
