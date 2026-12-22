package report

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gophercoach/internal/runner"
	"gophercoach/internal/storage"
	"gophercoach/internal/tasks"
)

func testRegistry(t *testing.T) *tasks.Registry {
	t.Helper()
	reg, err := tasks.New(tasks.Options{Dir: filepath.Join("..", "..", "testdata", "tasks")})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestGeneratorWritesReport(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenApp(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	code := "SL-ABC123"
	if err = store.EnsureStudent(ctx, code); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateAttempt(ctx, &storage.Attempt{
		StudentCode: code,
		TaskID:      "gradient_descent",
		Code:        "package main\nfunc main() {}\n",
		Status:      runner.StatusFailed,
		PassedTests: 3,
		TotalTests:  5,
		Output:      "--- FAIL: TestTrainConverges (0.00s)\n",
	}); err != nil {
		t.Fatal(err)
	}
	if err = store.SaveGrade(ctx, code, "gradient_descent", "4", "Хорошо"); err != nil {
		t.Fatal(err)
	}

	gen := NewGenerator(store, testRegistry(t), filepath.Join(t.TempDir(), "results"))
	if err = gen.Generate(ctx, code, "gradient_descent"); err != nil {
		t.Fatal(err)
	}
	path, err := gen.Path(code, "gradient_descent")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{code, "TestTrainConverges", "**Оценка:** 4", "Хорошо"} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}

	if _, pathErr := gen.Path("../evil", "gradient_descent"); pathErr == nil {
		t.Fatal("expected path traversal to be rejected")
	}
}
