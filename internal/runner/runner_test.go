package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gophercoach/internal/tasks"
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

func testTask(t *testing.T, id string) *tasks.Task {
	t.Helper()
	reg, err := tasks.New(tasks.Options{Dir: filepath.Join("..", "..", "testdata", "tasks")})
	if err != nil {
		t.Fatal(err)
	}
	task, err := reg.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestLocalRunnerFixtures(t *testing.T) {
	lab := testTask(t, "gradient_descent")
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
	lab := testTask(t, "gradient_descent")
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
	lab := testTask(t, "gradient_descent")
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

const twoSumReference = `package main

import (
	"bufio"
	"fmt"
	"os"
)

func main() {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	var n int
	if _, err := fmt.Fscan(in, &n); err != nil {
		return
	}
	nums := make([]int, n)
	for i := range nums {
		fmt.Fscan(in, &nums[i])
	}
	var target int
	fmt.Fscan(in, &target)

	seen := make(map[int]bool, n)
	found := false
	for _, v := range nums {
		if seen[target-v] {
			found = true
			break
		}
		seen[v] = true
	}
	if found {
		fmt.Fprintln(out, "YES")
	} else {
		fmt.Fprintln(out, "NO")
	}
}
`

func TestLocalRunnerStdio(t *testing.T) {
	task := testTask(t, "two_sum")
	r, err := New("local", Options{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	res, err := r.Check(context.Background(), task, twoSumReference)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPassed || res.Passed != 3 || res.Total != 3 {
		t.Fatalf("expected passed 3/3, got status=%s %d/%d output:\n%s", res.Status, res.Passed, res.Total, res.Output)
	}

	wrong := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"NO\") }\n"
	res, err = r.Check(context.Background(), task, wrong)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusFailed || res.Passed != 1 || len(res.FailedTests) != 2 {
		t.Fatalf("expected failed 1/3 with 2 failed tests, got status=%s %d/%d failed=%v",
			res.Status, res.Passed, res.Total, res.FailedTests)
	}
	if res.Output == "" {
		t.Fatal("expected failure summary in output")
	}

	broken := "package main\n\nfunc main() { undefined() }\n"
	res, err = r.Check(context.Background(), task, broken)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusCompileError {
		t.Fatalf("expected compile_error, got %s", res.Status)
	}

	noMain := "package main\n\nfunc helper() {}\n"
	res, err = r.Check(context.Background(), task, noMain)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusRejected {
		t.Fatalf("expected rejected without func main, got %s", res.Status)
	}
}

func TestCompareStdioMultiset(t *testing.T) {
	task := &tasks.Task{
		Meta: tasks.Meta{Mode: tasks.ModeStdio, Compare: "multiset"},
		StdioTests: []tasks.StdioTest{
			{Name: "1", Input: "x\n", Output: "b\na\n"},
		},
	}
	if err := compareStdio(task, task.StdioTests[0], "a\nb\n"); err != nil {
		t.Fatalf("multiset must ignore line order: %v", err)
	}
	if err := compareStdio(task, task.StdioTests[0], "a\nc\n"); err == nil {
		t.Fatal("multiset must detect different lines")
	}
}

func TestValidateRobotsRoutes(t *testing.T) {
	input := "2\n2 2\nA#\n.B\n2 2\nAB\n..\n"
	// Случай 1: оба робота уже в своих углах, стойка на месте.
	// Случай 2: робот B проходит на клетку вниз к углу (1,1).
	valid := "A#\n.B\nAB\n.b\n"
	if err := validateRobotsRoutes(input, valid); err != nil {
		t.Fatalf("valid routes rejected: %v", err)
	}
	robotMoved := ".A\n.B\nAB\n.b\n"
	if err := validateRobotsRoutes(input, robotMoved); err == nil {
		t.Fatal("robot A moved from start must be rejected")
	}
	rackChanged := "A.\n.B\nAB\n.b\n"
	if err := validateRobotsRoutes(input, rackChanged); err == nil {
		t.Fatal("changed rack cell must be rejected")
	}
}

func TestValidateMarksChoice(t *testing.T) {
	input := "1\n3 3\n222\n212\n222\n"
	valid := "2 2\n" // удалить строку 2 и столбец 2 — минимум остаётся равным 2 (оптимум)
	if err := validateMarksChoice(input, valid); err != nil {
		t.Fatalf("valid choice rejected: %v", err)
	}
	suboptimal := "1 1\n" // остаётся единственная единица — минимум 1 < оптимума 2
	if err := validateMarksChoice(input, suboptimal); err == nil {
		t.Fatal("suboptimal choice must be rejected")
	}
}
