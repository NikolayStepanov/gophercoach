package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
	if res.Status != StatusFailed || res.Passed != 0 || res.Total != 3 || len(res.FailedTests) != 1 {
		t.Fatalf("expected failed 0/3 with 1 failed test, got status=%s %d/%d failed=%v",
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

func TestForbiddenImportBypasses(t *testing.T) {
	lab := testTask(t, "gradient_descent")
	r, err := New("local", Options{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"net", "net/http", "net/smtp", "net/rpc", "crypto/tls", "C"} {
		t.Run(path, func(t *testing.T) {
			code := "package main\n\nimport (\n\t\"fmt\"\n\t_ \"" + path + "\"\n)\n\nfunc main() { fmt.Println() }\n"
			res, err := r.Check(context.Background(), lab, code)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != StatusRejected {
				t.Fatalf("import %s: status = %s, want rejected; output: %s", path, res.Status, res.Output)
			}
		})
	}
}

func TestAllowedImports(t *testing.T) {
	for _, path := range []string{"fmt", "os", "strings", "sort", "crypto"} {
		if isForbiddenImport(path) {
			t.Fatalf("import %s must not be forbidden", path)
		}
	}
}

func TestLintStageBlocksPipeline(t *testing.T) {
	lab := testTask(t, "gradient_descent")
	r, err := New("local", Options{
		Timeout:             20 * time.Second,
		StudentLintPath:     filepath.Join("..", "..", "configs", "student_golangci.yml"),
		StudentLintBlocking: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := r.Check(context.Background(), lab, readFixture(t, "lint_issues.go"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusLintFailed {
		t.Fatalf("status = %s, want lint_failed; output:\n%s", res.Status, res.Output)
	}
	if len(res.Stages) != 1 || res.Stages[0].Name != "lint" || res.Stages[0].Status != StageFailed {
		t.Fatalf("pipeline must stop after lint stage, stages: %+v", res.Stages)
	}
	if len(res.LintWarnings) == 0 {
		t.Fatal("lint_failed result must carry warnings")
	}

	// Ошибки компиляции (typecheck у линтера) не маскируются вердиктом LF:
	// пайплайн доходит до этапа компиляции и показывает CE.
	res, err = r.Check(context.Background(), lab, readFixture(t, "compile_error.go"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusCompileError {
		t.Fatalf("status = %s, want compile_error; output:\n%s", res.Status, res.Output)
	}
	if len(res.Stages) != 2 || res.Stages[1].Name != "compile" || res.Stages[1].Status != StageFailed {
		t.Fatalf("expected failed compile stage, stages: %+v", res.Stages)
	}
}

func TestFailedTestSourcesAttached(t *testing.T) {
	lab := testTask(t, "gradient_descent")
	r, err := New("local", Options{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.Check(context.Background(), lab, readFixture(t, "wrong_sign.go"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusFailed || len(res.FailedTests) == 0 {
		t.Fatalf("expected failed with failed tests, got %+v", res)
	}
	if len(res.FailedTestSources) == 0 {
		t.Fatal("sources of failed tests must be attached")
	}
	for _, src := range res.FailedTestSources {
		if !strings.Contains(src.Source, "func "+src.Name+"(") {
			t.Fatalf("source for %s does not contain its declaration: %s", src.Name, src.Source)
		}
	}
}

func TestStdioVerdictsAndFailedCases(t *testing.T) {
	task := testTask(t, "two_sum")
	r, err := New("local", Options{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	wrong := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"NO\") }\n"
	res, err := r.Check(context.Background(), task, wrong)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusFailed || len(res.FailedCases) != 1 {
		t.Fatalf("expected failed with 1 case, got status=%s cases=%+v", res.Status, res.FailedCases)
	}
	for _, c := range res.FailedCases {
		if c.Input == "" || c.Expected == "" || c.Actual == "" {
			t.Fatalf("case must carry input/expected/actual: %+v", c)
		}
	}

	panicProg := "package main\n\nfunc main() { panic(\"boom\") }\n"
	res, err = r.Check(context.Background(), task, panicProg)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusRuntimeError {
		t.Fatalf("panic program: status = %s, want runtime_error; output:\n%s", res.Status, res.Output)
	}

	loop := "package main\n\nfunc main() { for {} }\n"
	res, err = r.Check(context.Background(), task, loop)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusTimeout {
		t.Fatalf("infinite loop: status = %s, want timeout", res.Status)
	}
}

func TestParseGoTestJSONDetectsCrash(t *testing.T) {
	raw := `{"Action":"run","Test":"TestX"}
{"Action":"output","Test":"TestX","Output":"panic: boom\n"}
{"Action":"fail","Test":"TestX"}
{"Action":"output","Output":"FAIL\tstudent\t0.1s\n"}
`
	passed, failed, _, compiled, crashed := parseGoTestJSON([]byte(raw))
	if compiled != true || crashed != true || passed != 0 || len(failed) != 1 {
		t.Fatalf("passed=%d failed=%v compiled=%v crashed=%v", passed, failed, compiled, crashed)
	}
}

func TestParseGoTestJSONIgnoresSubtests(t *testing.T) {
	raw := `{"Action":"run","Test":"TestA"}
{"Action":"run","Test":"TestA/sub_1"}
{"Action":"pass","Test":"TestA/sub_1"}
{"Action":"run","Test":"TestA/sub_2"}
{"Action":"pass","Test":"TestA/sub_2"}
{"Action":"pass","Test":"TestA"}
{"Action":"run","Test":"TestB"}
{"Action":"fail","Test":"TestB"}
{"Action":"output","Output":"FAIL\tstudent\t0.1s\n"}
`
	passed, failed, _, compiled, crashed := parseGoTestJSON([]byte(raw))
	if passed != 1 || len(failed) != 1 || failed[0] != "TestB" || !compiled || crashed {
		t.Fatalf("passed=%d failed=%v compiled=%v crashed=%v", passed, failed, compiled, crashed)
	}
	if got := firstFailedTest([]string{"TestB", "TestC"}); len(got) != 1 || got[0] != "TestB" {
		t.Fatalf("firstFailedTest = %v", got)
	}
}

func TestCountTestFunctions(t *testing.T) {
	testFile := `package main

import "testing"

func TestOne(t *testing.T) {}

func TestTwo(t *testing.T) { t.Run("sub", func(t *testing.T) {}) }

func helper(t *testing.T) {}
`
	if got := countTestFunctions(testFile); got != 2 {
		t.Fatalf("countTestFunctions = %d, want 2", got)
	}
	if got := countTestFunctions("not a go file"); got != 0 {
		t.Fatalf("countTestFunctions = %d, want 0", got)
	}
}

func TestSummarizeStdioStopsAtFirstFailure(t *testing.T) {
	task := &tasks.Task{
		Meta: tasks.Meta{Mode: tasks.ModeStdio, TimeLimitMs: 500},
		StdioTests: []tasks.StdioTest{
			{Name: "1", Input: "a\n", Output: "a\n"},
			{Name: "2", Input: "b\n", Output: "b\n"},
			{Name: "3", Input: "c\n", Output: "c\n"},
		},
	}
	// Тест 1 прошёл, тест 2 упал, тест 3 в результат не должен попасть.
	outcomes := []stdioOutcome{
		{stdout: "a\n"},
		{stdout: "wrong\n"},
		{stdout: "c\n"},
	}
	res := summarizeStdio(context.Background(), task, outcomes)
	if res.Status != StatusFailed || res.Passed != 1 || res.Total != 3 {
		t.Fatalf("status=%s passed=%d total=%d", res.Status, res.Passed, res.Total)
	}
	if len(res.FailedTests) != 1 || res.FailedTests[0] != "2" || len(res.FailedCases) != 1 {
		t.Fatalf("failed=%v cases=%+v", res.FailedTests, res.FailedCases)
	}
}

func TestSummarizeStdioTimeoutStopsRun(t *testing.T) {
	task := &tasks.Task{
		Meta: tasks.Meta{Mode: tasks.ModeStdio, TimeLimitMs: 500},
		StdioTests: []tasks.StdioTest{
			{Name: "1", Input: "a\n", Output: "a\n"},
			{Name: "2"},
			{Name: "3"},
		},
	}
	outcomes := []stdioOutcome{
		{stdout: "a\n"},
		{timedOut: true},
		{stdout: "c\n"},
	}
	res := summarizeStdio(context.Background(), task, outcomes)
	if res.Status != StatusTimeout || res.Passed != 1 || res.Total != 3 {
		t.Fatalf("status=%s passed=%d total=%d", res.Status, res.Passed, res.Total)
	}
	if len(res.FailedTests) != 1 || res.FailedTests[0] != "2" {
		t.Fatalf("failed=%v", res.FailedTests)
	}
}

func TestFailedCaseTruncatesLargeFields(t *testing.T) {
	big := strings.Repeat("x", failedCaseLimit+1000)
	c := failedCase(0, tasks.StdioTest{Name: "1", Input: big, Output: big}, stdioOutcome{stdout: big})
	for name, field := range map[string]string{"input": c.Input, "expected": c.Expected, "actual": c.Actual} {
		if !strings.Contains(field, "вывод обрезан") {
			t.Fatalf("field %s must carry truncation marker", name)
		}
		if len(field) >= failedCaseLimit+64 {
			t.Fatalf("field %s too long: %d bytes", name, len(field))
		}
	}
}

func TestReadWorkspaceFileLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "got_1"), []byte(strings.Repeat("y", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readWorkspaceFileLimit(dir, "got_1", 10); len(got) != 10 {
		t.Fatalf("readWorkspaceFileLimit read %d bytes, want 10", len(got))
	}
	if got := readWorkspaceFile(dir, "missing"); got != "" {
		t.Fatalf("missing file read as %q, want empty", got)
	}
}

func TestExtractTestSourcesSkipsPassed(t *testing.T) {
	testFile := `package main

import "testing"

func TestOne(t *testing.T) {}

func TestTwo(t *testing.T) {
	t.Fatal("nope")
}
`
	sources := extractTestSources(testFile, []string{"TestTwo/sub"})
	if len(sources) != 1 || sources[0].Name != "TestTwo" {
		t.Fatalf("subtest names must resolve to top-level func: %+v", sources)
	}
	if extractTestSources(testFile, nil) != nil {
		t.Fatal("nil names must yield nil")
	}
}
